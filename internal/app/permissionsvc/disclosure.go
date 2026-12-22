package permissionsvc

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"slices"
	"strconv"
	"strings"
)

func lookupSources(tx *store.Tx, workspaceID string, refs []string) ([]domconv.Source, error) {
	sources := make([]domconv.Source, 0, len(refs))
	for _, id := range refs {
		source, err := tx.Source(id)
		if err != nil {
			return nil, err
		}
		if source.WorkspaceID != workspaceID {
			return nil, errorf("disclosure_denied", "source belongs to another workspace")
		}
		sources = append(sources, source)
	}
	return sources, nil
}

// derivedMessageDisclosure combines explicit evidence with everything the host
// can prove was exposed to the producing attempt. A body without refs is not a
// clean-room declaration: the attempt/session binding is the disclosure input.
// DerivedMessageDisclosure validates disclosure inheritance for a task's outgoing context references.
func DerivedMessageDisclosure(tx *store.Tx, sender domtask.Task, senderAttemptID string, refs []string) (string, string, error) {
	return derivedMessageDisclosure(tx, sender, senderAttemptID, refs)
}

func derivedMessageDisclosure(tx *store.Tx, sender domtask.Task, senderAttemptID string, refs []string) (string, string, error) {
	materials, err := lookupSources(tx, sender.WorkspaceID, refs)
	if err != nil {
		return "", "", err
	}
	if senderAttemptID == "" {
		// No producing attempt means this is host-submitted input, not a claim
		// that a model-generated body had a clean room. Explicit references still
		// constrain it; an otherwise direct user question carries no derivation.
		if len(refs) == 0 {
			visibility, exposure := domconv.DisclosureForSources([]domconv.Source{{ID: "host_input", Visibility: "project"}})
			return visibility, exposure, nil
		}
		visibility, exposure := domconv.DisclosureForSources(materials)
		return visibility, exposure, nil
	}
	attempt, err := tx.Attempt(senderAttemptID)
	if err != nil || attempt.ExecutionSessionRef == "" {
		return "", "", errorf("disclosure_denied", "sender attempt has no verifiable execution exposure")
	}
	run, err := tx.Run(attempt.RunID)
	if err != nil || run.TaskID != sender.ID || run.TaskRevision != sender.CurrentRevision {
		return "", "", errorf("disclosure_denied", "sender attempt does not belong to the current sender task revision")
	}
	steps, err := tx.Steps(run.ID)
	if err != nil {
		return "", "", err
	}
	producerMemberID := ""
	for _, step := range steps {
		if step.ID == attempt.StepID && step.RunID == run.ID {
			producerMemberID = step.AgentID
		}
	}
	if producerMemberID == "" {
		return "", "", errorf("disclosure_denied", "sender attempt identity does not match a run participant")
	}
	session, err := tx.Session(attempt.ExecutionSessionRef)
	if err != nil || session.TaskID != sender.ID || session.MemberID != producerMemberID {
		return "", "", errorf("disclosure_denied", "sender session does not match the producing run participant")
	}
	if session.Status == "revoked" || session.Status == "quarantined" {
		return "", "", errorf("authority_revoked", "sender session exposure has been revoked")
	}
	// The live global permission epoch is the only current authority boundary.
	// Retired workspace grants are history and cannot keep an old exposure valid.
	settings, err := tx.Settings()
	if err != nil {
		return "", "", err
	}
	currentEpoch := max(1, settings.PermissionEpoch)
	if currentEpoch != session.VisibilityEpoch {
		return "", "", errorf("authority_revoked", "sender session visibility epoch is no longer current")
	}
	if session.ExposureDigest != exposureRefsDigest(session.ExposedRefs) {
		return "", "", errorf("disclosure_denied", "sender session exposure proof is inconsistent")
	}
	materials = append(materials, exposureMaterials(tx, sender, attempt, run, session)...)
	if refs, err := tx.ThreadMemoryRefsThrough(run.ThreadID, senderAttemptID); err != nil {
		return "", "", err
	} else if len(refs) > 0 {
		materials = append(materials, unknownExposure("restricted-memory"))
	}
	visibility, exposure := domconv.DisclosureForSources(materials)
	return visibility, exposure, nil
}

// ExposureRefsDigest computes the canonical SHA-256 digest of exposed reference keys.
func ExposureRefsDigest(refs []string) string { return exposureRefsDigest(refs) }

func exposureRefsDigest(refs []string) string {
	sum := sha256.Sum256([]byte(strings.Join(refs, "\n")))
	return hex.EncodeToString(sum[:])
}

func exposureMaterials(tx *store.Tx, sender domtask.Task, attempt domexec.Attempt, run domexec.Run, session domexec.ExecutionSession) []domconv.Source {
	materials := []domconv.Source{}
	unknown := false
	var manifest *domtask.ContextManifest
	contextItems := []domtask.ContextItem{}
	exposedContextItems := map[string]bool{}
	if run.ContextRef != "" {
		exact, err := tx.ContextManifest(run.ContextRef)
		if err != nil || exact.TaskID != sender.ID || exact.TaskRevision != run.TaskRevision {
			return append(materials, unknownExposure("invalid-context-exposure"))
		}
		manifest = &exact
		contextItems = append(contextItems, exact.Items...)
		appended, err := tx.ContextScopeEntries(exact.ID)
		if err != nil {
			return append(materials, unknownExposure("invalid-context-exposure"))
		}
		contextItems = append(contextItems, appended...)
		for _, item := range contextItems {
			exposedContextItems[item.Ref+":"+item.Digest] = true
		}
	}
	for _, id := range attempt.SourceIDs {
		source, err := tx.Source(id)
		if err != nil || source.WorkspaceID != sender.WorkspaceID {
			unknown = true
			continue
		}
		materials = append(materials, source)
	}
	for _, exposed := range session.ExposedRefs {
		switch {
		case strings.HasPrefix(exposed, "source_id:"):
			parts := strings.Split(exposed, ":")
			if len(parts) != 3 {
				unknown = true
				continue
			}
			source, err := tx.Source(parts[1])
			if err != nil || source.WorkspaceID != sender.WorkspaceID || capturedSourceDigest(source) != parts[2] {
				unknown = true
				continue
			}
			materials = append(materials, source)
		case strings.HasPrefix(exposed, "message:"):
			parts := strings.Split(exposed, ":")
			if len(parts) != 3 {
				unknown = true
				continue
			}
			material, ok := messageExposureMaterial(tx, sender.WorkspaceID, parts[1], parts[2])
			if !ok {
				unknown = true
				continue
			}
			materials = append(materials, material)
		case strings.HasPrefix(exposed, "artifact:"):
			ref, digest, ok := strings.Cut(strings.TrimPrefix(exposed, "artifact:"), ":")
			if !ok {
				unknown = true
				continue
			}
			derived, ok := artifactExposureMaterials(tx, sender.WorkspaceID, ref, digest)
			if !ok {
				unknown = true
				continue
			}
			materials = append(materials, derived...)
		case strings.HasPrefix(exposed, "context:"):
			if manifest == nil || exposed != "context:"+manifest.ID+":"+manifest.ScopeDigest {
				unknown = true
			}
		default:
			// Startup entries are recorded as ref:digest. Their disclosure is
			// resolved from the authenticated manifest below, never guessed from
			// the reference prefix or from the member's identity.
			if !exposedContextItems[exposed] {
				unknown = true
			}
		}
	}
	if manifest == nil {
		if unknown || len(session.ExposedRefs) == 0 {
			materials = append(materials, unknownExposure("unproven-legacy-exposure"))
		}
		return materials
	}
	for _, item := range contextItems {
		switch item.Kind {
		case "task", "work":
			visibility := item.Visibility
			if visibility == "" {
				visibility = "task_chain"
			}
			materials = append(materials, domconv.Source{ID: item.Ref, Visibility: visibility, ContentDigest: item.Digest})
		case "source":
			source, err := tx.Source(item.Ref)
			if err != nil || source.WorkspaceID != sender.WorkspaceID || capturedSourceDigest(source) != item.Digest {
				unknown = true
				continue
			}
			materials = append(materials, source)
		case "dataset":
			material, ok := derivedContextMaterial(tx, sender.WorkspaceID, item)
			if !ok {
				unknown = true
				continue
			}
			materials = append(materials, material)
		default:
			unknown = true
		}
	}
	if unknown {
		materials = append(materials, unknownExposure("unproven-context-exposure"))
	}
	return materials
}

func capturedSourceDigest(source domconv.Source) string {
	if source.ContentDigest != "" {
		return source.ContentDigest
	}
	sum := sha256.Sum256([]byte(source.Content))
	return hex.EncodeToString(sum[:])
}

func messageExposureMaterial(tx *store.Tx, workspaceID, id, expectedDigest string) (domconv.Source, bool) {
	message, err := tx.Message(id)
	if err != nil {
		return domconv.Source{}, false
	}
	digest, _, _, err := tx.MessageDigest(id)
	if err != nil || digest != expectedDigest {
		return domconv.Source{}, false
	}
	material, _, ok := originalAttemptExposure(tx, workspaceID, message.RunID, message.StepID, message.AttemptID)
	return material, ok
}

func artifactExposureMaterials(tx *store.Tx, workspaceID, ref, expectedDigest string) ([]domconv.Source, bool) {
	id, rawVersion, ok := strings.Cut(ref, "@")
	version, err := strconv.Atoi(rawVersion)
	if !ok || err != nil || version < 1 {
		return nil, false
	}
	artifact, err := tx.Artifact(id, version)
	if err != nil {
		return nil, false
	}
	materials := []domconv.Source{{ID: "artifact:" + ref, ContentDigest: expectedDigest, Visibility: artifact.Visibility, ExposureDigest: artifact.ExposureDigest}}
	sources, err := lookupSources(tx, workspaceID, artifact.SourceIDs)
	if err != nil {
		return nil, false
	}
	materials = append(materials, sources...)
	producer, _, ok := originalAttemptExposure(tx, workspaceID, artifact.RunID, artifact.StepID, "")
	if !ok {
		return nil, false
	}
	return append(materials, producer), true
}

// originalAttemptExposure attributes a committed message or artifact to the
// exact producing run and step. A project-visible label cannot erase a private
// exposure inherited from its producer.
func originalAttemptExposure(tx *store.Tx, workspaceID, runID, stepID, attemptID string) (domconv.Source, string, bool) {
	run, err := tx.Run(runID)
	if err != nil || run.WorkspaceID != workspaceID || run.TaskID == "" {
		return domconv.Source{}, "", false
	}
	attempts, err := tx.StepAttempts(stepID)
	if err != nil {
		return domconv.Source{}, "", false
	}
	matches := []domexec.Attempt{}
	for _, candidate := range attempts {
		if candidate.RunID != runID || candidate.ExecutionSessionRef == "" || attemptID != "" && candidate.ID != attemptID {
			continue
		}
		matches = append(matches, candidate)
	}
	if len(matches) != 1 {
		return domconv.Source{}, "", false
	}
	producer, ok, err := producerExposure(tx, workspaceID, run.TaskID, matches[0].ID)
	return producer, matches[0].ID, ok && err == nil
}

func derivedContextMaterial(tx *store.Tx, workspaceID string, item domtask.ContextItem) (domconv.Source, bool) {
	id, version, ok := strings.Cut(item.Ref, "@")
	if !ok {
		return domconv.Source{}, false
	}
	revision, err := strconv.Atoi(version)
	if err != nil || revision < 1 {
		return domconv.Source{}, false
	}
	material := domconv.Source{ID: item.Ref, ContentDigest: item.Digest}
	switch item.Kind {
	case "dataset":
		tasks, err := tx.Tasks(workspaceID)
		if err != nil {
			return domconv.Source{}, false
		}
		found := false
		for _, task := range tasks {
			datasets, err := tx.Datasets(task.ID)
			if err != nil {
				return domconv.Source{}, false
			}
			for _, dataset := range datasets {
				if dataset.ID == id && dataset.Revision == revision {
					material.Visibility, material.ExposureDigest, found = dataset.Visibility, dataset.ExposureDigest, true
				}
			}
		}
		if !found {
			return domconv.Source{}, false
		}
	default:
		return domconv.Source{}, false
	}
	if material.Visibility == "" {
		material.Visibility = "private"
	}
	return material, true
}

func unknownExposure(id string) domconv.Source {
	return domconv.Source{ID: fmt.Sprintf("unknown:%s", id), Visibility: "private", ContentDigest: "unknown"}
}

// producerExposure folds an attempt's complete exposure into any derived
// record, including records whose author omitted explicit source references.
func producerExposure(tx *store.Tx, workspaceID, taskID, attemptID string) (domconv.Source, bool, error) {
	if attemptID == "" {
		return domconv.Source{}, false, nil
	}
	if taskID == "" {
		attempt, err := tx.Attempt(attemptID)
		if err != nil {
			return domconv.Source{}, false, errorf("disclosure_denied", "producer attempt is unavailable")
		}
		run, err := tx.Run(attempt.RunID)
		if err != nil {
			return domconv.Source{}, false, err
		}
		taskID = run.TaskID
	}
	task, err := tx.Task(taskID)
	if err != nil || task.WorkspaceID != workspaceID {
		return domconv.Source{}, false, errorf("disclosure_denied", "producer attempt task is outside this workspace")
	}
	visibility, exposure, err := derivedMessageDisclosure(tx, task, attemptID, nil)
	if err != nil {
		return domconv.Source{}, false, err
	}
	return domconv.Source{ID: "attempt:" + attemptID, Visibility: visibility, ExposureDigest: exposure}, true, nil
}

// InheritAttemptDisclosure is used by artifact publication so explicit citations
// cannot launder private manifest, memory or later paged-read exposure.
func InheritAttemptDisclosure(tx *store.Tx, run domexec.Run, attemptID string, sources []domconv.Source) (string, string, error) {
	materials := slices.Clone(sources)
	if run.TaskID == "" && attemptID != "" {
		if refs, err := tx.ThreadMemoryRefsThrough(run.ThreadID, attemptID); err != nil {
			return "", "", err
		} else if len(refs) > 0 {
			materials = append(materials, unknownExposure("restricted-memory"))
		}
	}
	if run.TaskID != "" && attemptID != "" {
		producer, ok, err := producerExposure(tx, run.WorkspaceID, run.TaskID, attemptID)
		if err != nil {
			return "", "", err
		}
		if ok {
			materials = append(materials, producer)
		}
	}
	visibility, exposure := domconv.DisclosureForSources(materials)
	return visibility, exposure, nil
}
