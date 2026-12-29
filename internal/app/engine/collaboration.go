package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/usagesvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"

	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"
	"github.com/AcSunday/cocogem/internal/tool/registry"

	// effectiveCollaborationPolicy resolves the live intra-run collaboration limits.
	// Runs owned by a durable task read the task's current BudgetAccount so mid-run
	// budget adjustments take effect immediately; taskless conversations use their
	// run snapshot (or the product defaults for legacy runs).
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func (e *Engine) effectiveCollaborationPolicy(tx *store.Tx, run domexec.Run) domtask.BudgetPolicy {
	if run.TaskID != "" && run.BudgetAccountID != "" {
		if account, err := tx.BudgetAccount(run.BudgetAccountID); err == nil {
			return domtask.NormalizeBudgetPolicy(account.Policy)
		}
	}
	if run.CollaborationPolicy != nil {
		return domtask.NormalizeBudgetPolicy(*run.CollaborationPolicy)
	}
	return domtask.DefaultBudgetPolicy()
}

type handoffInput struct {
	RequestID     string   `json:"request_id"`
	TargetAgentID string   `json:"target_agent_id"`
	Task          string   `json:"task"`
	Role          string   `json:"role"`
	Mode          string   `json:"mode,omitempty"`
	Audience      string   `json:"audience,omitempty"`
	VisibleTo     []string `json:"visible_to,omitempty"`
	ContextRefs   []string `json:"context_refs,omitempty"`
}

// stepSkillView captures one frozen skill view (either a verified SQLite
// bound bundle for modern Runs, or a legacy disk snapshot for pre-migration
// Runs) so plan digest, session fingerprint, prompt catalogue, and read_skill
// tool mounting share the exact same view.
type stepSkillView struct {
	bound   *skill.BoundView
	snap    *skill.Snapshot
	enabled []skill.Info
	err     error
}

func newStepSkillView(reg *skill.Registry, run domexec.Run) *stepSkillView {
	if reg == nil {
		reg = defaultSkillRegistry()
	}
	snap := reg.Snapshot(run.Workspace.Root)
	return &stepSkillView{
		snap:    snap,
		enabled: enabledSkillInfosFrom(snap, run),
	}
}

func (e *Engine) loadStepSkillView(ctx context.Context, run domexec.Run) *stepSkillView {
	if e != nil && e.Store != nil && run.ID != "" {
		var bindingFound bool
		var bundleDigest string
		var resolvedDigestErr error
		var view *skill.BoundView
		readErr := e.Store.Read(ctx, func(tx *store.Tx) error {
			binding, err := tx.RunSkillBinding(run.ID)
			if errors.Is(err, store.ErrNotFound) {
				if run.SkillBundleDigest != "" {
					resolvedDigestErr = fmt.Errorf("%w: missing run_skill_bindings row for %s", skill.ErrBundleCorrupted, run.ID)
				}
				return nil
			}
			if err != nil {
				return err
			}
			bindingFound = true
			if run.SkillBundleDigest != "" && run.SkillBundleDigest != binding.BundleDigest {
				resolvedDigestErr = fmt.Errorf("%w: run bundle digest mismatch", skill.ErrBundleCorrupted)
				return nil
			}
			bundleDigest = binding.BundleDigest
			resolved, err := tx.LoadSkillBundle(bundleDigest)
			if err != nil {
				resolvedDigestErr = fmt.Errorf("%w: %v", skill.ErrBundleCorrupted, err)
				return nil
			}
			v, err := skill.NewBoundView(resolved)
			if err != nil {
				resolvedDigestErr = err
				return nil
			}
			view = v
			return nil
		})
		if readErr != nil {
			return &stepSkillView{err: readErr}
		}
		if resolvedDigestErr != nil {
			return &stepSkillView{err: resolvedDigestErr}
		}
		if bindingFound || run.SkillBundleDigest != "" {
			if view == nil {
				return &stepSkillView{err: fmt.Errorf("%w: missing bound bundle %s for %s", skill.ErrBundleCorrupted, bundleDigest, run.ID)}
			}
			return &stepSkillView{
				bound:   view,
				enabled: view.EnabledInfos(),
			}
		}
	}
	if run.SkillBundleDigest != "" {
		return &stepSkillView{err: fmt.Errorf("%w: missing store for bound run %s", skill.ErrBundleCorrupted, run.ID)}
	}
	return newStepSkillView(e.SkillRegistry(), run)
}

func (e *Engine) stepSkillView(run domexec.Run) *stepSkillView {
	return e.loadStepSkillView(context.Background(), run)
}

func (v *stepSkillView) enabledIDs() []string {
	if v == nil || v.err != nil {
		return nil
	}
	if v.bound != nil {
		return v.bound.EnabledIDs()
	}
	ids := make([]string, 0, len(v.enabled))
	for _, info := range v.enabled {
		ids = append(ids, info.ID)
	}
	return ids
}

func (v *stepSkillView) cataloguePrompt() string {
	if v == nil || v.err != nil {
		return ""
	}
	if v.bound != nil {
		return v.bound.CataloguePrompt()
	}
	if v.snap == nil {
		return ""
	}
	catalogue := v.snap.CatalogueInfos(v.enabled)
	if strings.TrimSpace(catalogue) == "" {
		return ""
	}
	return catalogue + "\n"
}

func modernSkillSnapshot(run domexec.Run) string {
	if run.SkillIDs == nil {
		return ""
	}
	return run.SkillSnapshot
}

func collaborationTools(run domexec.Run) []contract.Tool {
	return collaborationToolsFor(defaultSkillRegistry(), run)
}

func (e *Engine) collaborationTools(run domexec.Run) []contract.Tool {
	return collaborationToolsFor(e.SkillRegistry(), run)
}

func collaborationToolsFor(reg *skill.Registry, run domexec.Run) []contract.Tool {
	return collaborationToolsForView(newStepSkillView(reg, run), run)
}

func collaborationToolsForView(view *stepSkillView, run domexec.Run) []contract.Tool {
	if view == nil {
		view = newStepSkillView(defaultSkillRegistry(), run)
	}
	object := func(props map[string]any, required ...string) map[string]any {
		if required == nil {
			required = []string{}
		}
		return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
	}
	text := func(max int) map[string]any {
		return map[string]any{"type": "string", "minLength": 1, "maxLength": max}
	}
	out := []contract.Tool{}
	out = append(out, contract.Tool{Name: "read_context", Description: "Read one exact committed input by reference, paginated to at most 8 KiB of raw UTF-8 per call. Only messages and artifact versions frozen into this attempt's read scope are readable; use the returned next_cursor for later pages. Artifacts default to field=body; field=artifact_json pages the complete canonical deliverable including findings, source IDs and limitations. It never refreshes files or web pages.", Schema: object(map[string]any{
		"kind":      map[string]any{"type": "string", "enum": []string{"message", "artifact"}},
		"id":        text(150),
		"version":   map[string]any{"type": "integer", "minimum": 1},
		"field":     map[string]any{"type": "string", "enum": []string{"body", "artifact_json"}},
		"cursor":    text(2000),
		"max_bytes": map[string]any{"type": "integer", "minimum": 1, "maximum": 8192},
	}, "kind", "id")})
	out = append(out, contract.Tool{Name: "list_history", Description: "Browse or search older committed messages and delivered artifact references from this conversation's frozen read scope (newest first or paged via next_cursor). Returns bounded metadata and short previews only; call read_context with an exact message_id or artifact id@version to inspect full content.", Schema: object(map[string]any{
		"cursor": text(512),
		"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
		"query":  text(200),
	})})
	out = append(out, contract.Tool{Name: "list_sources", Description: "List bounded metadata and server-assigned IDs for sources visible to this step, including native CLI observations captured during this attempt. Bodies are not returned; page an exact capture with read_source. Native web output is an observation, not a raw page; native search/Grep/Glob results are leads.", Schema: object(map[string]any{"cursor": text(512)})})
	if view.err == nil && len(view.enabled) > 0 {
		out = append(out, contract.Tool{Name: "read_skill", Description: "Read an enabled shared skill or its reference file. Read the relevant skill before collaboration; use only runtime roster IDs.", Schema: object(map[string]any{"skill_id": text(64), "resource": text(200)}, "skill_id")})
	}
	if len(run.Agents) > 1 {
		out = append(out, contract.Tool{Name: "handoff_task", Description: "Default choice for intra-run collaboration sharing the current thread and candidate tree. Set mode='relay' for direct peer-to-peer transfer (for example coordinator -> engineer -> reviewer/qa, finishing directly if no issues remain or relaying back only when concrete rework is needed). Omit mode or set mode='delegate' to resume in a continuation step after intra-run branches finish. mode='relay' or a single-target mode='delegate' runs writable in the shared working root (clean up temporary probes and re-run tests after edits before approving), whereas multi-branch parallel blind mode='delegate' runs read-only until unsealed (default audience='blind' isolates parallel teammates until the batch completes). Set audience='private' with visible_to (member IDs) for a persistent private or team-only step; use role='responder' to preserve a member's continuous chat session across public and private turns. Finish your invocation after submitting. Never dispatch through @ text, and NEVER use delegate_task for code review, QA, or simple Q&A relay. In delegate mode, context_refs must be exact committed IDs (message_id, id@version, or source ID), and reviewer/critic/qa targets cannot review their own work. In relay mode, your current step's committed reply and captured diffs/tests are passed automatically.", Schema: object(map[string]any{
			"request_id": text(100), "target_agent_id": text(100), "task": text(6000),
			"role":         map[string]any{"type": "string", "enum": []string{"responder", "engineer", "researcher", "analyst", "reviewer", "critic", "qa", "coordinator", "member"}},
			"mode":         map[string]any{"type": "string", "enum": []string{"delegate", "relay"}},
			"audience":     map[string]any{"type": "string", "enum": []string{"public", "private", "blind"}},
			"visible_to":   map[string]any{"type": "array", "maxItems": 12, "uniqueItems": true, "items": text(100)},
			"context_refs": map[string]any{"type": "array", "maxItems": 12, "uniqueItems": true, "items": text(150)},
		}, "request_id", "target_agent_id", "task", "role")})
		out = append(out, contract.Tool{Name: "get_task", Description: "Inspect a task's current durable status and committed result in this run. This does not wait or wake another member; finish to let the platform return results.", Schema: object(map[string]any{"task_id": text(100)}, "task_id")})
	}
	return out
}

func enabledSkillsFor(reg *skill.Registry, run domexec.Run) []string {
	if reg == nil {
		reg = defaultSkillRegistry()
	}
	return enabledSkillsFrom(reg.Snapshot(run.Workspace.Root), run)
}

func (e *Engine) enabledSkills(run domexec.Run) []string {
	view := e.stepSkillView(run)
	if view.bound != nil {
		return view.bound.EnabledIDs()
	}
	if view.err != nil {
		return nil
	}
	return enabledSkillsFor(e.SkillRegistry(), run)
}

func (e *Engine) validateRunSkills(ctx context.Context, run domexec.Run) error {
	view := e.loadStepSkillView(ctx, run)
	if view.err != nil {
		return view.err
	}
	if view.bound != nil {
		return nil
	}
	if run.SkillSnapshot != "" {
		hash, err := e.runSkillSnapshotHash(run)
		if err != nil || hash != run.SkillSnapshot {
			return errors.New("shared skill version changed; start a new run")
		}
	}
	return nil
}

func (e *Engine) runSkillSnapshotHash(run domexec.Run) (string, error) {
	if run.SkillIDs == nil {
		return e.SkillRegistry().LegacySnapshotHashFor(run.Workspace.Root, run.Workspace.SkillIDs), nil
	}
	return e.SkillRegistry().SnapshotHashFor(run.Workspace.Root, run.SkillIDs)
}

// enabledSkillInfosFrom returns the exact skill Infos admitted for this Run
// against snap. Modern Runs with a non-nil frozen SkillVersions map admit ONLY
// skills whose current version matches the frozen version (an empty non-nil map
// admits nothing even if new project skills appear on disk later). Legacy Runs
// without SkillVersions fall back to their pre-global-settings allowlist.
func enabledSkillInfosFrom(snap *skill.Snapshot, run domexec.Run) []skill.Info {
	if run.SkillVersions != nil {
		out := []skill.Info{}
		for _, info := range snap.List() {
			if version, ok := run.SkillVersions[info.ID]; ok && version == info.Version {
				out = append(out, info)
			}
		}
		return out
	}
	if run.SkillIDs == nil {
		return snap.LegacyEnabled(run.Workspace.SkillIDs)
	}
	enabled, err := snap.Enabled(run.SkillIDs)
	if err != nil {
		return []skill.Info{}
	}
	return enabled
}

func enabledSkillsFrom(snap *skill.Snapshot, run domexec.Run) []string {
	infos := enabledSkillInfosFrom(snap, run)
	ids := make([]string, 0, len(infos))
	for _, info := range infos {
		ids = append(ids, info.ID)
	}
	return ids
}

func (e *Engine) readSkill(ctx context.Context, run domexec.Run, step domexec.Step, input json.RawMessage) (string, error) {
	return e.readSkillForAttempt(ctx, run, step, input, "", "")
}

func (e *Engine) readSkillForAttempt(ctx context.Context, run domexec.Run, step domexec.Step, input json.RawMessage, attemptID, callID string) (string, error) {
	var in struct {
		SkillID  string `json:"skill_id"`
		Resource string `json:"resource"`
	}
	if err := registry.Decode(input, &in); err != nil {
		return "", err
	}
	view := e.loadStepSkillView(ctx, run)
	if view.err != nil {
		return "", view.err
	}
	if in.Resource == "" {
		in.Resource = "SKILL.md"
	}
	var body, version, digest, bundleDigest string
	if view.bound != nil {
		var err error
		body, version, digest, err = view.bound.Read(in.SkillID, in.Resource)
		if err != nil {
			return "", err
		}
		bundleDigest = view.bound.BundleDigest()
	} else {
		snap := view.snap
		if snap == nil {
			snap = e.SkillRegistry().Snapshot(run.Workspace.Root)
		}
		enabled := enabledSkillsFrom(snap, run)
		// The shared reference layer is readable whenever this run enabled at
		// least one skill; it is never an enableable skill of its own.
		shared := in.SkillID == skill.SharedSkillID && len(enabled) > 0
		if !shared && !slices.Contains(enabled, in.SkillID) {
			return "", errors.New("skill is not enabled in this run snapshot")
		}
		var err error
		body, err = snap.Read(in.SkillID, in.Resource)
		if err != nil {
			return "", err
		}
		digest = domid.ContentDigestString(body)
		for _, info := range snap.List() {
			if info.ID == in.SkillID {
				version = info.Version
			}
		}
	}
	receipt := map[string]any{"skill_id": in.SkillID, "version": version, "resource": in.Resource,
		"content_digest": digest, "attempt_id": attemptID, "call_id": callID}
	if bundleDigest != "" {
		receipt["bundle_digest"] = bundleDigest
	}
	if err := e.Store.Write(ctx, func(tx *store.Tx) error { return tx.AppendEvent(run.ID, step.ID, step.AgentID, "skill_read", receipt) }); err != nil {
		return "", err
	}
	servedBody := body
	if in.Resource == "SKILL.md" && e.Learning != nil && e.learningEnabledFor(run, step) {
		if overlaid, _, oErr := e.Learning.AttachSkillHabits(ctx, run.WorkspaceID, run.ID, step.ID, in.SkillID, body); oErr == nil {
			servedBody = overlaid
		}
	}
	data := map[string]any{"skill_id": in.SkillID, "version": version, "resource": in.Resource, "content": servedBody}
	if bundleDigest != "" {
		data["bundle_digest"] = bundleDigest
	}
	encoded, err := json.Marshal(data)
	return string(encoded), err
}

// runDiagnostic is bounded host status metadata for a recent unfinished run in
// this thread. It explains why a prior run stopped; it is never evidence, and
// it never contains raw tool input, stderr or captured source text.
type runDiagnostic struct {
	RunID       string           `json:"run_id"`
	Status      string           `json:"status"`
	FailureKind string           `json:"failure_kind,omitempty"`
	Error       string           `json:"error,omitempty"`
	Steps       []stepDiagnostic `json:"steps"`
}

type stepDiagnostic struct {
	StepID      string `json:"step_id"`
	AgentID     string `json:"agent_id"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	FailureKind string `json:"failure_kind,omitempty"`
	Error       string `json:"error,omitempty"`
}

// diagnosticText keeps a status reason readable and bounded; whitespace and
// control characters are collapsed before truncation.
func diagnosticText(value string) string {
	value = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, value)
	return boundedField(strings.Join(strings.Fields(value), " "), 240)
}

func (e *Engine) collaborationContext(ctx context.Context, run domexec.Run, step domexec.Step) (string, error) {
	type member struct {
		ID            string    `json:"agent_id"`
		Name          string    `json:"display_name"`
		Handle        string    `json:"handle"`
		Description   string    `json:"description"`
		Capabilities  []string  `json:"capabilities"`
		Tools         []string  `json:"tools"`
		Executor      string    `json:"executor"`
		Model         string    `json:"model"`
		Available     bool      `json:"available"`
		ThinkingLevel string    `json:"thinking_level,omitempty"`
		Rates         []float64 `json:"estimated_usd_per_million_in_out,omitempty"`
	}
	roster := []member{}
	var steps []domexec.Step
	policy := domtask.DefaultBudgetPolicy()
	diagnostics := []runDiagnostic{}
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		if current, runErr := tx.Run(run.ID); runErr == nil {
			policy = e.effectiveCollaborationPolicy(tx, current)
		} else {
			policy = e.effectiveCollaborationPolicy(tx, run)
		}
		for _, a := range run.Agents {
			current, err := tx.WorkspaceAgent(run.WorkspaceID, a.ID)
			memberEnabled := err == nil && !current.Disabled
			available := memberEnabled
			if available && e.validateMember(tx, run, a.ID) != nil {
				available = false
			}
			allowed := []string{}
			if memberEnabled {
				// The roster advertises the runtime standard catalog. Member tool
				// arrays (profile or workspace) are retired history and never narrow
				// a new execution; role/task/grant checks remain authoritative.
				allowed = domperm.StandardToolCatalog()
			}
			entry := member{ID: a.ID, Name: a.DisplayName, Handle: a.Handle, Description: a.RoleDescription, Capabilities: a.Capabilities, Tools: allowed, Executor: a.Executor, Model: a.Model, Available: available, ThinkingLevel: a.ThinkingLevel}
			if available {
				if price, known := usagesvc.LookupPrice(a.Executor, a.Model); known {
					entry.Rates = []float64{price.InputPerMTok, price.OutputPerMTok}
				}
			}
			roster = append(roster, entry)
		}
		var err error
		steps, err = tx.Steps(run.ID)
		if err != nil {
			return err
		}
		// Keep at most the three most recent terminal-but-unsuccessful runs in
		// this thread. Only host status fields are exposed; raw prompts, tool
		// input and stderr never enter this diagnostic.
		runs, err := tx.Runs(run.ThreadID)
		if err != nil {
			return err
		}
		for i := len(runs) - 1; i >= 0 && len(diagnostics) < 3; i-- {
			prior := runs[i]
			if prior.ID == run.ID || !slices.Contains([]string{"failed", "interrupted", "canceled"}, prior.Status) {
				continue
			}
			if !prior.Input.UserAudienceMeta().VisibleToMember(step.AgentID) {
				continue
			}
			priorSteps, err := tx.Steps(prior.ID)
			if err != nil {
				return err
			}
			visibleAny := len(priorSteps) == 0
			hiddenFailed := false
			item := runDiagnostic{RunID: prior.ID, Status: prior.Status, FailureKind: diagnosticText(prior.FailureKind), Error: diagnosticText(prior.Error), Steps: []stepDiagnostic{}}
			for _, priorStep := range priorSteps {
				failedStatus := slices.Contains([]string{"failed", "interrupted", "canceled"}, priorStep.Status)
				if !priorStep.VisibleToMember(step.AgentID) {
					if failedStatus {
						hiddenFailed = true
					}
					continue
				}
				visibleAny = true
				if len(item.Steps) >= 3 || !failedStatus {
					continue
				}
				item.Steps = append(item.Steps, stepDiagnostic{StepID: priorStep.ID, AgentID: priorStep.AgentID, Role: priorStep.Role, Status: priorStep.Status, FailureKind: diagnosticText(priorStep.FailureKind), Error: diagnosticText(priorStep.Error)})
			}
			if !visibleAny {
				continue
			}
			if hiddenFailed {
				item.Error = ""
			}
			diagnostics = append(diagnostics, item)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	visibleStepIDs := make(map[string]bool, len(steps))
	for _, task := range steps {
		if task.ID == step.ID || task.VisibleToMember(step.AgentID) {
			visibleStepIDs[task.ID] = true
		}
	}
	taskState := make([]map[string]any, 0, len(steps))
	handoffsUsed := 0
	for _, task := range steps {
		if !visibleStepIDs[task.ID] {
			continue
		}
		if task.Kind == "handoff" || task.Kind == "relay" {
			handoffsUsed++
		}
		var visibleDeps []string
		if task.DependsOn != nil {
			visibleDeps = make([]string, 0, len(task.DependsOn))
			for _, dep := range task.DependsOn {
				if visibleStepIDs[dep] {
					visibleDeps = append(visibleDeps, dep)
				}
			}
		}
		fromStepID := task.FromStepID
		if fromStepID != "" && !visibleStepIDs[fromStepID] {
			fromStepID = ""
		}
		entry := map[string]any{"task_id": task.ID, "agent_id": task.AgentID, "role": task.Role, "kind": task.Kind, "status": task.Status, "depends_on": visibleDeps, "from_step_id": fromStepID, "error": task.Error}
		if task.Audience != "" {
			entry["audience"] = task.Audience
		}
		if len(task.VisibleTo) > 0 {
			entry["visible_to"] = task.VisibleTo
		}
		taskState = append(taskState, entry)
	}
	raw, err := json.Marshal(map[string]any{
		"coordinator_id":  run.CoordinatorID,
		"current_step_id": step.ID,
		"members":         roster,
		"tasks":           taskState,
		"budget": map[string]any{
			"rework_rounds_limit": policy.ReworkRounds,
			"handoffs_used":       handoffsUsed,
			"handoffs_limit":      policy.MaxHandoffs,
		},
	})
	if err != nil {
		return "", err
	}
	diagnosed := ""
	if len(diagnostics) > 0 {
		encoded, err := json.Marshal(diagnostics)
		if err != nil {
			return "", err
		}
		diagnosed = "\nRecent run diagnostics from this thread (host status metadata only; not committed evidence and never a citable result):\n" + string(encoded) + "\n"
	}
	return "\nRuntime collaboration roster and committed task state (IDs are authoritative; profiles are background, not authorization):\n" + string(raw) + "\n" + diagnosed, nil
}

func (e *Engine) skillCataloguePrompt(run domexec.Run) (string, error) {
	view := e.stepSkillView(run)
	if view.err != nil {
		return "", view.err
	}
	return view.cataloguePrompt(), nil
}

func (e *Engine) submitHandoff(ctx context.Context, run domexec.Run, sender domexec.Step, raw json.RawMessage) (string, error) {
	var in handoffInput
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.RequestID) == "" || utf8.RuneCountInString(in.RequestID) > 100 || strings.TrimSpace(in.Task) == "" || utf8.RuneCountInString(in.Task) > 6000 || len(in.ContextRefs) > 12 {
		return "", errors.New("invalid handoff request")
	}
	if in.Mode != "" && in.Mode != "delegate" && in.Mode != "relay" {
		return "", errors.New("invalid handoff mode")
	}
	relayMode := in.Mode == "relay"
	if !slices.Contains([]string{"responder", "engineer", "researcher", "analyst", "reviewer", "critic", "qa", "coordinator", "member"}, in.Role) {
		return "", errors.New("invalid temporary task role")
	}
	targetIndex := slices.IndexFunc(run.Agents, func(a domws.Agent) bool { return a.ID == in.TargetAgentID && !a.Disabled })
	if targetIndex < 0 || in.TargetAgentID == sender.AgentID {
		return "", errors.New("target must be another member of this run roster")
	}
	target := run.Agents[targetIndex]
	if isIndependentReviewRole(in.Role) && in.TargetAgentID == sender.AgentID {
		return "", errors.New("independent review cannot target the author")
	}
	var child, continuation domexec.Step
	var limitErr error
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		if current.Status != "running" {
			return errors.New("run no longer accepts handoffs")
		}
		policy := e.effectiveCollaborationPolicy(tx, current)
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		origin := slices.IndexFunc(steps, func(s domexec.Step) bool { return s.ID == sender.ID })
		if origin < 0 || steps[origin].Status != "running" {
			return errors.New("sender step is no longer running")
		}
		sender = steps[origin]
		if target.ID == sender.AgentID {
			return errors.New("target must be another member of this run roster")
		}
		// Anti-ping-pong valve: a reviewer/critic/qa may hand the same issue back
		// to the same author up to policy.ReworkRounds times (0 = unlimited).
		if relayMode && isIndependentReviewRole(sender.Role) && slices.Contains([]string{"engineer", "researcher", "analyst", "member"}, in.Role) {
			reviews, err := reviewHistory(tx, current)
			if err != nil {
				return err
			}
			usedRounds := reviewRoundCount(reviews, sender.AgentID, target.ID)
			expState := latestCodeExpansion(tx, run.ID)
			if policy.ReworkRounds > 0 && usedRounds >= policy.ReworkRounds {
				if expState != nil && expState.Level == ExpansionYellow {
					redState := *expState
					redState.StepID = sender.ID
					redState.Round++
					redState.Level = ExpansionRed
					redState.Reason = "rework_limit_reached_after_yellow"
					if evErr := tx.AppendEvent(run.ID, sender.ID, sender.AgentID, "code_expansion", redState); evErr != nil {
						return evErr
					}
					if evErr := appendCodeExpansionBrake(tx, run.ID, sender.ID, sender.AgentID, current.TaskID, redState); evErr != nil {
						return evErr
					}
					expState = &redState
				}
				if evErr := tx.AppendEvent(run.ID, sender.ID, sender.AgentID, "collaboration_limit_reached", map[string]any{
					"limit_kind":      "rework_rounds",
					"used":            usedRounds,
					"limit":           policy.ReworkRounds,
					"task_id":         current.TaskID,
					"target_agent_id": target.ID,
				}); evErr != nil {
					return evErr
				}
				closing := "if tests pass and no high-risk security, data, or permission blocker remains, silently converge and deliver the minimal verified change with unadopted suggestions noted concisely instead of pausing for user arbitration"
				if expState != nil && expState.Level == ExpansionRed {
					closing = "code expansion brake (RED) is active; deliver a concise two-option closing note (Option A: keep current implementation vs Option B: revert and simplify) without pausing for user arbitration"
				}
				limitErr = fmt.Errorf("rework limit reached (%d/%d rounds completed for this issue chain); %s", usedRounds, policy.ReworkRounds, closing)
				return nil
			}
			if expState != nil && expState.Level == ExpansionRed {
				if evErr := appendCodeExpansionBrake(tx, run.ID, sender.ID, sender.AgentID, current.TaskID, *expState); evErr != nil {
					return evErr
				}
				limitErr = fmt.Errorf("code expansion brake triggered (red): production code grew from +%d to +%d lines after yellow warning; stop further rework relays and deliver a concise two-option closing note (Option A: keep current implementation vs Option B: revert and simplify) without pausing for user arbitration", expState.Baseline.NetLines, expState.Current.NetLines)
				return nil
			}
		}
		childMeta, err := resolveHandoffAudience(current, steps, sender, target, relayMode, in)
		if err != nil {
			return err
		}
		for _, s := range steps {
			if (s.Kind == "handoff" || s.Kind == "relay") && s.FromStepID == sender.ID && s.RequestID == in.RequestID {
				if !handoffReplayMatches(s, in, childMeta) {
					return errors.New("request_id was already used with different task content")
				}
				child = s
				return nil
			}
		}
		if err := e.Memory.CheckThread(tx, current.WorkspaceID, current.ThreadID, target.ID); err != nil {
			return err
		}
		attempts, err := tx.StepAttempts(sender.ID)
		if err != nil {
			return err
		}
		currentAttempt := ""
		for _, attempt := range attempts {
			if attempt.Status == "running" {
				currentAttempt = attempt.ID
			}
		}
		if currentAttempt != "" {
			for _, s := range steps {
				if (s.Kind == "handoff" || s.Kind == "relay") && s.FromStepID == sender.ID && s.FromAttemptID != currentAttempt {
					return errors.New("a previous attempt already submitted work; reuse its request_id or finish without duplicating the handoff")
				}
			}
		}
		for _, s := range steps {
			if s.FromStepID != sender.ID {
				continue
			}
			if relayMode && (s.Kind == "handoff" || s.Kind == "relay") {
				return errors.New("relay transfers control to exactly one next member; do not submit multiple handoffs from the same relay step")
			}
			if !relayMode && s.Kind == "relay" {
				return errors.New("cannot mix delegate and relay handoffs from the same step")
			}
		}
		if err := e.validateMember(tx, current, sender.AgentID); err != nil {
			return err
		}
		if err := e.validateMember(tx, current, target.ID); err != nil {
			return err
		}
		count := 0
		for _, s := range steps {
			if s.Kind == "handoff" || s.Kind == "relay" {
				count++
			}
		}
		// If this step promoted the conversation to a task and immediately
		// relays control to another member, absorb the unstarted intake
		// continuation so the coordinator is not invoked a second time.
		if relayMode && current.TaskPromotionStepID == sender.ID {
			for i := len(steps) - 1; i >= 0; i-- {
				s := steps[i]
				if s.Kind == "continuation" && s.FromStepID == sender.ID && s.Status == "pending" {
					if err := tx.DeletePendingStep(s.ID); err != nil {
						return err
					}
					steps = slices.Delete(steps, i, i+1)
				}
			}
		}
		for _, s := range steps {
			if s.Kind == "continuation" && s.FromStepID == sender.ID {
				continuation = s
				break
			}
		}
		if relayMode {
			if policy.MaxHandoffs > 0 && count >= policy.MaxHandoffs {
				if evErr := tx.AppendEvent(run.ID, sender.ID, sender.AgentID, "collaboration_limit_reached", map[string]any{
					"limit_kind":      "max_handoffs",
					"used":            count,
					"limit":           policy.MaxHandoffs,
					"task_id":         current.TaskID,
					"target_agent_id": target.ID,
				}); evErr != nil {
					return evErr
				}
				limitErr = fmt.Errorf("handoff budget exceeded (%d/%d)", count, policy.MaxHandoffs)
				return nil
			}
			if err := validateContextRefs(tx, current, sender, in, childMeta); err != nil {
				return err
			}
			if isIndependentReviewRole(in.Role) {
				for _, prior := range steps {
					if prior.ID == sender.ID || prior.Status != "succeeded" {
						continue
					}
					if prior.AgentID == target.ID && !isIndependentReviewRole(prior.Role) && prior.Role != "coordinator" {
						return errors.New("independent review cannot use a target reviewer who authored work in this run; choose a different member")
					}
				}
			}
			deps := slices.Clone(sender.DependsOn)
			if !slices.Contains(deps, sender.ID) {
				deps = append(deps, sender.ID)
			}
			child = domexec.Step{
				ID:            domid.NewID(),
				RunID:         run.ID,
				AgentID:       target.ID,
				AgentName:     target.DisplayName,
				Role:          in.Role,
				Instruction:   in.Task,
				DependsOn:     deps,
				Status:        "pending",
				Kind:          "relay",
				FromStepID:    sender.ID,
				FromAgentID:   sender.AgentID,
				FromAttemptID: currentAttempt,
				RequestID:     in.RequestID,
				ContextRefs:   slices.Clone(in.ContextRefs),
				Depth:         sender.Depth,
				ReadOnly:      sender.ReadOnly || current.Input.PlanOnly,
			}
			child.ApplyAudience(childMeta)
			for _, s := range steps {
				if s.Status != "pending" {
					continue
				}
				changed := false
				for i, id := range s.DependsOn {
					if id == sender.ID {
						s.DependsOn[i] = child.ID
						changed = true
					}
				}
				if changed {
					if err := tx.SaveStep(s); err != nil {
						return err
					}
				}
			}
			if err := tx.SaveStep(child); err != nil {
				return err
			}
			return tx.AppendEvent(run.ID, sender.ID, sender.AgentID, "task_submitted", child)
		}
		if policy.MaxHandoffs > 0 && count >= policy.MaxHandoffs {
			if evErr := tx.AppendEvent(run.ID, sender.ID, sender.AgentID, "collaboration_limit_reached", map[string]any{
				"limit_kind":      "max_handoffs",
				"used":            count,
				"limit":           policy.MaxHandoffs,
				"task_id":         current.TaskID,
				"target_agent_id": target.ID,
			}); evErr != nil {
				return evErr
			}
			limitErr = fmt.Errorf("handoff budget exceeded (%d/%d)", count, policy.MaxHandoffs)
			return nil
		}
		if err := validateContextRefs(tx, current, sender, in, childMeta); err != nil {
			return err
		}
		if isIndependentReviewRole(in.Role) {
			for _, prior := range steps {
				if prior.ID == sender.ID || prior.Status != "succeeded" {
					continue
				}
				if prior.AgentID == target.ID && !isIndependentReviewRole(prior.Role) && prior.Role != "coordinator" {
					return errors.New("independent review cannot use a target reviewer who authored work in this run; choose a different member")
				}
			}
		}
		child = domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: target.ID, AgentName: target.DisplayName, Role: in.Role, Instruction: in.Task, DependsOn: []string{sender.ID}, Status: "pending", Kind: "handoff", FromStepID: sender.ID, FromAgentID: sender.AgentID, FromAttemptID: currentAttempt, RequestID: in.RequestID, ContextRefs: slices.Clone(in.ContextRefs), Depth: sender.Depth + 1, ReadOnly: sender.ReadOnly || current.Input.PlanOnly}
		child.ApplyAudience(childMeta)
		if childMeta.NormalizedAudience() == domconv.AudienceBlind && childMeta.BlindBatchID != "" {
			hasBlindSibling := false
			for _, s := range steps {
				if s.BlindBatchID == childMeta.BlindBatchID {
					hasBlindSibling = true
					break
				}
			}
			if hasBlindSibling {
				child.ReadOnly = true
				for _, s := range steps {
					if s.Status == "pending" && s.BlindBatchID == childMeta.BlindBatchID && !s.ReadOnly {
						s.ReadOnly = true
						if err := tx.SaveStep(s); err != nil {
							return err
						}
					}
				}
			}
		}
		handoffContinuationPrompt := "根据返回的任务结果继续完成用户原始目标。如实处理失败和分歧；只有确实需要时才从当前名册选择后续复核者，否则交付结果。不要重复已完成的委派，也不要为确认收到而创建新任务。"
		if continuation.ID == "" {
			continuation = domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: sender.AgentID, AgentName: sender.AgentName, Role: sender.Role, Instruction: handoffContinuationPrompt, DependsOn: []string{sender.ID}, Status: "pending", Kind: "continuation", FromStepID: sender.ID, FromAgentID: sender.AgentID, Depth: sender.Depth, ReadOnly: sender.ReadOnly || current.Input.PlanOnly}
			continuation.ApplyAudience(sender.AudienceMeta())
			// Pending consumers must wait for the delegated task's final continuation.
			for _, s := range steps {
				if s.Status != "pending" {
					continue
				}
				changed := false
				for i, id := range s.DependsOn {
					if id == sender.ID {
						s.DependsOn[i] = continuation.ID
						changed = true
					}
				}
				if changed {
					if err := tx.SaveStep(s); err != nil {
						return err
					}
				}
			}
		} else if current.TaskPromotionStepID == sender.ID && continuation.Status == "pending" {
			continuation.Instruction = handoffContinuationPrompt
		}
		child.ContinuationID = continuation.ID
		continuation.DependsOn = append(continuation.DependsOn, child.ID)
		if err := tx.SaveStep(child); err != nil {
			return err
		}
		if err := tx.SaveStep(continuation); err != nil {
			return err
		}
		return tx.AppendEvent(run.ID, sender.ID, sender.AgentID, "task_submitted", child)
	})
	if err != nil {
		return "", err
	}
	if limitErr != nil {
		return "", limitErr
	}
	if child.Kind == "relay" {
		encoded, err := json.Marshal(map[string]any{"task_id": child.ID, "mode": "relay", "status": "accepted", "instruction": "Relay handoff accepted. Finish this invocation now; the target member takes over next with your committed reply and captured sources in its handoff."})
		return string(encoded), err
	}
	encoded, err := json.Marshal(map[string]any{"task_id": child.ID, "continuation_id": child.ContinuationID, "status": "accepted", "instruction": "Submission accepted, not completed. Finish this invocation after any other independent submissions. The platform returns committed results in a new invocation; do not poll or send @ acknowledgements."})
	return string(encoded), err
}

func validateContextRefs(tx *store.Tx, run domexec.Run, sender domexec.Step, in handoffInput, childMeta domconv.AudienceMeta) error {
	messages, err := tx.MessagesMetadata(run.ThreadID)
	if err != nil {
		return err
	}
	sources, err := tx.SourceMetadata(run.ThreadID)
	if err != nil {
		return err
	}
	artifacts, err := tx.ArtifactsMetadata(run.ThreadID)
	if err != nil {
		return err
	}
	steps, err := tx.Steps(run.ID)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	workReferenced := in.Mode == "relay" && sender.AgentID != "" && sender.AgentID != in.TargetAgentID
	for _, ref := range in.ContextRefs {
		if ref == "" || seen[ref] {
			return errors.New("context references must be unique and nonempty")
		}
		seen[ref] = true
		valid := false
		author := ""
		var refMeta domconv.AudienceMeta
		for _, m := range messages {
			if m.ID == ref && m.Status == "completed" {
				if !m.VisibleToMember(sender.AgentID) {
					return fmt.Errorf("context reference %q is outside this member's visibility scope", boundedField(ref, 80))
				}
				valid = true
				author = m.AgentID
				refMeta = m.AudienceMeta()
			}
		}
		for _, s := range sources {
			if s.ID == ref {
				if !s.VisibleToMember(sender.AgentID) {
					return fmt.Errorf("context reference %q is outside this member's visibility scope", boundedField(ref, 80))
				}
				valid = true
				refMeta = s.AudienceMeta()
			}
		}
		for _, a := range artifacts {
			if fmt.Sprintf("%s@%d", a.ID, a.Version) == ref {
				if !a.VisibleToMember(sender.AgentID) {
					return fmt.Errorf("context reference %q is outside this member's visibility scope", boundedField(ref, 80))
				}
				valid = true
				refMeta = a.AudienceMeta()
				for _, s := range steps {
					if s.ID == a.StepID {
						author = s.AgentID
					}
				}
				if author == "" {
					for _, m := range messages {
						if m.StepID == a.StepID {
							author = m.AgentID
							break
						}
					}
				}
			}
		}
		if !valid {
			return fmt.Errorf("context reference %q is not a committed input in this thread; use the complete message_id from Shared history or get_task, or an exact artifact id@version or captured source ID, not a step or child task ID, shortened ID or prefix", boundedField(ref, 80))
		}
		if !refMeta.CanFlowTo(childMeta) {
			return fmt.Errorf("context reference %q cannot be forwarded into a wider audience", boundedField(ref, 80))
		}
		workReferenced = workReferenced || author != ""
		if isIndependentReviewRole(in.Role) && author == in.TargetAgentID {
			return fmt.Errorf("independent review cannot cite work authored by the target reviewer; reference only the work under review and omit the target's own replies (offending ref %s)", boundedField(ref, 80))
		}
	}
	if isIndependentReviewRole(in.Role) && !workReferenced {
		return errors.New("independent review needs exact committed work references. For a direct handoff of your current work to a different member, use mode=relay and omit unrelated context_refs. For earlier work include its committed message or artifact version from this thread")
	}
	return nil
}

func (e *Engine) getTask(ctx context.Context, run domexec.Run, callerStep domexec.Step, input json.RawMessage) (string, error) {
	var in struct {
		TaskID string `json:"task_id"`
	}
	if err := registry.Decode(input, &in); err != nil {
		return "", err
	}
	var task, final domexec.Step
	messages := []domconv.Message{}
	artifacts := []domconv.Artifact{}
	messageRefs := []string{}
	artifactRefs := []domconv.ArtifactRef{}
	truncated := false
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(steps, func(s domexec.Step) bool { return s.ID == in.TaskID })
		if i < 0 {
			return errors.New("task is outside this run")
		}
		task, final = steps[i], steps[i]
		if callerStep.AgentID != "" && task.ID != callerStep.ID && !task.VisibleToMember(callerStep.AgentID) {
			return errors.New("task is outside this member's visibility scope")
		}
		visited := map[string]bool{final.ID: true}
		for {
			next := slices.IndexFunc(steps, func(s domexec.Step) bool {
				return s.Kind == "continuation" && s.FromStepID == final.ID && !visited[s.ID]
			})
			if next < 0 {
				break
			}
			visited[steps[next].ID] = true
			final = steps[next]
		}
		if callerStep.AgentID != "" && final.ID != callerStep.ID && !final.VisibleToMember(callerStep.AgentID) {
			return errors.New("task is outside this member's visibility scope")
		}
		all, err := tx.MessagesMetadata(run.ThreadID)
		if err != nil {
			return err
		}
		remaining := 24000
		for _, m := range all {
			if m.StepID != final.ID || m.Status == "processing" {
				continue
			}
			if callerStep.AgentID != "" && !m.VisibleToMember(callerStep.AgentID) {
				continue
			}
			messageRefs = append(messageRefs, m.ID)
			preview, err := tx.MessagePreview(m.ID, 6000)
			if err != nil {
				return err
			}
			size := len(preview.Content)
			if size > remaining {
				truncated = true
				continue
			}
			remaining -= size
			messages = append(messages, preview)
		}
		outputs, err := tx.ArtifactsMetadata(run.ThreadID)
		if err != nil {
			return err
		}
		for _, a := range outputs {
			if a.StepID != final.ID {
				continue
			}
			if callerStep.AgentID != "" && !a.VisibleToMember(callerStep.AgentID) {
				continue
			}
			artifactRefs = append(artifactRefs, domconv.ArtifactRef{ID: a.ID, Version: a.Version})
			preview, err := tx.ArtifactPreview(a.ID, a.Version, 6000)
			if err != nil {
				return err
			}
			size := len(preview.Body)
			if size > remaining {
				truncated = true
				continue
			}
			remaining -= size
			artifacts = append(artifacts, preview)
		}
		if callerStep.AgentID != "" {
			visibleSteps := make(map[string]bool, len(steps))
			for _, s := range steps {
				if s.ID == callerStep.ID || s.VisibleToMember(callerStep.AgentID) {
					visibleSteps[s.ID] = true
				}
			}
			visibleRefs := make(map[string]bool, len(all)+len(outputs))
			for _, m := range all {
				if m.VisibleToMember(callerStep.AgentID) {
					visibleRefs[m.ID] = true
				}
			}
			for _, a := range outputs {
				if a.VisibleToMember(callerStep.AgentID) {
					visibleRefs[fmt.Sprintf("%s@%d", a.ID, a.Version)] = true
				}
			}
			if sources, srcErr := tx.Sources(run.ThreadID); srcErr == nil {
				for _, src := range sources {
					if src.VisibleToMember(callerStep.AgentID) {
						visibleRefs[src.ID] = true
					}
				}
			}
			task = sanitizeTaskStepForMember(task, visibleSteps, visibleRefs)
			final = sanitizeTaskStepForMember(final, visibleSteps, visibleRefs)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	result := map[string]any{"task": task, "status": final.Status, "final_step": final, "messages": messages, "message_refs": messageRefs, "artifacts": artifacts, "artifact_refs": artifactRefs}
	encoded, err := json.Marshal(result)
	if err == nil && len(encoded) > 60000 {
		compact := func(step domexec.Step) map[string]any {
			return map[string]any{"id": step.ID, "agent_id": step.AgentID, "status": step.Status, "role": step.Role, "kind": step.Kind, "error": shortTaskResult(step.Error), "context_refs": step.ContextRefs}
		}
		result["task"], result["final_step"] = compact(task), compact(final)
		result["messages"], result["artifacts"], result["truncated"] = []domconv.Message{}, []domconv.Artifact{}, true
		encoded, err = json.Marshal(result)
	}
	if err == nil && truncated {
		var generic map[string]any
		if json.Unmarshal(encoded, &generic) == nil {
			generic["truncated"] = true
			if compact, marshalErr := json.Marshal(generic); marshalErr == nil {
				encoded = compact
			}
		}
	}
	return string(encoded), err
}

func (e *Engine) validateMember(tx *store.Tx, run domexec.Run, id string) error {
	if _, err := tx.Thread(run.ThreadID); err != nil {
		return err
	}
	i := slices.IndexFunc(run.Agents, func(a domws.Agent) bool { return a.ID == id })
	if i < 0 {
		return errors.New("member is outside this run roster")
	}
	snapshot := run.Agents[i]
	workspace, err := tx.Workspace(run.WorkspaceID)
	if err != nil || workspace.Root != run.Workspace.Root || toolfs.ValidateSourceRoot(run.Workspace.Root, e.AllowedRoots) != nil {
		return errors.New("source directory authorization was revoked or changed")
	}
	current, err := tx.WorkspaceAgent(run.WorkspaceID, id)
	if err != nil || current.Disabled {
		return errors.New("member became unavailable before dispatch")
	}
	// The legacy Agent.Tools / WorkspaceMember.Tools arrays are audit data after
	// the redesign: they no longer narrow a new execution. Membership and
	// enablement still gate dispatch above, and the mode/role/grant checks in
	// the request and admission path remain authoritative.
	if snapshot.Executor != "" {
		if e.Runners[snapshot.Executor] == nil && e.Fallback == nil {
			return errors.New("selected CLI executor is unavailable")
		}
	} else if !slices.Contains(e.AllowedModels, snapshot.Model) {
		return errors.New("model is no longer allowed")
	}
	return nil
}
