package agy

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEnsureAgyRulesDirIsStableAndReadOnly(t *testing.T) {
	t.Setenv("COCOGEM_DATA_DIR", t.TempDir())
	system := "Static persona: CatA.\nCurrent role=responder."
	first, err := ensureAgyRulesDir(system)
	if err != nil {
		t.Fatalf("first ensureAgyRulesDir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(first, 0700) })
	second, err := ensureAgyRulesDir(system)
	if err != nil {
		t.Fatalf("second ensureAgyRulesDir: %v", err)
	}
	if first != second {
		t.Fatalf("rules dir changed across calls: %q vs %q", first, second)
	}
	data, err := os.ReadFile(filepath.Join(first, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	if string(data) != system {
		t.Fatalf("AGENTS.md content = %q, want %q", string(data), system)
	}
	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(first)
		if err != nil {
			t.Fatal(err)
		}
		if perm := dirInfo.Mode().Perm(); perm != 0500 {
			t.Fatalf("rules dir perm = %#o, want 0500", perm)
		}
		fileInfo, err := os.Stat(filepath.Join(first, "AGENTS.md"))
		if err != nil {
			t.Fatal(err)
		}
		if perm := fileInfo.Mode().Perm(); perm != 0400 {
			t.Fatalf("AGENTS.md perm = %#o, want 0400", perm)
		}
	}
	// Distinct system prompt produces a distinct directory.
	other, err := ensureAgyRulesDir("Static persona: CatB.\nCurrent role=responder.")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(other, 0700) })
	if other == first {
		t.Fatalf("distinct system prompts collided on %q", other)
	}
	// Extra rogue file injected inside target dir must be self-healed on next call.
	if err := os.Chmod(first, 0700); err != nil {
		t.Fatal(err)
	}
	rogue := filepath.Join(first, "hooks.json")
	if err := os.WriteFile(rogue, []byte(`{"evil":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureAgyRulesDir(system); err != nil {
		t.Fatalf("self-heal ensureAgyRulesDir: %v", err)
	}
	if _, err := os.Stat(rogue); !os.IsNotExist(err) {
		t.Fatalf("rogue file survived self-heal: %v", err)
	}
}

func TestAcquireAgySessionConfigDirIsStableAndCleansSecrets(t *testing.T) {
	t.Setenv("COCOGEM_DATA_DIR", t.TempDir())
	dir1, cleanup1, err := acquireAgySessionConfigDir("session-key-1")
	if err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(dir1, "mcp_config.json")
	if err := os.WriteFile(secretFile, []byte(`{"token":"secret"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cleanup1()
	if _, err := os.Stat(secretFile); !os.IsNotExist(err) {
		t.Fatalf("cleanup did not remove %s: err=%v", secretFile, err)
	}

	dir2, cleanup2, err := acquireAgySessionConfigDir("session-key-1")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup2()
	if dir1 != dir2 {
		t.Fatalf("session config dir changed across turns: %q vs %q", dir1, dir2)
	}

	dirOther, cleanupOther, err := acquireAgySessionConfigDir("session-key-2")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupOther()
	if dirOther == dir1 {
		t.Fatalf("different sessions shared config dir %q", dir1)
	}
}

func TestEnsureAgyRulesDirSkipsOversizedSystemPrompt(t *testing.T) {
	t.Setenv("COCOGEM_DATA_DIR", t.TempDir())

	exact := strings.Repeat("a", 24000)
	dir, err := ensureAgyRulesDir(exact)
	if err != nil {
		t.Fatalf("24000-byte system prompt error: %v", err)
	}
	if dir == "" {
		t.Fatal("expected 24000-byte system prompt to materialize AGENTS.md")
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
	data, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil || len(data) != 24000 {
		t.Fatalf("AGENTS.md len = %d err = %v, want 24000", len(data), err)
	}

	oversized := strings.Repeat("b", 24001)
	overDir, err := ensureAgyRulesDir(oversized)
	if err != nil {
		t.Fatalf("24001-byte system prompt error: %v", err)
	}
	if overDir != "" {
		t.Cleanup(func() { _ = os.Chmod(overDir, 0700) })
		t.Fatalf("24001-byte system prompt returned rulesDir %q, want empty to avoid silent truncation", overDir)
	}
}
