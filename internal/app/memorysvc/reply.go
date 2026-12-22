package memorysvc

import (
	"fmt"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

var errRestrictedReply = fmt.Errorf("restricted reply: %w", sqlite.ErrNotFound)

// An assistant reply needs its own producer proof even when there are no
// cited sources. Only the excerpt expressly reviewed by the user is shared.
func replyProof(tx *sqlite.Tx, run execution.Run, m conversation.Message) (string, error) {
	restricted, err := tx.MemorySourceRestricted(m.ThreadID, m.AttemptID)
	if err != nil {
		return "", err
	}
	if restricted || m.AttemptID == "" || m.AgentID == "" || run.Status != "succeeded" {
		return "", errRestrictedReply
	}
	refs, err := tx.ThreadMemoryRefsThrough(m.ThreadID, m.AttemptID)
	if err != nil {
		return "", err
	}
	if len(refs) > 0 {
		return "", errRestrictedReply
	}
	attempt, err := tx.Attempt(m.AttemptID)
	if err != nil {
		return "", err
	}
	if attempt.RunID != m.RunID || attempt.StepID != m.StepID || attempt.Status != "succeeded" || attempt.ExecutionSessionRef == "" {
		return "", errRestrictedReply
	}
	session, err := tx.Session(attempt.ExecutionSessionRef)
	if err != nil {
		return "", err
	}
	settings, err := tx.Settings()
	if err != nil {
		return "", err
	}
	if session.MemberID != m.AgentID || session.ThreadID != m.ThreadID || session.TaskID != run.TaskID ||
		session.Status == "revoked" || session.Status == "quarantined" || session.VisibilityEpoch != max(1, settings.PermissionEpoch) ||
		session.Fingerprint == "" || session.Fingerprint != attempt.SessionFingerprint ||
		session.ExposureDigest != permissionsvc.ExposureRefsDigest(session.ExposedRefs) {
		return "", errRestrictedReply
	}
	steps, err := tx.Steps(run.ID)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(steps, func(step execution.Step) bool {
		return step.ID == m.StepID && step.AgentID == m.AgentID && step.Status == "succeeded" &&
			(step.Audience == "" || step.Audience == conversation.AudiencePublic) && step.BlindBatchID == "" && len(step.VisibleTo) == 0
	}) {
		return "", errRestrictedReply
	}

	materials := []conversation.Source{}
	for _, ref := range attempt.SourceIDs {
		source, err := tx.Source(ref)
		if err != nil {
			return "", err
		}
		if source.WorkspaceID != run.WorkspaceID || source.ThreadID != m.ThreadID || source.BlindBatchID != "" ||
			(source.Audience != "" && source.Audience != conversation.AudiencePublic) || len(source.VisibleTo) > 0 ||
			(source.Visibility != "project" && source.Visibility != "project-visible") {
			return "", errRestrictedReply
		}
		materials = append(materials, source)
	}
	// Preserve project-source forwarding only when the existing disclosure
	// service can prove the complete attempt, not just its explicit citations.
	if len(materials) > 0 {
		visibility, proof, err := permissionsvc.InheritAttemptDisclosure(tx, run, m.AttemptID, materials)
		if err != nil || visibility != "project" || run.TaskID == "" {
			return "", errRestrictedReply
		}
		return proof, nil
	}
	allowed := map[string]bool{}
	if run.TaskID != "" {
		if run.Delivery == nil || !slices.Contains(run.Delivery.MessageIDs, m.ID) || run.ContextRef == "" {
			return "", errRestrictedReply
		}
		current, err := tx.Task(run.TaskID)
		if err != nil {
			return "", err
		}
		if current.WorkspaceID != run.WorkspaceID || current.ThreadID != m.ThreadID || current.CurrentRevision != run.TaskRevision {
			return "", errRestrictedReply
		}
		manifest, err := tx.ContextManifest(run.ContextRef)
		if err != nil {
			return "", err
		}
		if manifest.TaskID != run.TaskID || manifest.TaskRevision != run.TaskRevision || manifest.ScopeDigest == "" {
			return "", errRestrictedReply
		}
		allowed["context:"+manifest.ID+":"+manifest.ScopeDigest] = true
		items, err := tx.ContextScopeEntries(manifest.ID)
		if err != nil {
			return "", err
		}
		for _, item := range append(manifest.Items, items...) {
			if (item.Kind != "task" && item.Kind != "work") || item.Digest == "" ||
				(item.Visibility != "" && item.Visibility != "task_chain" && item.Visibility != "project") {
				return "", errRestrictedReply
			}
			allowed[item.Ref+":"+item.Digest] = true
		}
	}
	seen := false
	evidence := []string{session.ID, session.Fingerprint}
	for _, ref := range session.ExposedRefs {
		if allowed[ref] {
			seen = true
			evidence = append(evidence, ref)
			continue
		}
		if !strings.HasPrefix(ref, "message:") {
			return "", errRestrictedReply
		}
		msgID, expected, _ := strings.Cut(strings.TrimPrefix(ref, "message:"), ":")
		earlier, err := tx.MessagePrecedes(msgID, m.ID)
		if err != nil {
			return "", err
		}
		if !earlier {
			continue
		}
		input, err := tx.Message(msgID)
		if err != nil {
			return "", err
		}
		if input.ThreadID != m.ThreadID || input.Status != "completed" || input.Role != "user" || input.AgentID != "" ||
			input.BlindBatchID != "" || len(input.VisibleTo) > 0 || (input.Audience != "" && input.Audience != conversation.AudiencePublic) {
			return "", errRestrictedReply
		}
		digest, _, _, err := tx.MessageDigest(msgID)
		if err != nil {
			return "", err
		}
		if expected != "" && digest != expected {
			return "", errRestrictedReply
		}
		evidence = append(evidence, msgID, digest)
		seen = true
	}
	if !seen {
		return "", errRestrictedReply
	}
	return id.ContentDigestJSON(evidence), nil
}
