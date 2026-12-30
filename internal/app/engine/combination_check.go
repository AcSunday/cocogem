package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

type jointTestInput struct {
	Order     []string `json:"order"`
	Target    string   `json:"target"`
	Toolchain string   `json:"toolchain,omitempty"`
	Filter    string   `json:"filter,omitempty"`
}

func (e *Engine) jointInput(ctx context.Context, run domexec.Run, step domexec.Step, order []string) (deliveryDecision, error) {
	var d deliveryDecision
	if e.Executions == nil || run.TaskID == "" || run.Input.PlanOnly || run.ChangeTarget != nil || step.ReadOnly || !isIndependentReview(step) || step.AgentID == step.FromAgentID || step.FromStepID == "" || !slices.Contains(run.GrantActions, "run_test") {
		return d, errDeliveryChanged
	}
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		tree, err := tx.TaskTree(run.TaskID)
		if err != nil {
			return err
		}
		if len(tree) < 2 || tree[0].ParentID != "" || tree[0].CurrentRunID != run.ID {
			return errDeliveryChanged
		}
		d, err = e.combinationParts(tx, tree[0], run, tree)
		if err != nil {
			return err
		}
		if !d.allowed() || d.isAuthor(step.AgentID) {
			return errDeliveryChanged
		}
		if order != nil {
			deps, err := tx.Dependencies(run.WorkspaceID)
			if err != nil {
				return err
			}
			if !d.permitsOrder(order, deps) {
				return errors.New("order must contain every candidate once with dependencies before consumers")
			}
		}
		return nil
	})
	return d, err
}

func (e *Engine) combinationTools(ctx context.Context, run domexec.Run, s domexec.Step) []contract.Tool {
	d, err := e.jointInput(ctx, run, s, nil)
	if err != nil {
		return nil
	}
	var names []string
	for _, p := range d.batch {
		names = append(names, fmt.Sprintf("%s = %q", p.task.ID, filepath.Base(p.task.ChangeTarget.Root)))
	}
	return []contract.Tool{{Name: "verify_combination", Description: "Verify the proposed service rollout in isolated snapshots. Supply every child ID in dependency order. Target the child with an existing integration suite that exercises every candidate including its own. The host checks intermediate versions and expects assertion failures when each repository's changed contents are withheld. After success submit a combination risk assessment. Candidates: " + strings.Join(names, ", "), Schema: map[string]any{
		"type": "object", "required": []string{"order", "target"}, "additionalProperties": false,
		"properties": map[string]any{"order": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "target": map[string]any{"type": "string"}, "toolchain": map[string]any{"type": "string"}, "filter": map[string]any{"type": "string"}},
	}}}
}

func (x *stepRuntime) verifyCombination(ctx context.Context, raw json.RawMessage) (string, error) {
	attempt := x.attemptSnapshot()
	x.mu.Lock()
	x.combination = nil
	x.mu.Unlock()
	var in jointTestInput
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
	}
	if attempt.ID == "" || len(in.Order) == 0 || !slices.Contains(in.Order, in.Target) {
		return "", errors.New("choose a test project and a complete rollout order")
	}
	e := x.engine
	d, err := e.jointInput(ctx, x.run, x.step, in.Order)
	if err != nil {
		return "", err
	}
	if in.Toolchain == "" {
		in.Toolchain = "auto"
	}
	dirs := map[string]string{}
	for _, part := range d.batch {
		t := part.task
		dir, err := filepath.Rel(x.run.Workspace.Root, t.ChangeTarget.Root)
		if err != nil || !filepath.IsLocal(dir) || dir == "." {
			return "", errDeliveryChanged
		}
		for _, p := range dirs {
			if strings.HasPrefix(dir+"/", p+"/") || strings.HasPrefix(p+"/", dir+"/") {
				return "", errDeliveryChanged
			}
		}
		dirs[t.ID] = dir
	}
	test := toolexec.RunTestInput{Toolchain: in.Toolchain, Kind: "test", Target: dirs[in.Target], Filter: in.Filter}
	check := &domexec.CombinationCheck{Order: in.Order, Snapshot: d.digest, AttemptID: attempt.ID}
	var suite string
	for n := 1; n <= len(in.Order); n++ {
		evidence, err := x.checkPrefix(ctx, d, in.Order[:n], dirs, test, suite)
		if err != nil {
			return "", fmt.Errorf("rollout step %d: %w", n, err)
		}
		suite = evidence.Receipt.SuiteDigest
		check.Checks = append(check.Checks, tasksvc.Digest([]any{evidence.Command, evidence.WorkspaceSHA256, evidence.Receipt}))
	}
	latest, err := e.jointInput(ctx, x.run, x.step, in.Order)
	if err != nil || latest.digest != d.digest {
		return "", errDeliveryChanged
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.attempt.ID != attempt.ID || x.closed {
		return "", errDeliveryChanged
	}
	x.combination = check
	return fmt.Sprintf("Verified %d intermediate and final versions, including per-repository controls. Describe compatibility and partial failure recovery in submit_review_verdict.", len(check.Checks)), nil
}

func (x *stepRuntime) checkPrefix(ctx context.Context, d deliveryDecision, prefix []string, dirs map[string]string, test toolexec.RunTestInput, suite string) (toolexec.TestResult, error) {
	var none toolexec.TestResult
	scratch, err := os.MkdirTemp("", "cocogem-joint-*")
	if err != nil {
		return none, err
	}
	defer os.RemoveAll(scratch)
	root := filepath.Join(scratch, "versions")
	for _, p := range d.batch {
		t := p.task
		oid := t.PR.BaseSHA
		if slices.Contains(prefix, t.ID) {
			oid = t.PR.HeadCommitSHA
		}
		if err := x.engine.Executions.ExportVersion(ctx, t.ChangeTarget.Root, oid, filepath.Join(root, dirs[t.ID])); err != nil {
			return none, err
		}
	}
	r, err := toolexec.RunIsolatedTest(ctx, root, test)
	if err != nil {
		return none, err
	}
	if !r.Verified() || suite != "" && r.Receipt.SuiteDigest != suite {
		return none, errors.New("integration checks failed or the verified suite changed")
	}
	if suite == "" {
		for _, p := range d.batch {
			pr := p.task.PR
			if !x.engine.Executions.TestPlanUnchanged(ctx, pr.ExecutionID, pr.BaseSHA, pr.Verification.TreeOID, toolexec.TestPlanMatcher(r.Toolchain, ".")) {
				return none, errors.New("the integration test definition differs from the trusted base")
			}
		}
	}
	// A single-project unit suite must never stand in for integration proof.
	// Probe the runner's own project too. A missing runner or a build error
	// is not an assertion failure from the same suite.
	if len(prefix) == len(d.batch) {
		for _, p := range d.batch {
			t := p.task
			path, hidden := filepath.Join(root, dirs[t.ID]), filepath.Join(scratch, "withheld")
			if err := os.Rename(path, hidden); err != nil {
				return none, err
			}
			if err := x.engine.Executions.ExportControl(ctx, t.ChangeTarget.Root, t.PR.BaseSHA, t.PR.HeadCommitSHA, path); err != nil {
				return none, err
			}
			touchedCode, _ := x.engine.Executions.TouchedCodeModule(ctx, t.ChangeTarget.Root, t.PR.BaseSHA, t.PR.HeadCommitSHA)
			control, err := toolexec.RunIsolatedTest(ctx, root, test)
			if err != nil {
				return none, err
			}
			validAssertionFailure := control.Receipt.Valid() && control.Receipt.Failed > 0 && control.Receipt.SuiteDigest == r.Receipt.SuiteDigest
			// Withholding a real Go/Python/TS source module triggers a compile or
			// import error rather than a clean runner receipt; allow that only
			// when the child actually touched a code module and output wasn't truncated.
			validDependencyBreak := !control.Receipt.Valid() && touchedCode && !control.Truncated
			if control.ExitCode <= 0 || control.TimedOut || control.WorkspaceChanged ||
				control.WorkspaceSHA256 == "" || control.WorkspaceSHA256 == r.WorkspaceSHA256 ||
				(!validAssertionFailure && !validDependencyBreak) {
				return none, fmt.Errorf("suite did not demonstrate dependency on child %s", t.ID)
			}
			if err := os.RemoveAll(path); err != nil {
				return none, err
			}
			if err := os.Rename(hidden, path); err != nil {
				return none, err
			}
		}
	}
	return r, nil
}
