package shellast

import (
	"strings"
	"testing"
)

func TestFindInteractiveCLISubstitution(t *testing.T) {
	blocked := []struct {
		name        string
		command     string
		wantCommand string
		wantBacktic bool
		wantHeredoc bool
	}{
		{
			name:        "incident gh pr edit double-quoted backtick agy",
			command:     "gh pr edit 43 --body \"Support Antigravity (`agy`) CLI in Cocogem\"",
			wantCommand: "agy",
			wantBacktic: true,
		},
		{
			name:        "double-quoted dollar-paren codex",
			command:     `git commit -m "fix $(codex) adapter"`,
			wantCommand: "codex",
			wantBacktic: false,
		},
		{
			name:        "double-quoted backtick claude with path",
			command:     "gh pr comment 1 --body \"tested with (`/usr/local/bin/claude`)\"",
			wantCommand: "claude",
			wantBacktic: true,
		},
		{
			name:        "unquoted heredoc backtick opencode",
			command:     "gh pr edit 43 --body-file - <<EOF\nTested with (`opencode`) CLI\nEOF",
			wantCommand: "opencode",
			wantBacktic: true,
			wantHeredoc: true,
		},
		{
			name:        "nested zsh -c double-quoted backtick pi",
			command:     `zsh -c 'gh pr edit 1 --body "works with (` + "`pi`" + `)"'`,
			wantCommand: "pi",
			wantBacktic: true,
		},
	}

	for _, tc := range blocked {
		t.Run("block_"+tc.name, func(t *testing.T) {
			hit, ok := FindInteractiveCLISubstitution(tc.command)
			if !ok {
				t.Fatalf("expected block for %q, got allowed", tc.command)
			}
			if hit.Command != tc.wantCommand || hit.Backtick != tc.wantBacktic || hit.Heredoc != tc.wantHeredoc {
				t.Fatalf("hit = %+v, want cmd=%q backtick=%v heredoc=%v", hit, tc.wantCommand, tc.wantBacktic, tc.wantHeredoc)
			}
			msg := hit.RefusalMessage()
			if !strings.Contains(msg, "--body-file - <<'EOF'") || !strings.Contains(msg, tc.wantCommand) {
				t.Fatalf("refusal message missing hint: %q", msg)
			}
		})
	}

	allowed := []struct {
		name    string
		command string
	}{
		{
			name:    "single-quoted heredoc with backticks",
			command: "gh pr edit 43 --body-file - <<'EOF'\nSupport Antigravity (`agy`) CLI\nEOF",
		},
		{
			name:    "single-quoted body with backticks",
			command: "gh pr edit 43 --body 'Support Antigravity (`agy`) CLI'",
		},
		{
			name:    "escaped backticks inside double quotes",
			command: `gh pr edit 43 --body "Support Antigravity (\` + "`agy\\" + "`)" + `"`,
		},
		{
			name:    "legitimate git command substitution",
			command: `gh pr edit 43 --body "commit $(git rev-parse --short HEAD)"`,
		},
		{
			name:    "legitimate backtick pwd",
			command: "echo \"dir: `pwd`\"",
		},
		{
			name:    "agent CLI with arguments inside substitution",
			command: `echo "version: $(agy --version)"`,
		},
		{
			name:    "top-level non-quoted invocation",
			command: `agy --help`,
		},
	}

	for _, tc := range allowed {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			if hit, ok := FindInteractiveCLISubstitution(tc.command); ok {
				t.Fatalf("unexpected block for %q: %+v", tc.command, hit)
			}
		})
	}
}
