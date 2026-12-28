package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

const (
	expansionMinAbsoluteNetLines = 300
	expansionGrowthFactor        = 2
	expansionNewModuleThreshold  = 2
	expansionRedExtraNetLines    = 100
)

// ExpansionLevel classifies production code growth relative to the first review
// or delivery baseline.
type ExpansionLevel string

const (
	ExpansionNone   ExpansionLevel = "none"
	ExpansionYellow ExpansionLevel = "yellow"
	ExpansionRed    ExpansionLevel = "red"
)

// ProdDiffStats tracks net production line changes and touched modules with
// test files excluded.
type ProdDiffStats struct {
	NetLines     int      `json:"net_lines"`
	AddedLines   int      `json:"added_lines"`
	RemovedLines int      `json:"removed_lines"`
	Modules      []string `json:"modules,omitempty"`
}

// CodeExpansionState records the baseline, latest diff stats, and brake level
// stored in run events.
type CodeExpansionState struct {
	StepID          string         `json:"step_id,omitempty"`
	Round           int            `json:"round"`
	Baseline        ProdDiffStats  `json:"baseline"`
	Current         ProdDiffStats  `json:"current"`
	Level           ExpansionLevel `json:"level"`
	YellowAtLines   int            `json:"yellow_at_lines,omitempty"`
	YellowAtModules []string       `json:"yellow_at_modules,omitempty"`
	NewModules      []string       `json:"new_modules,omitempty"`
	Reason          string         `json:"reason,omitempty"`
}

var containerDirs = map[string]bool{
	"internal": true, "pkg": true, "src": true, "cmd": true, "lib": true,
	"app": true, "apps": true, "packages": true, "services": true,
	"web": true, "frontend": true, "backend": true, "features": true, "modules": true,
}

func isTestFilePath(relPath string) bool {
	p := strings.ToLower(filepath.ToSlash(strings.TrimSpace(relPath)))
	p = strings.TrimPrefix(p, "./")
	if p == "" {
		return false
	}
	for _, seg := range strings.Split(path.Dir(p), "/") {
		if seg == "__tests__" || seg == "testdata" || seg == "tests" || seg == "__mocks__" {
			return true
		}
	}
	base := path.Base(p)
	if strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, "_test.py") || strings.HasSuffix(base, ".snap") {
		return true
	}
	if strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py") {
		return true
	}
	for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"} {
		if strings.HasSuffix(base, ".test"+ext) || strings.HasSuffix(base, ".spec"+ext) {
			return true
		}
	}
	return false
}

func moduleKey(relPath string) string {
	p := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(relPath)), "./")
	dir := path.Dir(p)
	if dir == "." || dir == "/" || dir == "" {
		return "."
	}
	segs := strings.Split(dir, "/")
	idx := 0
	for idx < len(segs)-1 && containerDirs[strings.ToLower(segs[idx])] {
		idx++
	}
	return strings.Join(segs[:idx+1], "/")
}

// ParseProdDiffNumstat parses `git diff --numstat` output while excluding test
// files and grouping production paths by top-level module/package.
func ParseProdDiffNumstat(numstat string) ProdDiffStats {
	var stats ProdDiffStats
	seen := map[string]bool{}
	for _, line := range strings.Split(numstat, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		relPath := strings.TrimSpace(parts[2])
		if relPath == "" || isTestFilePath(relPath) {
			continue
		}
		mod := moduleKey(relPath)
		if !seen[mod] {
			seen[mod] = true
			stats.Modules = append(stats.Modules, mod)
		}
		if parts[0] == "-" || parts[1] == "-" {
			continue
		}
		added, errA := strconv.Atoi(parts[0])
		removed, errR := strconv.Atoi(parts[1])
		if errA != nil || errR != nil {
			continue
		}
		stats.AddedLines += added
		stats.RemovedLines += removed
	}
	slices.Sort(stats.Modules)
	stats.NetLines = stats.AddedLines - stats.RemovedLines
	return stats
}

func modulesAddedSince(current, base []string) []string {
	var added []string
	for _, m := range current {
		if !slices.Contains(base, m) {
			added = append(added, m)
		}
	}
	slices.Sort(added)
	return slices.Compact(added)
}

func expansionReason(baseNet, currNet int, lineBloat bool, newModules []string) string {
	var parts []string
	if lineBloat {
		parts = append(parts, fmt.Sprintf("prod net lines +%d -> +%d (>2x baseline and >=%d)", baseNet, currNet, expansionMinAbsoluteNetLines))
	}
	if len(newModules) >= expansionNewModuleThreshold {
		parts = append(parts, fmt.Sprintf("touched %d new modules: %s", len(newModules), strings.Join(newModules, ", ")))
	}
	return strings.Join(parts, "; ")
}

// EvaluateCodeExpansion advances the two-stage anti-bloat state machine from
// the previous snapshot and current production diff stats.
func EvaluateCodeExpansion(prev *CodeExpansionState, current ProdDiffStats, reworkLimitReached bool) CodeExpansionState {
	if prev == nil {
		return CodeExpansionState{
			Round:    1,
			Baseline: current,
			Current:  current,
			Level:    ExpansionNone,
		}
	}
	next := CodeExpansionState{
		Round:           prev.Round + 1,
		Baseline:        prev.Baseline,
		Current:         current,
		Level:           prev.Level,
		YellowAtLines:   prev.YellowAtLines,
		YellowAtModules: slices.Clone(prev.YellowAtModules),
		NewModules:      modulesAddedSince(current.Modules, prev.Baseline.Modules),
	}
	baseNet := max(0, prev.Baseline.NetLines)
	lineBloat := current.NetLines >= expansionMinAbsoluteNetLines && current.NetLines > expansionGrowthFactor*baseNet
	moduleSpread := len(next.NewModules) >= expansionNewModuleThreshold
	triggered := lineBloat || moduleSpread
	reason := expansionReason(baseNet, current.NetLines, lineBloat, next.NewModules)

	switch prev.Level {
	case ExpansionRed:
		next.Level = ExpansionRed
		next.Reason = prev.Reason
		if next.Reason == "" {
			next.Reason = reason
		}
	case ExpansionYellow:
		if !triggered && !reworkLimitReached {
			next.Level = ExpansionNone
			next.YellowAtLines = 0
			next.YellowAtModules = nil
			return next
		}
		continuedGrowth := current.NetLines >= prev.YellowAtLines+expansionRedExtraNetLines ||
			len(modulesAddedSince(current.Modules, prev.YellowAtModules)) >= 1
		if continuedGrowth || reworkLimitReached {
			next.Level = ExpansionRed
			if reworkLimitReached {
				next.Reason = "rework_limit_reached_after_yellow"
			} else if reason != "" {
				next.Reason = reason + "; continued growth after yellow warning"
			} else {
				next.Reason = fmt.Sprintf("continued growth after yellow warning (+%d -> +%d prod lines)", prev.YellowAtLines, current.NetLines)
			}
			return next
		}
		next.Level = ExpansionYellow
		next.Reason = reason
	default:
		if triggered {
			next.YellowAtLines = current.NetLines
			next.YellowAtModules = slices.Clone(current.Modules)
			next.Reason = reason
			if reworkLimitReached {
				next.Level = ExpansionRed
			} else {
				next.Level = ExpansionYellow
			}
		} else {
			next.Level = ExpansionNone
		}
	}
	return next
}

func latestCodeExpansion(tx *store.Tx, runID string) *CodeExpansionState {
	events, err := tx.EventsByType(runID, "code_expansion")
	if err != nil || len(events) == 0 {
		return nil
	}
	var state CodeExpansionState
	if err := json.Unmarshal(events[len(events)-1].Data, &state); err != nil {
		return nil
	}
	return &state
}

func appendCodeExpansionBrake(tx *store.Tx, runID, stepID, agentID, taskID string, state CodeExpansionState) error {
	return tx.AppendEvent(runID, stepID, agentID, "code_expansion_brake", map[string]any{
		"baseline_net_lines": state.Baseline.NetLines,
		"current_net_lines":  state.Current.NetLines,
		"new_modules":        state.NewModules,
		"reason":             state.Reason,
		"task_id":            taskID,
	})
}

func (e *Engine) ensureCodeExpansionBaseline(ctx context.Context, run domexec.Run, step domexec.Step) {
	if e.Executions == nil || run.ExecutionRef == "" {
		return
	}
	exists := false
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		exists = latestCodeExpansion(tx, run.ID) != nil
		return nil
	}); err != nil || exists {
		return
	}
	numstat, err := e.Executions.CandidateDiffNumstat(ctx, run.ExecutionRef)
	if err != nil {
		return
	}
	baseline := EvaluateCodeExpansion(nil, ParseProdDiffNumstat(numstat), false)
	baseline.StepID = step.ID
	_ = e.Store.Write(ctx, func(tx *store.Tx) error {
		if latestCodeExpansion(tx, run.ID) != nil {
			return nil
		}
		return tx.AppendEvent(run.ID, step.ID, step.AgentID, "code_expansion", baseline)
	})
}

func (e *Engine) observeCodeExpansion(ctx context.Context, run domexec.Run, step domexec.Step) {
	if e.Executions == nil || run.ExecutionRef == "" {
		return
	}
	numstat, err := e.Executions.CandidateDiffNumstat(ctx, run.ExecutionRef)
	if err != nil {
		return
	}
	current := ParseProdDiffNumstat(numstat)
	_ = e.Store.Write(ctx, func(tx *store.Tx) error {
		prev := latestCodeExpansion(tx, run.ID)
		if prev != nil && prev.StepID == step.ID {
			return nil
		}
		currentRun, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		steps, err := reviewHistory(tx, currentRun)
		if err != nil {
			return err
		}
		policy := e.effectiveCollaborationPolicy(tx, currentRun)
		roundsBefore := reviewRoundCount(steps, step.AgentID, step.FromAgentID)
		reworkLimitReached := policy.ReworkRounds > 0 && roundsBefore >= policy.ReworkRounds
		next := EvaluateCodeExpansion(prev, current, reworkLimitReached)
		next.StepID = step.ID
		if err := tx.AppendEvent(run.ID, step.ID, step.AgentID, "code_expansion", next); err != nil {
			return err
		}
		if next.Level == ExpansionRed && (prev == nil || prev.Level != ExpansionRed) {
			return appendCodeExpansionBrake(tx, run.ID, step.ID, step.AgentID, currentRun.TaskID, next)
		}
		return nil
	})
}

func formatExpansionStepTail(state CodeExpansionState, isReviewer bool) string {
	if state.Level != ExpansionYellow && state.Level != ExpansionRed {
		return ""
	}
	mods := ""
	if len(state.NewModules) > 0 {
		mods = fmt.Sprintf(", new modules: %s", strings.Join(state.NewModules, ", "))
	}
	facts := fmt.Sprintf("baseline +%d -> current +%d prod lines (tests excluded)%s", state.Baseline.NetLines, state.Current.NetLines, mods)
	if state.Level == ExpansionRed {
		return fmt.Sprintf("\nCode expansion brake (RED): %s. Stop further rework loops now. In your final delivery note, present a concise two-option recommendation (Option A: keep current implementation vs Option B: revert and simplify to minimal scope) without pausing to ask a blocking question.", facts)
	}
	if isReviewer {
		return fmt.Sprintf("\nCode expansion warning (YELLOW): %s. Avoid requesting speculative hardening or extra abstractions; prefer approving if no concrete blocker remains.", facts)
	}
	return fmt.Sprintf("\nCode expansion warning (YELLOW): %s. Evaluate whether over-defensive branches or redundant abstractions were added; prefer deleting or simplifying unnecessary code first, or briefly state why the additions are required.", facts)
}
