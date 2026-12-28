package tasksvc

import (
	"fmt"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// DeliveredRefs returns only exact references named in a successful run.
// The completion validator independently resolves each reference to content.
func DeliveredRefs(run domexec.Run) []string {
	if run.Status != "succeeded" || run.Delivery == nil {
		return nil
	}
	refs := make([]string, 0, len(run.Delivery.ArtifactRefs)+len(run.Delivery.MessageIDs))
	for _, a := range run.Delivery.ArtifactRefs {
		refs = append(refs, fmt.Sprintf("artifact:%s@v%d", a.ID, a.Version))
	}
	for _, id := range run.Delivery.MessageIDs {
		refs = append(refs, "message:"+id)
	}
	return refs
}

func PassedCriteria(rev domtask.TaskRevision, refs []string) []domtask.CriterionResult {
	var results []domtask.CriterionResult
	for _, criterion := range rev.Acceptance {
		if criterion.Required {
			results = append(results, domtask.CriterionResult{CriterionID: criterion.CriterionID, Result: "passed", Evidence: refs, Limitations: []string{}})
		}
	}
	return results
}

// AcceptChildrenInTx is used only for an explicit human decision on the
// complete, versioned subtree. A barrier may wake its parent after a failure.
// That is never evidence that the failed child can be accepted.
func (s *Service) AcceptChildrenInTx(tx *store.Tx, tree []domtask.Task, judge string) error {
	if len(tree) < 2 {
		return nil
	}
	ws, err := tx.Workspace(tree[0].WorkspaceID)
	if err != nil {
		return err
	}
	views, _, err := batchTaskViews(tx, tree, []domws.Workspace{ws}, false)
	if err != nil {
		return err
	}
	for _, v := range views[1:] {
		child := v.Task
		if child.Status == "completed" && child.EvaluationStatus == "current" {
			if count := len(v.Completions); count != 0 && v.Completions[count-1].AutoDelivery.Incomplete() {
				return domid.ErrConflict
			}
			continue
		}
		if child.Status != "ready" || child.CurrentRunID != "" || v.Progress == nil || v.Progress.Phase != "review" || v.Progress.Decisions != 0 {
			return errorf("evidence_stale", "子任务还有待解决的事项，已暂停验收")
		}
		latest, err := tx.Run(v.LastRunID)
		if err != nil {
			return err
		}
		refs := DeliveredRefs(latest)
		in := RecordCompletionInput{EvaluationGeneration: child.EvaluationGeneration, InputSnapshotDigest: v.Revision.Digest, CandidateRefs: refs, Results: PassedCriteria(v.Revision, refs), JudgeMemberID: judge, EvidenceProducer: "human_confirmed"}
		_, rec, err := s.validateCompletionInTx(tx, child.ID, in, false, nil)
		if err != nil {
			return err
		}
		if !rec.Accepted(child, v.Revision) || len(refs) == 0 {
			return domid.ErrConflict
		}
		if err := tx.InsertCompletion(rec); err != nil {
			return err
		}
		child.Status, child.EvaluationStatus, child.UpdatedAt = "completed", "current", s.now()
		if err := tx.SaveTask(child, child.CurrentRevision); err != nil {
			return err
		}
	}
	return nil
}
