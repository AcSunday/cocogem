package engine

import (
	"context"
	"errors"
	cliadapter "github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	appctx "github.com/AcSunday/cocogem/internal/context"
	"log/slog"
	"slices"
	"strings"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type stepPreparation struct {
	memory         *memorysvc.Plan
	cleanStart     bool
	step           domexec.Step
	agent          domws.Agent
	allowed        []string
	required       string
	message        domconv.Message
	messageSeq     int
	attempt        domexec.Attempt
	handoff        Handoff
	scope          *readScope
	history        []domconv.Message
	all            []domconv.Message
	sources        []domconv.Source
	stepDeadline   time.Time
	previousDraft  *domconv.Artifact
	retiredSession string
	adapter        contract.AdapterInfo
	connection     contract.ConnectionInfo
	// skillView freezes the single disk scan + verified skill list used across
	// plan digest, session preparation, prompt catalogue, and tool mounting for
	// this attempt.
	skillView         *stepSkillView
	qaSnapshotContext string
	reviewVersion     prCandidateVersion
	stopped           bool
}

func isIndependentReviewRole(role string) bool {
	return domexec.IsIndependentReviewRole(role)
}

func isIndependentReview(step domexec.Step) bool {
	return isIndependentReviewRole(step.Role)
}

func (e *Engine) prepareReviewSnapshotContext(ctx context.Context, run domexec.Run, step domexec.Step) (string, prCandidateVersion) {
	if !isIndependentReview(step) || !e.canSnapshotPR(run) {
		return "", prCandidateVersion{}
	}
	if step.ReadOnly {
		return "", e.prCandidateVersion(ctx, run)
	}
	snapshot, err := e.Executions.RecordPRSnapshot(ctx, run.ExecutionRef)
	if err != nil {
		slog.Warn("review PR snapshot skipped; continuing in shared candidate worktree",
			"run_id", run.ID, "step_id", step.ID, "execution_ref", run.ExecutionRef, "error", err)
		return "", prCandidateVersion{}
	}
	if snapshot == nil || len(snapshot.SnapshotOIDs) == 0 {
		return "", prCandidateVersion{}
	}
	oid := snapshot.SnapshotOIDs[len(snapshot.SnapshotOIDs)-1]
	tree, err := e.Executions.CommitTreeOID(ctx, run.ExecutionRef, oid)
	if err != nil {
		return e.buildQASnapshotContext(ctx, snapshot), prCandidateVersion{}
	}
	return e.buildQASnapshotContext(ctx, snapshot), e.bindPRTree(ctx, run, tree)
}

func (e *Engine) prepareStepAttempt(ctx context.Context, run domexec.Run, step domexec.Step, history, all []domconv.Message, sourceSnapshot []domconv.Source) stepPreparation {
	memberIndex := slices.IndexFunc(run.Agents, func(a domws.Agent) bool { return a.ID == step.AgentID })
	if memberIndex < 0 {
		step.Status, step.Error = "failed", "member is outside this run roster"
		step.FailureKind = failureUnknown
		if err := e.saveStep(ctx, step, "step_finished"); err != nil {
			e.report(err)
		}
		return stepPreparation{step: step, stopped: true}
	}
	a := run.Agents[memberIndex]
	var adapter contract.AdapterInfo
	var connection contract.ConnectionInfo
	connectionKnown := false
	connectionBlocked := false
	if a.Executor != "" && e.Adapters != nil {
		var checkErr error
		adapter, checkErr = e.Adapters.Check(ctx, a.Executor)
		if checkErr != nil && !adapter.Installed {
			adapter.Reason = checkErr.Error()
		}
		if adapter.Supported {
			var connectionErr error
			connection, connectionKnown, connectionErr = e.connectionInfo(ctx, a.Executor, a.Model, a.ThinkingLevel)
			if connectionErr != nil {
				adapter.Supported = false
				adapter.Reason = "连接配置不可用: " + connectionErr.Error()
				connectionBlocked = true
			}
		}
	}
	allowed := e.allowedTools(run, a, step)
	required := ""
	message := domconv.Message{ID: domid.NewID(), ThreadID: run.ThreadID, RunID: run.ID, StepID: step.ID, AgentID: a.ID, AgentName: a.DisplayName, Role: "assistant", Status: "processing", ContentFormat: domid.ContentFormatChunksV1, CreatedAt: domid.Now()}
	message.ApplyAudience(step.AudienceMeta())
	messageSeq := 0
	step.Status = "running"
	stepHistory := appctx.FilterMessagesForMember(history, step.AgentID)
	stepAll := appctx.FilterMessagesForMember(all, step.AgentID)
	var stepSources []domconv.Source
	var handoff Handoff
	var attempt domexec.Attempt
	var memoryPlan *memorysvc.Plan
	cleanStart := false
	var scope *readScope
	var stepDeadline time.Time
	var previousDraft *domconv.Artifact
	var retiredSession string
	skillView := e.loadStepSkillView(ctx, run)
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		if current.Status != "running" {
			return errors.New("run stopped before dispatch")
		}
		if err := e.validateMember(tx, run, step.AgentID); err != nil {
			return err
		}
		if err := e.Memory.CheckThread(tx, run.WorkspaceID, run.ThreadID, step.AgentID); err != nil {
			if e.Memory == nil || !errors.Is(err, memorysvc.ErrRestrictedHistory) || !canRestartWithoutHistory(run, step) {
				return err
			}
			stepHistory, stepAll, sourceSnapshot = nil, nil, nil
			if err := tx.SealThreadSessions(run.ThreadID); err != nil {
				return err
			}
			cleanStart = true
		}
		allowed, err = e.filterAuthorizedTools(tx, run, step.AgentID, allowed)
		if err != nil {
			return err
		}
		existing, err := tx.StepAttempts(step.ID)
		if err != nil {
			return err
		}
		number := len(existing) + 1
		reason := "initial"
		recovery := ""
		recoveredFrom := ""
		if len(existing) > 0 {
			latest := existing[len(existing)-1]
			reason = "retry_after_interruption"
			recovery = "new_attempt_from_context"
			recoveredFrom = latest.ID
			switch {
			case latest.Status == "failed" && latest.FailureKind == string(cliadapter.FailureContextOverflow):
				reason = "context_fresh"
				recovery = "context_fresh"
				retiredSession = latest.SessionID
				// The overflowing native session is retired for good: sealing the
				// Cocogem row keeps the next attempt from ever resuming it, and the
				// continuation then gets the checkpoint capsule instead.
				if err := sealExecutionSession(tx, latest.ExecutionSessionRef); err != nil {
					return err
				}
			case latest.Status == "failed" && transientRetryableKind(latest.FailureKind):
				reason = autoRetryReason
				recovery = "new_attempt_after_transient_failure"
			}
			previousDraft = latest.DraftArtifact
		}
		// A transient retry continues the same bubble: append the new attempt's
		// text to the failed message. Interrupted checkpoints keep their own
		// partial message as recovery evidence.
		if reason == autoRetryReason {
			previous, findErr := tx.LatestStepMessage(run.ID, step.ID)
			switch {
			case findErr == nil && previous.Status != "completed" && previous.Status != "canceled" && previous.ContentFormat == domid.ContentFormatChunksV1:
				seq, seqErr := tx.MessageLastChunkSeq(previous.ID)
				if seqErr != nil {
					return seqErr
				}
				message, messageSeq = previous, seq
			case findErr != nil && !errors.Is(findErr, store.ErrNotFound):
				return findErr
			}
		}
		message.Status = "processing"
		message.ApplyAudience(step.AudienceMeta())
		var visErr error
		stepSources, visErr = appctx.FilterSourcesForStep(tx, run, step, sourceSnapshot)
		if visErr != nil {
			return visErr
		}
		connectionChange := ""
		if step.RetryConnectionID != "" && (!connectionKnown || step.RetryConnectionID != connection.Identity) {
			connectionChange = connectionChangedPrefix + " 恢复后才能继续原步骤"
		}
		if connectionChange == "" {
			for i := len(existing) - 1; i >= 0; i-- {
				if existing[i].Status == "blocked" {
					continue
				}
				connectionChange = connectionChanged(existing[i], connection, connectionKnown)
				break
			}
		}
		policy := domexec.ExecutionPolicy{}
		if run.ExecutionPolicy != nil {
			policy = *run.ExecutionPolicy
		}
		dispatchNow := time.Now()
		deadline, alreadyExpired := applyStepDeadline(&step, existing, policy, dispatchNow)
		attempt = domexec.Attempt{ID: domid.NewID(), RunID: run.ID, StepID: step.ID, Number: number, Status: "running", Reason: reason, Recovery: recovery, RecoveredFrom: recoveredFrom, SourceIDs: sourceIDs(stepSources), StartedAt: dispatchNow.UTC().Format(time.RFC3339Nano), LastProgress: dispatchNow.UTC().Format(time.RFC3339Nano), Executor: a.Executor, Model: a.Model, ResolvedModel: connection.ResolvedModel, ConnectionID: connection.Identity, Adapter: adapter.Adapter, CLIVersion: adapter.Version, CLIProgram: adapter.Program, CLIIdentity: adapter.Identity, SessionMode: "fresh"}
		// The message belongs to this exact attempt, so a retry cannot make the
		// UI attribute it to a newer attempt's model.
		message.AttemptID, message.Model, message.ResolvedModel = attempt.ID, attempt.Model, attempt.ResolvedModel
		if skillView.err != nil {
			attempt.Status = "blocked"
			attempt.FailureKind = failureUnknown
			if errors.Is(skillView.err, skill.ErrBundleCorrupted) {
				attempt.FailureKind = "skill_bundle_corrupted"
			}
			attempt.Error = skillView.err.Error()
			attempt.FinishedAt = domid.Now()
			step.Status = "interrupted"
			step.FailureKind = attempt.FailureKind
			step.Error = attempt.Error
			step.AttemptCount = number
			if err := tx.SaveAttempt(attempt); err != nil {
				return err
			}
			e.prepareObservation(tx, run, step, attempt)
			if err := tx.SaveStep(step); err != nil {
				return err
			}
			if err := tx.AppendEvent(run.ID, step.ID, a.ID, "attempt_started", attempt); err != nil {
				return err
			}
			return tx.AppendEvent(run.ID, step.ID, a.ID, "attempt_finished", attempt)
		}
		if connectionChange != "" || a.Executor != "" && e.Adapters != nil && !adapter.Supported {
			reason := adapter.Reason
			if reason == "" {
				reason = "adapter compatibility could not be confirmed"
			}
			attempt.Status = "blocked"
			switch {
			case connectionChange != "":
				attempt.Error = connectionChange
			case connectionBlocked:
				attempt.Error = connectionBlockedPrefix + " " + a.Executor + ": " + reason
			default:
				attempt.Error = capabilityBlockedPrefix + " " + a.Executor + ": " + reason
			}
			step.Status = "interrupted"
			if ctx.Err() != nil {
				attempt.Status = "canceled"
				attempt.Error = ctx.Err().Error()
				step.Status = "canceled"
			}
			attempt.FailureKind = "capability_blocked"
			if strings.HasPrefix(attempt.Error, connectionBlockedPrefix) || strings.HasPrefix(attempt.Error, connectionChangedPrefix) {
				attempt.FailureKind = "connection_blocked"
			}
			attempt.FinishedAt = domid.Now()
			step.Error = attempt.Error
			step.FailureKind = attempt.FailureKind
			step.AttemptCount = number
			if attempt.Status == "blocked" {
				step.ResourceWait = e.resourceWait(run, step, attempt, true)
				if step.ResourceWait != nil {
					step.Status = "failed"
				}
			}
			if err := tx.SaveAttempt(attempt); err != nil {
				return err
			}
			e.prepareObservation(tx, run, step, attempt)
			if err := e.saveResourceWait(tx, run, step, attempt); err != nil {
				return err
			}
			if err := tx.SaveStep(step); err != nil {
				return err
			}
			if err := tx.AppendEvent(run.ID, step.ID, a.ID, "attempt_started", attempt); err != nil {
				return err
			}
			return tx.AppendEvent(run.ID, step.ID, a.ID, "attempt_finished", attempt)
		}
		// A blocked preflight never reaches this point, so this is the first
		// actual dispatch of the logical step and its clock starts here.
		if step.StartedAt == "" {
			startStepClock(&step, policy, dispatchNow)
			deadline = parseMoment(step.DeadlineAt)
			alreadyExpired = expired(deadline, dispatchNow)
		}
		stepDeadline = deadline
		handoff, err = prepareStepHandoff(tx, run, step, a.ID, stepAll, stepSources)
		if err != nil {
			return err
		}
		limits := e.historyLimitsFor(a)
		selected := recentHistory(stepHistory, run.ID, limits.Messages, limits.Tokens)
		historyIDs := make([]string, 0, len(selected))
		for _, message := range selected {
			historyIDs = append(historyIDs, message.ID)
		}
		if cleanStart {
			if len(existing) != 0 {
				return memorysvc.ErrRestrictedHistory
			}
			attempt.Recovery = memoryReset
			scope = &readScope{MemberID: step.AgentID}
			allowed = nil
		} else {
			scope, err = buildReadScope(tx, run, step, historyIDs, stepSources)
			if err != nil {
				return err
			}
		}
		attempt.InputPlanDigest, err = inputPlanDigestWithView(skillView, tx, step, run, a.Model, connection, adapter, scope, allowed, stepSources)
		if err != nil {
			return err
		}
		attempt.CheckpointStart, err = checkpointDigest(tx, run.ID, run.ThreadID, step.ID, attempt.SourceIDs, previousDraft)
		if err != nil {
			return err
		}
		if alreadyExpired {
			attempt.Status = "failed"
			attempt.FailureKind = failureStepTimeout
			attempt.Error = "step_timeout: the frozen step deadline elapsed before dispatch"
			attempt.FinishedAt = domid.Now()
			step.Status = "failed"
			step.FailureKind = failureStepTimeout
			step.Error = attempt.Error
			step.AttemptCount = number
			if err := tx.SaveAttempt(attempt); err != nil {
				return err
			}
			e.prepareObservation(tx, run, step, attempt)
			if err := tx.SaveStep(step); err != nil {
				return err
			}
			if err := tx.AppendEvent(run.ID, step.ID, a.ID, "attempt_started", attempt); err != nil {
				return err
			}
			if err := tx.AppendEvent(run.ID, step.ID, a.ID, "attempt_finished", attempt); err != nil {
				return err
			}
			return tx.AppendEvent(run.ID, step.ID, a.ID, "step_finished", step)
		}
		memoryPlan, err = e.planMemory(tx, run, step, attempt, skillView)
		if err != nil {
			return err
		}
		if memoryPlan != nil {
			memoryPlan.CleanStart = cleanStart
			attempt.MemorySetDigest = memoryPlan.Digest()
			attempt.InputPlanDigest = domid.ContentDigestJSON([]string{attempt.InputPlanDigest, attempt.MemorySetDigest})
		}
		session, err := prepareExecutionSession(tx, sessionInput{
			run: run, step: step, member: a, adapter: adapter, connection: connection,
			attempt: attempt, scope: scope, sources: stepSources, skills: e.SkillRegistry(), skillView: skillView,
			memoryContinuityDigest: memoryPlan.ContinuityDigest(),
		})
		if err != nil {
			return err
		}
		if session.ID != "" {
			attempt.ExecutionSessionRef = session.ID
			attempt.SessionFingerprint = session.Fingerprint
			if session.NativeSessionID != "" {
				attempt.SessionMode = "resume"
				attempt.SessionID = session.NativeSessionID
			}
			if err := tx.SaveSession(session); err != nil {
				return err
			}
		}
		step.AttemptCount = number
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		if err := tx.SaveMessage(message); err != nil {
			return err
		}
		if err := tx.SaveAttempt(attempt); err != nil {
			return err
		}
		e.prepareObservation(tx, run, step, attempt)
		if memoryPlan != nil {
			if err := memoryPlan.Record(tx); err != nil {
				return err
			}
		}
		if err := tx.AppendEvent(run.ID, step.ID, a.ID, "step_started", step); err != nil {
			return err
		}
		if err := tx.AppendEvent(run.ID, step.ID, a.ID, "attempt_started", attempt); err != nil {
			return err
		}
		if recovery == "context_fresh" && retiredSession != "" {
			if err := tx.AppendEvent(run.ID, step.ID, a.ID, "session_retired", map[string]any{"attempt_id": recoveredFrom, "session_id": retiredSession}); err != nil {
				return err
			}
		}
		return tx.AppendEvent(run.ID, step.ID, a.ID, "message_started", message)
	})
	if err != nil {
		step.Status = "failed"
		step.FailureKind = failureUnknown
		step.Error = err.Error()
		if saveErr := e.saveStep(context.WithoutCancel(ctx), step, "step_finished"); saveErr != nil {
			e.report(saveErr)
		}
		return stepPreparation{step: step, stopped: true}
	}
	if attempt.Status == "blocked" {
		return stepPreparation{step: step, stopped: true}
	}
	if step.Status == "failed" {
		// A frozen step deadline already elapsed; no CLI was launched.
		return stepPreparation{step: step, stopped: true}
	}

	qaSnapshotContext, reviewVersion := e.prepareReviewSnapshotContext(ctx, run, step)
	return stepPreparation{
		memory:            memoryPlan,
		cleanStart:        cleanStart,
		step:              step,
		agent:             a,
		allowed:           allowed,
		required:          required,
		message:           message,
		messageSeq:        messageSeq,
		attempt:           attempt,
		handoff:           handoff,
		scope:             scope,
		history:           stepHistory,
		all:               stepAll,
		sources:           stepSources,
		stepDeadline:      stepDeadline,
		previousDraft:     previousDraft,
		retiredSession:    retiredSession,
		adapter:           adapter,
		connection:        connection,
		skillView:         skillView,
		qaSnapshotContext: qaSnapshotContext,
		reviewVersion:     reviewVersion,
	}
}
