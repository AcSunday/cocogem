package codex

import (
	"strings"
	"testing"
)

func TestNewCodexProfileNameDeterminismAndIsolation(t *testing.T) {
	first := newCodexProfileName("session-a")
	second := newCodexProfileName("session-a")
	if first != second {
		t.Fatalf("profile name changed for same sessionKey: %q vs %q", first, second)
	}
	if !strings.HasPrefix(first, "cocogem-project-") || first == "cocogem-project" {
		t.Fatalf("unexpected profile name format: %q", first)
	}
	other := newCodexProfileName("session-b")
	if other == first {
		t.Fatalf("different session keys collided on %q", other)
	}
	eph1 := newCodexProfileName("")
	eph2 := newCodexProfileName("")
	if eph1 == eph2 {
		t.Fatalf("ephemeral profile names collided: %q", eph1)
	}
}
