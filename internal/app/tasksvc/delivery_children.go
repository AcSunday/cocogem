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

// Use the same proof for the task list, completion notices and a human
// decision. Unversioned historical single-task deliveries keep their path.
func checkedDeliveryViews(tx *store.Tx, tree []domtask.Task) ([]TaskView, error) {
	if len(tree) == 0 {
		return nil, domid.ErrConflict
	}
	if len(tree) == 1 && (tree[0].ChangeTarget == nil || tree[0].PR == nil) {
		return nil, nil
	}
	ws, err := tx.Workspace(tree[0].WorkspaceID)
	if err != nil {
		return nil, err
	}
	views, _, err := batchTaskViews(tx, tree, []domws.Workspace{ws}, false)
	return views, err
}

// PrepareAcceptanceInTx checks the root and accepts verified children as
// part of one human decision. A child waking its parent is not a verdict.
func (s *Service) PrepareAcceptanceInTx(tx *store.Tx, tree []domtask.Task, judge string) error {
	return s.prepareChildren(tx, tree, judge, "")
}

func (s *Service) PrepareVerifiedChildren(tx *store.Tx, tree []domtask.Task, judge, subject string) error {
	if subject == "" || len(tree) < 2 || tree[0].Automation == nil || tree[0].Automation.Category != domtask.ScopeCombination {
		return domid.ErrConflict
	}
	return s.prepareChildren(tx, tree, judge, subject)
}

func (s *Service) prepareChildren(tx *store.Tx, tree []domtask.Task, judge, subject string) error {
	views, err := checkedDeliveryViews(tx, tree)
	if err != nil || len(views) == 0 {
		return err
	}
	if p := views[0].Progress; p == nil || subject == "" && p.Phase != "review" || p.Decisions != 0 {
		return errorf("evidence_stale", "当前交付仍有未完成的检查，请先核对后再验收")
	}
	for _, v := range views[1:] {
		child := v.Task
		if child.Status == "canceled" {
			continue
		}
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
		var proof *domtask.CompletionDelivery
		if subject != "" {
			in.EvidenceProducer = "host_observed"
			in.SubjectDigest = Digest([]any{subject, child.ID, child.PR, refs})
			proof = &domtask.CompletionDelivery{Automatic: true}
		}
		_, rec, err := s.validateCompletionInTx(tx, child.ID, in, proof != nil, proof)
		if err != nil {
			return err
		}
		if !rec.Accepted(child, v.Revision) || len(refs) == 0 {
			return domid.ErrConflict
		}
		rec.ViaParent = true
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
