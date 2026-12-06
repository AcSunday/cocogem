package session

import (
	"context"
	"encoding/json"
	"strings"

	appctx "github.com/AcSunday/cocogem/internal/context"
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
// alongside the session's ContextEpoch.
func BuildDelta(ctx context.Context, db *store.Store, run domexec.Run, step domexec.Step, attempt domexec.Attempt) (string, int, error) {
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
		payload.UserInput = run.Input.Message
		seen := make(map[string]bool, len(sess.AcknowledgedExposedRefs))
		for _, ref := range sess.AcknowledgedExposedRefs {
			seen[ref] = true
		}
		if err := collectDeltaMessages(tx, run, step, seen, &payload); err != nil {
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
		if err := collectDeltaWork(tx, run, seen, &payload); err != nil {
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

func collectDeltaMessages(tx *store.Tx, run domexec.Run, step domexec.Step, seen map[string]bool, payload *DeltaPayload) error {
	all, err := tx.Messages(run.ThreadID)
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

func collectDeltaWork(tx *store.Tx, run domexec.Run, seen map[string]bool, payload *DeltaPayload) error {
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
	for _, item := range items {
		if seen[item.Ref+":"+item.Digest] {
			continue
		}
		entry := DeltaWork{Ref: item.Ref, Kind: item.Kind, Digest: item.Digest}
		if run.TaskID != "" {
			if content, err := appctx.ResolveItem(tx, manifest, task, item); err == nil {
				entry.Content = appctx.ShortTaskResult(content)
			}
		}
		payload.NewOrChangedWork = append(payload.NewOrChangedWork, entry)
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
