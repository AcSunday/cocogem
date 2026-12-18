package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func clearClaudeConnectionEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"ANTHROPIC_API_KEY",
		"ANTHROPIC_AUTH_TOKEN",
		"ANTHROPIC_BASE_URL",
		"ANTHROPIC_MODEL",
		"ANTHROPIC_DEFAULT_MODEL",
		"ANTHROPIC_DEFAULT_OPUS_MODEL",
		"ANTHROPIC_DEFAULT_SONNET_MODEL",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL",
		"ANTHROPIC_DEFAULT_FABLE_MODEL",
		"CLAUDE_CODE_EFFORT_LEVEL",
	}
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			_ = os.Unsetenv(key)
			t.Cleanup(func() { _ = os.Setenv(key, value) })
		}
	}
}

func TestClaudeConnectionSettingsPreserves21xAllowlistAndStripsUnsafeFields(t *testing.T) {
	clearClaudeConnectionEnv(t)
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)

	rawSettings := map[string]any{
		"model":       "configured-model",
		"effortLevel": "high",
		"modelSettings": map[string]any{
			"claude-opus-4-6": map[string]any{"effortLevel": "xhigh"},
		},
		"env": map[string]string{
			"ANTHROPIC_AUTH_TOKEN":          "fixture-token",
			"ANTHROPIC_DEFAULT_MODEL":       "default-from-settings",
			"ANTHROPIC_DEFAULT_FABLE_MODEL": "fable-from-settings",
			"CLAUDE_CODE_EFFORT_LEVEL":      "medium",
			"UNSAFE_EXTRA_VAR":              "must-not-escape",
		},
		"hooks":          map[string]any{"PreToolUse": "unsafe-hook"},
		"enabledPlugins": map[string]any{"unsafe": true},
		"mcpServers":     map[string]any{"rogue": "blocked"},
	}
	encoded, err := json.Marshal(rawSettings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), encoded, 0600); err != nil {
		t.Fatal(err)
	}

	got, err := ConnectionSettings()
	if err != nil {
		t.Fatalf("ConnectionSettings failed: %v", err)
	}
	env, _ := got["env"].(map[string]string)
	if env["ANTHROPIC_DEFAULT_MODEL"] != "default-from-settings" {
		t.Fatalf("ANTHROPIC_DEFAULT_MODEL = %q, want %q", env["ANTHROPIC_DEFAULT_MODEL"], "default-from-settings")
	}
	if env["ANTHROPIC_DEFAULT_FABLE_MODEL"] != "fable-from-settings" {
		t.Fatalf("ANTHROPIC_DEFAULT_FABLE_MODEL = %q, want %q", env["ANTHROPIC_DEFAULT_FABLE_MODEL"], "fable-from-settings")
	}
	if env["CLAUDE_CODE_EFFORT_LEVEL"] != "medium" {
		t.Fatalf("CLAUDE_CODE_EFFORT_LEVEL = %q, want %q", env["CLAUDE_CODE_EFFORT_LEVEL"], "medium")
	}
	if env["UNSAFE_EXTRA_VAR"] != "" {
		t.Fatalf("UNSAFE_EXTRA_VAR leaked: %q", env["UNSAFE_EXTRA_VAR"])
	}
	ms, ok := got["modelSettings"].(map[string]any)
	if !ok {
		t.Fatalf("modelSettings missing or wrong type: %#v", got["modelSettings"])
	}
	opus, _ := ms["claude-opus-4-6"].(map[string]any)
	if opus["effortLevel"] != "xhigh" {
		t.Fatalf("modelSettings content = %#v, want claude-opus-4-6.effortLevel=xhigh", ms)
	}
	gotJSON, _ := json.Marshal(got)
	for _, forbidden := range []string{"unsafe-hook", "rogue", "must-not-escape"} {
		if strings.Contains(string(gotJSON), forbidden) {
			t.Fatalf("disallowed field %q escaped into settings: %s", forbidden, gotJSON)
		}
	}

	t.Setenv("ANTHROPIC_DEFAULT_FABLE_MODEL", "fable-from-env")
	t.Setenv("ANTHROPIC_DEFAULT_MODEL", "default-from-env")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "low")
	gotEnv, err := ConnectionSettings()
	if err != nil {
		t.Fatalf("ConnectionSettings with env override failed: %v", err)
	}
	env2 := gotEnv["env"].(map[string]string)
	if env2["ANTHROPIC_DEFAULT_FABLE_MODEL"] != "fable-from-env" ||
		env2["ANTHROPIC_DEFAULT_MODEL"] != "default-from-env" ||
		env2["CLAUDE_CODE_EFFORT_LEVEL"] != "low" {
		t.Fatalf("env precedence failed: %#v", env2)
	}
}

func TestClaudeConnectionSettingsRejectsInvalidModelSettingsWithoutLeak(t *testing.T) {
	clearClaudeConnectionEnv(t)
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"modelSettings":"secret-invalid-value"}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := ConnectionSettings()
	if err == nil {
		t.Fatal("expected error for non-object modelSettings")
	}
	if strings.Contains(err.Error(), "secret-invalid-value") {
		t.Fatalf("error leaked settings content: %v", err)
	}
}

func TestClaudeInfoFromSettingsTracks21xFieldsInDigest(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"model":       "base-model",
			"effortLevel": "high",
			"modelSettings": map[string]any{
				"claude-opus-4-6": map[string]any{"effortLevel": "high"},
			},
			"env": map[string]string{
				"ANTHROPIC_AUTH_TOKEN":          "fixture",
				"ANTHROPIC_DEFAULT_MODEL":       "default-a",
				"ANTHROPIC_DEFAULT_FABLE_MODEL": "fable-a",
				"CLAUDE_CODE_EFFORT_LEVEL":      "medium",
			},
		}
	}
	baseInfo := InfoFromSettings(base(), "default")

	mutations := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{
			name: "ANTHROPIC_DEFAULT_FABLE_MODEL",
			mutate: func(s map[string]any) {
				s["env"].(map[string]string)["ANTHROPIC_DEFAULT_FABLE_MODEL"] = "fable-b"
			},
		},
		{
			name: "ANTHROPIC_DEFAULT_MODEL",
			mutate: func(s map[string]any) {
				s["env"].(map[string]string)["ANTHROPIC_DEFAULT_MODEL"] = "default-b"
			},
		},
		{
			name: "CLAUDE_CODE_EFFORT_LEVEL",
			mutate: func(s map[string]any) {
				s["env"].(map[string]string)["CLAUDE_CODE_EFFORT_LEVEL"] = "low"
			},
		},
		{
			name: "modelSettings",
			mutate: func(s map[string]any) {
				s["modelSettings"] = map[string]any{
					"claude-opus-4-6": map[string]any{"effortLevel": "xhigh"},
				}
			},
		},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			changed := base()
			tc.mutate(changed)
			got := InfoFromSettings(changed, "default")
			if got.Identity == baseInfo.Identity {
				t.Fatalf("changing %s did not invalidate connection identity (%s)", tc.name, got.Identity)
			}
		})
	}

	fallback := InfoFromSettings(map[string]any{
		"env": map[string]string{"ANTHROPIC_DEFAULT_MODEL": "claude-default-21x"},
	}, "default")
	if fallback.ResolvedModel != "claude-default-21x" {
		t.Fatalf("ResolvedModel = %q, want %q", fallback.ResolvedModel, "claude-default-21x")
	}
}
