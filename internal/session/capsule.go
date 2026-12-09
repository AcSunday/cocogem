package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// ContinuityCapsule is the bounded (<= 4.5 KB / <= 1.5K tokens) snapshot
// injected whenever a member starts a fresh native session to continue prior
// work: RetryStep recovery, Stop-corrupted self-healing, context-overflow
// rollover, or promote_to_task WorkRoot transitions.
type ContinuityCapsule struct {
	Goal      string   `json:"goal,omitempty"`
	WorkRoot  string   `json:"work_root,omitempty"`
	Changed   []string `json:"changed_files,omitempty"`
	Stat      string   `json:"diff_stat,omitempty"`
	Tools     []string `json:"recent_tool_calls,omitempty"`
	DraftTail string   `json:"unfinished_draft_tail,omitempty"`
	Reason    string   `json:"interruption_reason,omitempty"`
	Hint      string   `json:"paging_hint,omitempty"`
}

const maxContinuityCapsuleBytes = 4500

// CapsuleOptions customizes ContinuityCapsule assembly.
type CapsuleOptions struct {
	Previous       *domexec.Attempt
	PreviousDraft  string
	SanitizeReason func(string) string
	ChangedFiles   func(ctx context.Context, root, baseRef string) ([]string, string, error)
}

// BuildContinuityCapsule builds the unified Continuity Capsule across code and
// non-code runs, supporting RetryStep, Resume, Stop self-healing, overflow
// rollover and promote_to_task work-root transitions.
func BuildContinuityCapsule(ctx context.Context, db *store.Store, run domexec.Run, step domexec.Step, opts CapsuleOptions) (string, error) {
	sanitize := opts.SanitizeReason
	if sanitize == nil {
		sanitize = func(s string) string { return s }
	}
	diffFn := opts.ChangedFiles
	if diffFn == nil {
		diffFn = changedFilesSince
	}
	workRoot := run.ProjectRoot()
	goalText := strings.TrimSpace(step.Instruction)
	if run.Input.UserAudienceMeta().VisibleToMember(step.AgentID) {
		if msg := strings.TrimSpace(run.Input.Message); msg != "" {
			goalText = msg
		}
	}
	capsule := ContinuityCapsule{
		Goal:     boundedRunes(goalText, 300),
		WorkRoot: workRoot,
		Hint:     "Use read_context, read_source, or read_file to inspect full history or files on demand.",
	}
	if opts.Previous != nil {
		capsule.Reason = boundedRunes(sanitize(strings.TrimSpace(opts.Previous.Error)), 300)
	}
	if tail := strings.TrimSpace(opts.PreviousDraft); tail != "" {
		runes := []rune(tail)
		if len(runes) > 400 {
			tail = "…" + string(runes[len(runes)-400:])
		}
		capsule.DraftTail = tail
	}
	baseRef := "HEAD"
	if run.ExecutionRef != "" {
		_ = db.Read(ctx, func(tx *store.Tx) error {
			if execRec, err := tx.Execution(run.ExecutionRef); err == nil {
				if execRec.BaseSnapshotOID != "" {
					baseRef = execRec.BaseSnapshotOID
				} else if execRec.BaseRevision != "" {
					baseRef = execRec.BaseRevision
				}
			}
			return nil
		})
	}
	if workRoot != "" {
		if changed, stat, err := diffFn(ctx, workRoot, baseRef); err == nil {
			if len(changed) > 30 {
				changed = changed[:30]
			}
			capsule.Changed = changed
			capsule.Stat = boundedRunes(strings.TrimSpace(stat), 800)
		}
	}
	sourceRunID := run.ID
	sourceStepID := step.ID
	if step.RetryOfStepID != "" && run.ContinuedFromRun != "" {
		sourceRunID = run.ContinuedFromRun
		sourceStepID = step.RetryOfStepID
	}
	if err := db.Read(ctx, func(tx *store.Tx) error {
		if run.TaskID != "" {
			if task, err := tx.Task(run.TaskID); err == nil {
				if rev, err := tx.TaskRevision(task.ID, task.CurrentRevision); err == nil && strings.TrimSpace(rev.Goal) != "" {
					capsule.Goal = boundedRunes(strings.TrimSpace(rev.Goal), 300)
				}
			}
		}
		events, err := tx.Events(sourceRunID, 0)
		if err != nil {
			return err
		}
		for _, event := range events {
			if event.StepID != sourceStepID || event.Type != "tool_finished" {
				continue
			}
			capsule.Tools = append(capsule.Tools, boundedRunes(string(event.Data), 180))
		}
		if len(capsule.Tools) > 8 {
			capsule.Tools = capsule.Tools[len(capsule.Tools)-8:]
		}
		if capsule.Reason == "" && sourceStepID != step.ID {
			if attempts, err := tx.StepAttempts(sourceStepID); err == nil && len(attempts) > 0 {
				capsule.Reason = boundedRunes(sanitize(strings.TrimSpace(attempts[len(attempts)-1].Error)), 300)
			}
		}
		return nil
	}); err != nil {
		return "", err
	}
	if len(capsule.Changed) == 0 && len(capsule.Tools) == 0 && capsule.Reason == "" && capsule.DraftTail == "" {
		return "", nil
	}
	encoded, err := json.Marshal(capsule)
	if err != nil {
		return "", err
	}
	if len(encoded) > maxContinuityCapsuleBytes {
		capsule.Stat = boundedRunes(capsule.Stat, 300)
		capsule.DraftTail = boundedRunes(capsule.DraftTail, 200)
		if len(capsule.Tools) > 4 {
			capsule.Tools = capsule.Tools[len(capsule.Tools)-4:]
		}
		encoded, _ = json.Marshal(capsule)
	}
	return fmt.Sprintf("Continuity capsule (the host captured this state; verify existing files before continuing and do not restart from scratch):\n%s\n", encoded), nil
}

func boundedRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}

func changedFilesSince(ctx context.Context, root, baseRef string) ([]string, string, error) {
	if baseRef == "" {
		baseRef = "HEAD"
	}
	if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
		names, err := gitOutput(ctx, root, "diff", "--name-only", baseRef)
		if err != nil {
			return nil, "", err
		}
		stat, _ := gitOutput(ctx, root, "diff", "--stat", baseRef)
		untracked, _ := gitOutput(ctx, root, "ls-files", "--others", "--exclude-standard")
		all := append(splitLines(names), splitLines(untracked)...)
		return uniqueStrings(all), stat, nil
	}
	return nil, "", nil
}

func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	full := append([]string{"-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
	output, err := cmd.Output()
	return string(output), err
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func splitLines(value string) []string {
	out := []string{}
	for _, line := range strings.Split(value, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
