package claude

import (
	"slices"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

func TestClaudeAppendSystemArgsAndOptionalCapabilities(t *testing.T) {
	req := contract.Request{
		Executor: "claude",
		System:   "Static persona and core rules.",
	}
	base := ExecutionArgs("/tmp/mcp.json", "/tmp/settings.json", nil, req)
	idx := slices.Index(base, "--append-system-prompt")
	if idx < 0 || idx+1 >= len(base) || base[idx+1] != req.System {
		t.Fatalf("missing --append-system-prompt in ExecutionArgs: %v", base)
	}
	if slices.Contains(base, "--exclude-dynamic-system-prompt-sections") || slices.Contains(base, "--system-prompt-snapshot") {
		t.Fatalf("optional cache flags emitted without capability probe: %v", base)
	}

	withCaps := appendClaudeCapabilityArgs(base, []string{
		"claude_exclude_dynamic_system=supported",
		"claude_system_prompt_snapshot=supported",
	})
	if !slices.Contains(withCaps, "--exclude-dynamic-system-prompt-sections") {
		t.Fatalf("missing --exclude-dynamic-system-prompt-sections: %v", withCaps)
	}
	snapIdx := slices.Index(withCaps, "--system-prompt-snapshot")
	if snapIdx < 0 || snapIdx+1 >= len(withCaps) || withCaps[snapIdx+1] != "on" {
		t.Fatalf("missing --system-prompt-snapshot on: %v", withCaps)
	}
	count := 0
	for _, arg := range withCaps {
		if arg == "--append-system-prompt" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("--append-system-prompt duplicated %d times: %v", count, withCaps)
	}

	bidi := BidirectionalArgs("/tmp/mcp.json", "/tmp/settings.json", nil, req)
	bidiIdx := slices.Index(bidi, "--append-system-prompt")
	if bidiIdx < 0 || bidiIdx+1 >= len(bidi) || bidi[bidiIdx+1] != req.System {
		t.Fatalf("missing --append-system-prompt in BidirectionalArgs: %v", bidi)
	}
}
