package project

import (
	"encoding/json"
	"fmt"

	"github.com/AcSunday/cocogem/internal/contextplan"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"

	// PrepareContextInTx derives the eligible scope from authoritative records,
	// then persists the exact brief shared by every attempt in this Run segment.
	// A retry must name its original accepted revision; it cannot silently move to
	// a newer goal while reusing the old execution plan.
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
)

func (s *Service) PrepareContextInTx(tx *store.Tx, taskID string, taskRevision, hostInput int) (domtask.ContextManifest, error) {
	task, err := tx.Task(taskID)
	if err != nil {
		return domtask.ContextManifest{}, err
	}
	if taskRevision < 1 || task.CurrentRevision != taskRevision {
		return domtask.ContextManifest{}, errorf("revision_conflict", "task revision changed; create a new accepted execution segment")
	}
	revision, err := tx.TaskRevision(taskID, taskRevision)
	if err != nil {
		return domtask.ContextManifest{}, err
	}
	entries := []domtask.ContextEntry{}
	addRequired := func(ref, kind, content string) error {
		entries = append(entries, domtask.ContextEntry{Ref: ref, Kind: kind, Digest: contextplan.Digest(content), Visibility: "task_chain", Required: true, Content: content})
		return nil
	}
	revisionJSON, err := json.Marshal(revision)
	if err != nil {
		return domtask.ContextManifest{}, err
	}
	if err := addRequired(fmt.Sprintf("task:%s@%d", task.ID, taskRevision), "task", string(revisionJSON)); err != nil {
		return domtask.ContextManifest{}, err
	}

	tasks, err := tx.Tasks(task.WorkspaceID)
	if err != nil {
		return domtask.ContextManifest{}, err
	}
	now := s.now()
	for _, related := range tasks {
		if related.CollaborationScopeID != task.CollaborationScopeID {
			continue
		}
		canShare := func(visibility string) bool {
			switch visibility {
			case "private":
				return related.ID == task.ID
			case "role":
				return related.ID == task.ID && related.OwnerMemberID == task.OwnerMemberID
			default:
				return true
			}
		}
		completions, err := tx.Completions(related.ID)
		if err != nil {
			return domtask.ContextManifest{}, err
		}
		effects, err := tx.Effects(related.ID)
		if err != nil {
			return domtask.ContextManifest{}, err
		}
		questions, err := tx.Questions(related.ID)
		if err != nil {
			return domtask.ContextManifest{}, err
		}
		work := struct {
			Task        domtask.Task               `json:"task"`
			Completions []domtask.CompletionRecord `json:"completions"`
			Effects     []domtask.EffectRecord     `json:"effects"`
			Questions   []domtask.Question         `json:"questions"`
		}{Task: related, Completions: completions, Effects: effects, Questions: questions}
		encoded, err := json.Marshal(work)
		if err != nil {
			return domtask.ContextManifest{}, err
		}
		if err := addRequired(fmt.Sprintf("work:%s@%d", related.ID, related.CurrentRevision), "work", string(encoded)); err != nil {
			return domtask.ContextManifest{}, err
		}
		sources, err := tx.Sources(related.ThreadID)
		if err != nil {
			return domtask.ContextManifest{}, err
		}
		for _, source := range sources {
			if !canShare(source.Visibility) {
				continue
			}
			visibility := source.Visibility
			if visibility == "" {
				visibility = "task_chain"
			}
			entries = append(entries, domtask.ContextEntry{Ref: source.ID, Kind: "source", Digest: contextplan.Digest(source.Content), Visibility: visibility})
		}
		datasets, err := tx.Datasets(related.ID)
		if err != nil {
			return domtask.ContextManifest{}, err
		}
		for _, dataset := range datasets {
			if !canShare(dataset.Visibility) {
				continue
			}
			encoded, err := json.Marshal(dataset)
			if err != nil {
				return domtask.ContextManifest{}, err
			}
			entries = append(entries, domtask.ContextEntry{Ref: fmt.Sprintf("dataset:%s@%d", dataset.ID, dataset.Revision), Kind: "dataset", Digest: contextplan.Digest(string(encoded)), Visibility: dataset.Visibility, Content: string(encoded)})
		}
	}
	manifest, err := contextplan.Build(domtask.EligibleScope{
		WorkspaceID: task.WorkspaceID, TaskID: task.ID, TaskRevision: taskRevision,
		CollaborationScopeID: task.CollaborationScopeID, GrantEpoch: 0, Entries: entries,
	}, domtask.ContextBudget{HostInput: hostInput, WindowSource: "unknown"})
	if err != nil {
		return domtask.ContextManifest{}, err
	}
	manifest.ID = domid.NewID()
	manifest.CreatedAt = now
	if err := tx.SaveContextManifest(manifest); err != nil {
		return domtask.ContextManifest{}, err
	}
	return manifest, nil
}

// ContextHostInput chooses the strictest declared member budget for a Run-wide
// startup manifest. Zero members retain the conservative platform default.
func ContextHostInput(run domexec.Run) int {
	hostInput := 0
	for _, member := range run.Agents {
		if member.ContextSize > 0 && (hostInput == 0 || member.ContextSize < hostInput) {
			hostInput = member.ContextSize
		}
	}
	return hostInput
}

// ContextInputDigest binds both the accepted task and rendered scope to a Run.
func ContextInputDigest(view TaskView, manifest domtask.ContextManifest, messageID string, in domexec.RunInput) string {
	return Digest(struct {
		TaskRevision   domtask.TaskRevision `json:"task_revision"`
		Message        string               `json:"message"`
		Input          domexec.RunInput     `json:"input"`
		ContextID      string               `json:"context_manifest_id"`
		ScopeDigest    string               `json:"scope_digest"`
		RenderedDigest string               `json:"rendered_digest"`
	}{TaskRevision: view.Revision, Message: messageID, Input: in, ContextID: manifest.ID, ScopeDigest: manifest.ScopeDigest, RenderedDigest: manifest.RenderedDigest})
}
