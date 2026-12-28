package engine

import (
	"context"
	"errors"
	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	"slices"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"

	// stepSettlement carries the state produced by one attempt into the single
	// place that classifies, validates and persists the final step outcome.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	dommem "github.com/AcSunday/cocogem/internal/domain/memory"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

type stepSettlement struct {
	reportReadOnly  bool
	run             domexec.Run
	step            domexec.Step
	agent           domws.Agent
	required        string
	attempt         domexec.Attempt
	message         domconv.Message
	published       *domconv.Artifact
	delegated       bool
	sources         []domconv.Source
	stepCtx         context.Context
	stepDeadline    time.Time
	checkpoint      *checkpointState
	internalFailure bool
	replaySafe      bool
	retryLimit      int
	cause           error
}

// stepCompletion is the immutable input of the final persistence transaction.
type stepCompletion struct {
	reportReadOnly bool
	run            domexec.Run
	step           domexec.Step
	agentID        string
	required       string
	attempt        domexec.Attempt
	message        domconv.Message
	published      *domconv.Artifact
	sources        []domconv.Source
}

func (e *Engine) settleStep(ctx context.Context, s stepSettlement) (domexec.Step, domexec.Attempt, error) {
	step, attempt, message := s.step, s.attempt, s.message
	published := s.published
	_ = e.Store.Read(context.WithoutCancel(ctx), func(tx *store.Tx) error {
		steps, err := tx.Steps(s.run.ID)
		if err != nil {
			return err
		}
		if idx := slices.IndexFunc(steps, func(item domexec.Step) bool { return item.ID == step.ID }); idx >= 0 {
			step.Role = steps[idx].Role
			step.ReviewVerdict = steps[idx].ReviewVerdict
			step.ReviewEvidence = steps[idx].ReviewEvidence
			s.required = ""
		}
		return nil
	})
	if s.cause == nil && s.required != "" && published == nil && !s.delegated {
		s.cause = &adapter.Failure{Kind: adapter.FailureKind(failureArtifactContract), Reason: "required artifact was not submitted"}
	}
	runExpired := ctx.Err() == context.DeadlineExceeded
	stepDeadlineExpired := !s.stepDeadline.IsZero() && !time.Now().Before(s.stepDeadline) && errors.Is(s.stepCtx.Err(), context.DeadlineExceeded)
	if s.cause == nil && s.stepCtx.Err() != nil {
		s.cause = s.stepCtx.Err()
	}
	outcome := stepOutcome{step: "succeeded", attempt: "succeeded"}
	if s.cause != nil {
		checkpointed := s.checkpoint != nil && s.checkpoint.by(step.ID)
		outcome = classifyStepError(
			s.cause,
			s.stepCtx.Err(),
			checkpointed,
			s.internalFailure,
			runExpired,
			stepDeadlineExpired,
		)
	}
	step.Status = outcome.step
	step.Error = outcome.reason
	step.FailureKind = outcome.kind
	if step.Status == "succeeded" {
		step.Error = ""
		step.FailureKind = ""
	}
	attempt.Status = outcome.attempt
	attempt.Error = outcome.reason
	attempt.FailureKind = outcome.kind
	if outcome.recovery != "" {
		attempt.Recovery = outcome.recovery
	}
	attempt.FinishedAt = domid.Now()
	step.ResourceWait = nil
	if (step.Status == "failed" || attempt.Status == "blocked") && !s.internalFailure && ctx.Err() == nil {
		retryPending := s.replaySafe && attempt.Number <= s.retryLimit &&
			(s.checkpoint == nil || !s.checkpoint.triggered()) && transientRetryable(s.cause)
		if !retryPending {
			step.ResourceWait = e.resourceWait(s.run, step, attempt, s.replaySafe)
			if step.ResourceWait != nil {
				for _, failure := range nativeFailureEvidence(s.cause) {
					if info := failure.Quota; info != nil && string(failure.Kind) == step.FailureKind {
						if info.SubscriptionID != "" {
							step.ResourceWait.SubscriptionRef = contentDigest(info.SubscriptionID)
						}
						if info.Remaining != nil && *info.Remaining >= 0 {
							step.ResourceWait.Remaining = info.Remaining
						}
						if reset, err := time.Parse(time.RFC3339, info.ResetAt); err == nil {
							step.ResourceWait.ResetAt = reset.UTC().Format(time.RFC3339)
						}
						break
					}
				}
				step.Status = "failed"
			}
		}
	}
	if step.Status != "succeeded" && published != nil {
		draft := *published
		attempt.DraftArtifact = &draft
	} else if step.Status == "succeeded" {
		attempt.DraftArtifact = nil
	}
	if outcome.kind == failureCheckpointInterrupt && s.checkpoint != nil {
		if description := s.checkpoint.describe(); description != "" {
			step.Error = "checkpoint_interrupted: " + description
			attempt.Error = step.Error
		}
	}
	if step.Status == "interrupted" && s.checkpoint != nil {
		s.checkpoint.request(step.ID, step.Error)
	}
	switch step.Status {
	case "succeeded":
		message.Status = "completed"
	case "interrupted":
		message.Status = "interrupted"
	case "canceled":
		message.Status = "canceled"
	default:
		message.Status = "failed"
	}
	if step.Status == "succeeded" && published != nil {
		if validationErr := ValidateArtifact(*published, s.required, s.sources); validationErr != nil {
			step.Status, message.Status, attempt.Status = "failed", "failed", "failed"
			step.Error, attempt.Error = validationErr.Error(), validationErr.Error()
			step.FailureKind, attempt.FailureKind = "artifact_contract", "artifact_contract"
			attempt.DraftArtifact = published
		}
	}
	completion := stepCompletion{
		reportReadOnly: s.reportReadOnly,
		run:            s.run,
		step:           step,
		agentID:        s.agent.ID,
		required:       s.required,
		attempt:        attempt,
		message:        message,
		published:      published,
		sources:        s.sources,
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	attempt, saveErr := e.persistStepCompletion(cleanup, completion)
	if saveErr != nil {
		step.Status = "failed"
		step.FailureKind = failureUnknown
		step.Error = saveErr.Error()
		if updateErr := e.Store.Write(cleanup, func(tx *store.Tx) error {
			stored, readErr := tx.Attempt(attempt.ID)
			if readErr != nil {
				return readErr
			}
			stored.Status = "failed"
			stored.Error = saveErr.Error()
			stored.FailureKind = failureUnknown
			stored.FinishedAt = domid.Now()
			if err := tx.SaveAttempt(stored); err != nil {
				return err
			}
			return tx.SaveStep(step)
		}); updateErr != nil {
			e.report(updateErr)
		}
		e.report(saveErr)
	}
	return step, attempt, saveErr
}

// persistStepCompletion writes the artifact, attempt, message and step together
// with the terminal events. The caller commits the outcome only once.
func (e *Engine) persistStepCompletion(ctx context.Context, c stepCompletion) (domexec.Attempt, error) {
	attempt := c.attempt
	message := c.message
	step := c.step
	published := c.published
	var enqueuedReflection bool
	var repeatedRoots []string
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		steps, err := tx.Steps(c.run.ID)
		if err != nil {
			return err
		}
		// Re-read the run: this step may itself have selected a workflow.
		current, err := tx.Run(c.run.ID)
		if err != nil {
			return err
		}
		formal := map[string]bool{}
		for _, final := range finalSteps(current.Input, steps) {
			formal[final.ID] = true
		}
		if current.ChangeStepID == step.ID {
			message.Content = "已定位修改目标，正在准备隔离工作目录。"
			message.ContentFormat = ""
			message.ContentBytes = len(message.Content)
			message.ContentTruncated = false
		}
		if current.TaskPromotionStepID == step.ID {
			step.Role = "task_intake"
			dispatchedInPlace := slices.ContainsFunc(steps, func(s domexec.Step) bool {
				return (s.Kind == "handoff" || s.Kind == "relay") && s.FromStepID == step.ID
			})
			if !dispatchedInPlace || strings.TrimSpace(message.Content) == "" {
				message.Content = "任务已建立，正在继续执行。"
				message.ContentFormat = ""
				message.ContentBytes = len(message.Content)
				message.ContentTruncated = false
			}
		}
		if published != nil && step.Status == "succeeded" && formal[step.ID] {
			published.ApplyAudience(step.AudienceMeta())
			if len(current.Input.ArtifactRefs) > 0 {
				ref := current.Input.ArtifactRefs[0]
				previous, err := tx.Artifact(ref.ID, ref.Version)
				if err != nil {
					return err
				}
				if previous.Type == published.Type {
					versions, err := tx.Artifacts(c.run.ThreadID)
					if err != nil {
						return err
					}
					published.ID = previous.ID
					for _, v := range versions {
						if v.ID == previous.ID {
							published.Version = max(published.Version, v.Version+1)
						}
					}
				}
			}
			if err := tx.SaveArtifact(*published); err != nil {
				return err
			}
			if err := tx.AppendEvent(c.run.ID, step.ID, c.agentID, "artifact_published", published); err != nil {
				return err
			}
		}
		if published != nil && step.Status == "succeeded" && !formal[step.ID] {
			// A root that delegated, or a superseded continuation, keeps its
			// submission as attempt evidence; it must never become formal.
			draft := *published
			attempt.DraftArtifact = &draft
		}
		if stored, readErr := tx.Attempt(attempt.ID); readErr == nil {
			stored.Status = attempt.Status
			stored.Error = attempt.Error
			stored.FailureKind = attempt.FailureKind
			stored.Recovery = attempt.Recovery
			stored.RecoveredFrom = attempt.RecoveredFrom
			stored.SessionID = attempt.SessionID
			stored.SessionMode = attempt.SessionMode
			stored.DraftArtifact = attempt.DraftArtifact
			stored.UsageKnown = attempt.UsageKnown
			stored.UsageCompleteness = attempt.UsageCompleteness
			stored.InputTokens = attempt.InputTokens
			stored.OutputTokens = attempt.OutputTokens
			stored.CacheReadTokens = attempt.CacheReadTokens
			stored.CacheCreationTokens = attempt.CacheCreationTokens
			stored.ReportedCostUSD = attempt.ReportedCostUSD
			stored.CostKnown = attempt.CostKnown
			stored.FinishedAt = attempt.FinishedAt
			attempt = stored
		}
		if digest, err := checkpointDigest(tx, c.run.ID, c.run.ThreadID, step.ID, attempt.SourceIDs, attempt.DraftArtifact); err == nil {
			attempt.CheckpointDigest = digest
		}
		if err := tx.SaveAttempt(attempt); err != nil {
			return err
		}
		if attempt.Status == "succeeded" && c.reportReadOnly && reportTask(current) {
			if err := tx.InsertOutcome(current.ID, reportScopeFact(current, attempt)); err != nil {
				e.report(err)
			}
		}
		if attempt.Status == "succeeded" && attempt.ExecutionSessionRef != "" {
			if err := acknowledgeExecutionSessionExposure(tx, attempt.ExecutionSessionRef); err != nil {
				return err
			}
		}
		if err := tx.SaveMessage(message); err != nil {
			return err
		}
		if attempt.MemorySetDigest != "" {
			if _, err := memorysvc.LinkResult(tx, attempt.ID, message.ID, attempt.Status); err != nil {
				return err
			}
		}
		if err := e.saveResourceWait(tx, c.run, step, attempt); err != nil {
			return err
		}
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		if err := tx.AppendEvent(c.run.ID, step.ID, c.agentID, "message_finished", message); err != nil {
			return err
		}
		if err := tx.AppendEvent(c.run.ID, step.ID, c.agentID, "attempt_finished", attempt); err != nil {
			return err
		}
		if step.Status == "failed" && step.FailureKind != "" && c.run.TaskID != "" {
			if e.Learning != nil {
				since := time.Now().UTC().Add(-7 * 24 * time.Hour).Format(time.RFC3339Nano)
				if roots, rErr := tx.RepeatedRootFailureTasks(c.run.WorkspaceID, step.FailureKind, since); rErr == nil && len(roots) >= 2 {
					repeatedRoots = roots
				}
			} else if enabled, err := tx.WorkspaceReflectionEnabled(c.run.WorkspaceID); err == nil && enabled {
				dedupe := domid.ContentDigestJSON([]any{"repeated_failure", c.run.WorkspaceID, step.FailureKind})
				if exists, err := tx.HasReflectionJob(c.run.WorkspaceID, dedupe); err == nil && !exists {
					since := time.Now().UTC().Add(-7 * 24 * time.Hour).Format(time.RFC3339Nano)
					if roots, err := tx.RepeatedRootFailureTasks(c.run.WorkspaceID, step.FailureKind, since); err == nil && len(roots) >= 2 {
						_, inserted, err := tx.EnqueueReflectionJob(c.run.WorkspaceID, dommem.TriggerRepeatedFailure, dedupe, dommem.ReflectionPayload{
							WorkspaceID:  c.run.WorkspaceID,
							ThreadID:     c.run.ThreadID,
							TaskID:       c.run.TaskID,
							TaskRevision: c.run.TaskRevision,
							RunID:        c.run.ID,
							FailureKind:  step.FailureKind,
							RootTaskIDs:  roots,
							Summary:      "跨根任务重复失败：" + step.FailureKind,
							EvidenceRefs: []string{"run:" + c.run.ID},
							ExpectedKind: "experience",
						})
						if err == nil && inserted {
							enqueuedReflection = true
						}
					}
				}
			}
		}
		return tx.AppendEvent(c.run.ID, step.ID, c.agentID, "step_finished", step)
	})
	if err == nil && e.Learning != nil {
		if message.ID != "" {
			e.Learning.LinkMessageAttribution(context.WithoutCancel(ctx), c.run.ID, step.ID, message.ID)
		}
		if len(repeatedRoots) >= 2 {
			_ = e.Learning.CaptureRepeatedFailure(context.WithoutCancel(ctx), c.run.WorkspaceID, c.run.ThreadID, c.run.TaskID, c.run.ID, step.FailureKind, repeatedRoots)
		}
	}
	if err == nil && enqueuedReflection && e.Memory != nil {
		e.Memory.NotifyReflection()
	}
	return attempt, err
}
