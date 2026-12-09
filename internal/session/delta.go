package session

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	appctx "github.com/AcSunday/cocogem/internal/context"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// DeltaPayload is the exact incremental input of one resumed turn (`session_delta/v1`).
// It never repeats the static system prefix or history the native session already
// acknowledged, so long conversations stay linear.
type DeltaPayload struct {
	Protocol              string         `json:"protocol"`
	ContextEpoch          int            `json:"context_epoch"`
	Step                  string         `json:"current_step_instruction"`
	UserInput             string         `json:"current_user_input,omitempty"`
	NewMessages           []DeltaMessage `json:"new_messages,omitempty"`
	SupersededConstraints []string       `json:"superseded_constraint_refs,omitempty"`
	NewOrChangedWork      []DeltaWork    `json:"new_or_changed_work_items,omitempty"`
	Candidate             string         `json:"candidate_summary,omitempty"`
}

// DeltaMessage is one committed message the native session has not seen yet.
type DeltaMessage struct {
	ID      string `json:"message_id"`
	AgentID string `json:"agent_id,omitempty"`
	StepID  string `json:"step_id,omitempty"`
	Status  string `json:"status"`
	Content string `json:"content"`
}

// DeltaWork is one context manifest item added or changed since the last ack.
type DeltaWork struct {
	Ref     string `json:"ref"`
	Kind    string `json:"kind"`
	Digest  string `json:"digest"`
	Content string `json:"content,omitempty"`
}

// BuildDelta constructs the exact `session_delta/v1` prompt text and returns it
// alongside the session's ContextEpoch. Scope enforces hard member audience and
// parallel/retry sibling isolation on both NewMessages and NewOrChangedWork.
func BuildDelta(ctx context.Context, db *store.Store, run domexec.Run, step domexec.Step, attempt domexec.Attempt, scope *appctx.ReadScope) (string, int, error) {
	payload := DeltaPayload{Protocol: "session_delta/v1"}
	epoch := 0
	err := db.Read(ctx, func(tx *store.Tx) error {
		sess, err := tx.Session(attempt.ExecutionSessionRef)
		if err != nil {
			return err
		}
		epoch = sess.ContextEpoch
		payload.ContextEpoch = epoch
		payload.Step = step.Instruction
		if run.Input.UserAudienceMeta().VisibleToMember(step.AgentID) {
			payload.UserInput = run.Input.Message
		}
		seen := make(map[string]bool, len(sess.AcknowledgedExposedRefs))
		for _, ref := range sess.AcknowledgedExposedRefs {
			seen[ref] = true
		}
		if err := collectDeltaMessages(tx, run, step, scope, seen, &payload); err != nil {
			return err
		}
		// Mark a previously acknowledged constraint ref as superseded only when
		// the current turn carries a different digest for the same constraint key.
		currentByPrefix := map[string]string{}
		for _, ref := range sess.ExposedRefs {
			if prefix, digest, ok := constraintRefParts(ref); ok {
				currentByPrefix[prefix] = digest
			}
		}
		for _, ref := range sess.AcknowledgedExposedRefs {
			prefix, oldDigest, ok := constraintRefParts(ref)
			if !ok {
				continue
			}
			newDigest, stillPresent := currentByPrefix[prefix]
			if (!stillPresent || newDigest != oldDigest) && len(payload.SupersededConstraints) < 100 {
				payload.SupersededConstraints = append(payload.SupersededConstraints, ref)
			}
		}
		if err := collectDeltaWork(tx, run, step, seen, &payload); err != nil {
			return err
		}
		payload.Candidate = run.ProjectRoot()
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	if payload.UserInput == "" && len(payload.NewMessages) == 0 && len(payload.NewOrChangedWork) == 0 {
		payload.NewMessages = nil
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", 0, err
	}
	text := "Apply this managed session delta at the current execution boundary. Your earlier native history is context, not new input: do not restate it. Superseded constraints no longer govern. A runner acknowledgement confirms receipt only, not model compliance.\n" + string(encoded)
	return text, epoch, nil
}

func collectDeltaMessages(tx *store.Tx, run domexec.Run, step domexec.Step, scope *appctx.ReadScope, seen map[string]bool, payload *DeltaPayload) error {
	all, err := tx.Messages(run.ThreadID)
	if err != nil {
		return err
	}
	retryAncestors, err := appctx.RetryAncestorRunIDs(tx, run)
	if err != nil {
		return err
	}
	budget := 24000
	for _, message := range all {
		if message.Status != "completed" || strings.TrimSpace(message.Content) == "" {
			continue
		}
		if message.StepID == step.ID || (message.RunID == run.ID && message.Role == "user") {
			continue
		}
		if !messageVisibleForSession(run, step, message, scope, retryAncestors, false) {
			continue
		}
		if seen["message:"+message.ID] {
			continue
		}
		content := appctx.ShortTaskResult(message.Content)
		if len(content) > budget {
			continue
		}
		budget -= len(content)
		payload.NewMessages = append(payload.NewMessages, DeltaMessage{
			ID:      message.ID,
			AgentID: message.AgentID,
			StepID:  message.StepID,
			Status:  message.Status,
			Content: content,
		})
	}
	return nil
}

const (
	workContentBudget  = 24000
	maxDeltaSourceRefs = 32
)

func collectDeltaWork(tx *store.Tx, run domexec.Run, step domexec.Step, seen map[string]bool, payload *DeltaPayload) error {
	if run.ContextRef == "" {
		return nil
	}
	manifest, err := tx.ContextManifest(run.ContextRef)
	if err != nil {
		return err
	}
	var task domtask.Task
	if run.TaskID != "" {
		task, err = tx.Task(run.TaskID)
		if err != nil {
			return err
		}
		if manifest.TaskID != task.ID || task.CurrentRevision != run.TaskRevision {
			return domid.ErrConflict
		}
	}
	appended, err := tx.ContextScopeEntries(run.ContextRef)
	if err != nil {
		return err
	}
	items := append(append([]domtask.ContextItem{}, manifest.Items...), appended...)
	emitted := make(map[string]bool, len(items))
	contentBudget := workContentBudget
	emitNonSource := func(requiredOnly bool) {
		for _, item := range items {
			if item.Kind == "source" {
				continue
			}
			if requiredOnly && !(item.Required || item.Kind == "task" || item.Kind == "work") {
				continue
			}
			key := item.Ref + ":" + item.Digest
			if seen[key] || emitted[key] {
				continue
			}
			emitted[key] = true
			entry := DeltaWork{Ref: item.Ref, Kind: item.Kind, Digest: item.Digest}
			if run.TaskID != "" && contentBudget > 0 {
				if content, err := appctx.ResolveItem(tx, manifest, task, item); err == nil {
					short := appctx.ShortTaskResult(content)
					if len(short) <= contentBudget {
						entry.Content = short
						contentBudget -= len(short)
					}
				}
			}
			payload.NewOrChangedWork = append(payload.NewOrChangedWork, entry)
		}
	}
	emitNonSource(true)
	emitNonSource(false)
	sourceRefs := 0
	for _, item := range items {
		if item.Kind != "source" {
			continue
		}
		if !sourceItemVisible(tx, run, step, item.Ref, nil) {
			continue
		}
		key := item.Ref + ":" + item.Digest
		if seen[key] || seen[sourceExposureRef(item.Ref, item.Digest)] || emitted[key] {
			continue
		}
		if sourceRefs >= maxDeltaSourceRefs {
			break
		}
		emitted[key] = true
		sourceRefs++
		payload.NewOrChangedWork = append(payload.NewOrChangedWork, DeltaWork{
			Ref:    item.Ref,
			Kind:   item.Kind,
			Digest: item.Digest,
		})
	}
	return nil
}

func constraintRefParts(ref string) (prefix, digest string, ok bool) {
	base, rest, found := strings.Cut(ref, ":")
	if !found {
		return "", "", false
	}
	switch base {
	case "task", "work":
		lastColon := strings.LastIndex(rest, ":")
		if lastColon <= 0 {
			return base + ":" + rest, "", true
		}
		return base + ":" + rest[:lastColon], rest[lastColon+1:], true
	}
	return "", "", false
}

// messageVisibleForSession enforces member audience and parallel/retry isolation
// uniformly across ExecutionSession.ExposedRefs preparation and session_delta/v1.
func messageVisibleForSession(
	run domexec.Run,
	step domexec.Step,
	msg domconv.Message,
	scope *appctx.ReadScope,
	retryAncestors map[string]bool,
	allowCurrentUserPrompt bool,
) bool {
	if !msg.VisibleToMember(step.AgentID) {
		return false
	}
	if allowCurrentUserPrompt && msg.RunID == run.ID && msg.Role == "user" {
		return true
	}
	if scope != nil {
		return scope.AllowsMessage(msg.ID)
	}
	if retryAncestors[msg.RunID] && !slices.Contains(step.ContextRefs, msg.ID) {
		return false
	}
	if msg.RunID == run.ID && !slices.Contains(step.DependsOn, msg.StepID) && !slices.Contains(step.ContextRefs, msg.ID) {
		return false
	}
	return true
}

// sourceItemVisible fails closed when a manifest source record cannot be loaded
// or verified as visible to step.
func sourceItemVisible(
	tx *store.Tx,
	run domexec.Run,
	step domexec.Step,
	sourceID string,
	knownVisible map[string]bool,
) bool {
	if knownVisible[sourceID] {
		return true
	}
	src, err := tx.Source(sourceID)
	if err != nil {
		return false
	}
	ok, err := appctx.SourceVisibleToStep(tx, run, step, src)
	return err == nil && ok
}
