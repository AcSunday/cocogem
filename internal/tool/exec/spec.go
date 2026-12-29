package exec

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

// Register registers all self-contained command/test/git ToolSpecs on reg.
func Register(reg *registry.Registry) {
	reg.Register(registry.ToolSpec{
		Name:         "run_command",
		Description:  "Execute an argv command in this workspace or task working directory. Under workspace_autonomous it runs inside the host OS sandbox (allowing the bound worktree, IO exchange directories, /tmp and loopback); under full_access it runs directly with host credentials. Work on copies, preserve inputs, obey the user's objective and publish actual output files with publish_file. No shell is inserted; use an explicit shell argv only when needed. Captures exit code and bounded output. Never rerun an uncertain external write.",
		Schema:       registry.ObjectSchema(map[string]any{"argv": map[string]any{"type": "array", "minItems": 1, "maxItems": 128, "items": registry.TextSchema("An exact argv element")}, "cwd": registry.TextSchema("Relative directory under the working directory; default ."), "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 600}}, "argv"),
		Action:       "execute",
		ReadOnlySafe: false,
		SelfBounded:  true,
		Handler:      ExecuteCommand,
	})

	reg.Register(registry.ToolSpec{
		Name:         "git_inspect",
		Description:  "Deterministically inspect the bound repository without running project code: subcommand=status (working tree and branch), diff (unstaged changes), log (bounded recent history) or show (one commit). External diff drivers, textconv and repository hooks are disabled; no network remote is contacted. path is a repository-relative scope; revision is a branch, tag or commit. This tool is read-only and is available in plan-only and review steps.",
		Schema:       registry.ObjectSchema(map[string]any{"subcommand": map[string]any{"type": "string", "enum": []string{"status", "diff", "log", "show"}}, "path": registry.TextSchema("Repository-relative path; defaults to ."), "revision": registry.TextSchema("Branch, tag or commit for log/show"), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200}}, "subcommand"),
		Action:       "read",
		ReadOnlySafe: true,
		Handler: func(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
			var in GitInspectInput
			if err := registry.Decode(raw, &in); err != nil {
				return "", err
			}
			return GitInspect(ctx, scope.Root, in)
		},
	})

	reg.Register(registry.ToolSpec{
		Name:         "run_test",
		Description:  "Run project-native checks in the OS sandbox without network, credentials or caller shell arguments. Check the project CI first. auto detects a manifest in the relative target directory. Use make for existing project targets. Inspect verified and evidence_reason. Fresh Go events or JUnit reports from pytest, unittest, direct Vitest or node --test can verify behavior. A zero exit alone, build, lint, typecheck or an unrecognized runner provides supporting evidence only.",
		Schema:       registry.ObjectSchema(map[string]any{"toolchain": map[string]any{"type": "string", "enum": []string{"auto", "go", "npm", "pnpm", "yarn", "pytest", "unittest", "cargo", "make"}}, "kind": map[string]any{"type": "string", "enum": []string{"test", "typecheck", "lint", "build"}}, "filter": registry.TextSchema("Single test selector, ^[A-Za-z0-9_./:-]+$, at most 240 characters"), "target": registry.TextSchema("Relative project directory; defaults to ."), "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 600, "description": "Bounded execution limit; defaults to 120 seconds"}}, "toolchain"),
		Action:       "execute",
		ReadOnlySafe: false,
		SelfBounded:  true,
		Handler: func(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
			var in RunTestInput
			if err := registry.Decode(raw, &in); err != nil {
				return "", err
			}
			in.privateTemp = scope.PrivateTemp || scope.TestBaseline != nil
			test, err := RunTest(ctx, scope.Root, in)
			if err != nil {
				return "", err
			}
			sourceKind := "test"
			if test.Kind != "" && test.Kind != TestKindTest {
				sourceKind = "check"
			}
			verified := test.Verified()
			if test.Receipt != nil && scope.TestBaseline != nil {
				test.Receipt.Baseline = scope.TestBaseline(TestPlanMatcher(test.Toolchain, test.Target))
				if verified && test.Receipt.Baseline == "" {
					verified = false
					test.EvidenceReason = "project test definitions differ from the base or could not be verified; use an independent unchanged check"
				}
			}
			source, err := scope.Capture(domconv.Source{Kind: sourceKind, TestReceipt: test.Receipt, Title: test.Command, Path: test.Target, SHA256: test.WorkspaceSHA256, Content: test.Output, CapturedAt: domid.Now(), Truncated: test.Truncated, ExitCode: test.ExitCode, TimedOut: test.TimedOut})
			if err != nil {
				return "", err
			}
			if !test.Passed {
				reason := "test exited with code " + strconv.Itoa(test.ExitCode)
				if test.TimedOut {
					reason = "test exceeded its bounded timeout and was killed"
				}
				return "", fmt.Errorf("test_failed: %s; command=%s; source_id=%s; output:\n%s", reason, test.Command, source.ID, registry.UTF8Prefix(test.Output, 4096))
			}
			result := map[string]any{
				"passed": true, "verified": verified, "toolchain": test.Toolchain, "kind": test.Kind, "filter": test.Filter,
				"target": test.Target, "command": test.Command, "exit_code": 0, "duration_ms": test.DurationMS,
				"truncated": test.Truncated, "workspace_sha256": test.WorkspaceSHA256,
				"workspace_changed": test.WorkspaceChanged, "evidence_reason": test.EvidenceReason,
				"source_id": source.ID, "output_preview": registry.UTF8Prefix(test.Output, 4096),
			}
			return registry.MarshalObservation(result)
		},
	})
}
