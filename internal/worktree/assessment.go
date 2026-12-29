package worktree

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/domain/task"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

// These are control surfaces, not a list of words assumed to predict business risk.
// Bind the grant to exact control objects even when the patch does not touch them.
var deliveryControls = []string{".github", ".gitlab", ".gitlab-ci.yml", "Jenkinsfile", ".circleci", "azure-pipelines.yml", "buildkite.yml", ".buildkite", "cloudbuild.yaml", "netlify.toml", "vercel.json", ".gitattributes", ".gitmodules", ".agents", ".cocogem", "AGENTS.md", "CODEOWNERS"}

func protectedEntry(name string) bool {
	if !utf8.ValidString(name) || !filepath.IsLocal(name) || pathscope.SensitivePath(name) || strings.ContainsAny(name, "\n\r\\") {
		return true
	}
	for _, part := range strings.Split(name, "/") {
		for _, control := range deliveryControls {
			if strings.EqualFold(part, control) {
				return true
			}
		}
	}
	return false
}

// AssessChange establishes eligibility for a semantic review. It never
// certifies low risk. Inspect intermediate deltas too: a reverted secret or
// workflow in the pushed history is still published.
func (m *Manager) AssessChange(ctx context.Context, root, base, head string) task.ChangeAssessment {
	a := task.ChangeAssessment{Reason: "unknown"}
	if root == "" || base == head || !fullGitOID.MatchString(base) || !fullGitOID.MatchString(head) {
		return a
	}
	workflow, err := m.gitBinary(ctx, root, append([]string{"--no-replace-objects", "ls-tree", "-r", "-z", base, "--"}, deliveryControls...)...)
	if err != nil {
		return a
	}
	a.WorkflowDigest = digest(string(workflow))
	tree, err := m.git(ctx, root, "--no-replace-objects", "rev-parse", "--verify", base+"^{tree}")
	if err != nil || !fullGitOID.MatchString(tree) {
		return a
	}
	a.BaseTreeOID = tree
	chain, err := m.git(ctx, root, "--no-replace-objects", "rev-list", "--parents", "--reverse", base+".."+head)
	if err != nil {
		return a
	}
	previous := base
	seen := map[string]bool{}
	for _, line := range strings.Split(chain, "\n") {
		pair := strings.Fields(line)
		// A side branch has inputs outside the reviewed linear candidate.
		if len(pair) != 2 || pair[1] != previous || !fullGitOID.MatchString(pair[0]) {
			a.Reason = "history"
			return a
		}
		raw, err := m.gitBinary(ctx, root, "--no-replace-objects", "diff-tree", "-r", "-z", "--raw", "--no-abbrev", "--no-commit-id", "--no-renames", "--no-ext-diff", previous, pair[0])
		if err != nil {
			return a
		}
		for len(raw) > 0 {
			header, rest, ok := bytes.Cut(raw, []byte{0})
			if !ok {
				return a
			}
			name, tail, ok := bytes.Cut(rest, []byte{0})
			if !ok {
				return a
			}
			raw = tail
			fields := strings.Fields(string(header))
			if len(fields) != 5 {
				return a
			}
			if protectedEntry(string(name)) {
				a.Reason = "protected"
				return a
			}
			old, new := strings.TrimPrefix(fields[0], ":"), fields[1]
			if !(old == "100644" && (new == "100644" || new == "000000") || old == "000000" && new == "100644" || old == "100755" && new == old) {
				a.Reason = "file_type"
				return a
			}
			seen[string(name)] = true
		}
		previous = pair[0]
		a.Commits++
	}
	if previous != head || len(seen) == 0 {
		return a
	}
	a.Files = len(seen)
	a.Category = task.ScopeVerified
	a.Reason = ""
	return a
}
