package agy

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func isolateAgyEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, key := range []string{
		"GEMINI_API_KEY",
		"GOOGLE_API_KEY",
		"ANTHROPIC_API_KEY",
		"OPENAI_API_KEY",
		"GOOGLE_GEMINI_BASE_URL",
		"AGY_MODEL",
	} {
		t.Setenv(key, "")
	}
	return home
}

func TestInspectConnectionStableAcrossAuthDirectoryModTimeChanges(t *testing.T) {
	home := isolateAgyEnv(t)
	antigravityDir := filepath.Join(home, ".gemini", "antigravity")
	antigravityCLIDir := filepath.Join(home, ".gemini", "antigravity-cli")
	for _, dir := range []string{antigravityDir, antigravityCLIDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	first, err := New().InspectConnection(t.Context(), "default", "")
	if err != nil {
		t.Fatalf("directory-only auth home should succeed: %v", err)
	}
	if first.Identity == "" {
		t.Fatal("expected non-empty connection identity")
	}

	if err := os.WriteFile(filepath.Join(antigravityDir, "session-artifact.json"), []byte(`{"turn":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Hour)
	for _, dir := range []string{antigravityDir, antigravityCLIDir} {
		if err := os.Chtimes(dir, later, later); err != nil {
			t.Fatal(err)
		}
	}

	second, err := New().InspectConnection(t.Context(), "default", "")
	if err != nil {
		t.Fatalf("InspectConnection after directory churn failed: %v", err)
	}
	if first.Identity != second.Identity {
		t.Fatalf("connection identity rotated after auth directory ModTime change: before=%q after=%q", first.Identity, second.Identity)
	}
}

func TestInspectConnectionStableAcrossAuthFileModTimeChanges(t *testing.T) {
	home := isolateAgyEnv(t)
	antigravityDir := filepath.Join(home, ".gemini", "antigravity")
	if err := os.MkdirAll(antigravityDir, 0700); err != nil {
		t.Fatal(err)
	}
	oauthPath := filepath.Join(antigravityDir, "oauth_creds.json")
	userSettingsPath := filepath.Join(antigravityDir, "user_settings.pb")
	if err := os.WriteFile(oauthPath, []byte(`{"access_token":"tok-1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userSettingsPath, []byte("pb-v1"), 0600); err != nil {
		t.Fatal(err)
	}

	first, err := New().InspectConnection(t.Context(), "default", "")
	if err != nil {
		t.Fatalf("InspectConnection failed: %v", err)
	}

	if err := os.WriteFile(oauthPath, []byte(`{"access_token":"tok-2"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userSettingsPath, []byte("pb-v2"), 0600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Hour)
	for _, path := range []string{oauthPath, userSettingsPath} {
		if err := os.Chtimes(path, later, later); err != nil {
			t.Fatal(err)
		}
	}

	second, err := New().InspectConnection(t.Context(), "default", "")
	if err != nil {
		t.Fatalf("InspectConnection after auth file ModTime update failed: %v", err)
	}
	if first.Identity != second.Identity {
		t.Fatalf("connection identity rotated after auth file ModTime change: before=%q after=%q", first.Identity, second.Identity)
	}
}

func TestInspectConnectionRotatesOnConfigAndEnvChanges(t *testing.T) {
	t.Run("settings.json content change", func(t *testing.T) {
		home := isolateAgyEnv(t)
		antigravityDir := filepath.Join(home, ".gemini", "antigravity")
		if err := os.MkdirAll(antigravityDir, 0700); err != nil {
			t.Fatal(err)
		}
		settingsPath := filepath.Join(antigravityDir, "settings.json")
		if err := os.WriteFile(settingsPath, []byte(`{"model":"gemini-2.5-pro","effort":"high"}`), 0600); err != nil {
			t.Fatal(err)
		}
		first, err := New().InspectConnection(t.Context(), "default", "")
		if err != nil {
			t.Fatalf("InspectConnection failed: %v", err)
		}

		if err := os.WriteFile(settingsPath, []byte(`{"model":"gemini-2.5-pro","effort":"low"}`), 0600); err != nil {
			t.Fatal(err)
		}
		second, err := New().InspectConnection(t.Context(), "default", "")
		if err != nil {
			t.Fatalf("InspectConnection after settings edit failed: %v", err)
		}
		if first.Identity == second.Identity {
			t.Fatalf("expected settings.json content change to rotate identity, stayed %q", first.Identity)
		}
	})

	t.Run("AGY_MODEL change", func(t *testing.T) {
		home := isolateAgyEnv(t)
		if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity"), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AGY_MODEL", "model-a")
		first, err := New().InspectConnection(t.Context(), "default", "")
		if err != nil {
			t.Fatalf("InspectConnection failed: %v", err)
		}

		t.Setenv("AGY_MODEL", "model-b")
		second, err := New().InspectConnection(t.Context(), "default", "")
		if err != nil {
			t.Fatalf("InspectConnection after AGY_MODEL change failed: %v", err)
		}
		if first.Identity == second.Identity || first.ResolvedModel != "model-a" || second.ResolvedModel != "model-b" {
			t.Fatalf("expected AGY_MODEL change to rotate identity and model: before=%+v after=%+v", first, second)
		}
	})

	t.Run("GOOGLE_GEMINI_BASE_URL change", func(t *testing.T) {
		home := isolateAgyEnv(t)
		if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity"), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOOGLE_GEMINI_BASE_URL", "https://a.invalid")
		first, err := New().InspectConnection(t.Context(), "default", "")
		if err != nil {
			t.Fatalf("InspectConnection failed: %v", err)
		}

		t.Setenv("GOOGLE_GEMINI_BASE_URL", "https://b.invalid")
		second, err := New().InspectConnection(t.Context(), "default", "")
		if err != nil {
			t.Fatalf("InspectConnection after GOOGLE_GEMINI_BASE_URL change failed: %v", err)
		}
		if first.Identity == second.Identity {
			t.Fatalf("expected GOOGLE_GEMINI_BASE_URL change to rotate identity, stayed %q", first.Identity)
		}
	})
}

func TestInspectConnectionErrorsWithoutAuthOrConfig(t *testing.T) {
	isolateAgyEnv(t)
	if info, err := New().InspectConnection(t.Context(), "default", ""); err == nil {
		t.Fatalf("expected error with empty HOME and no auth/config, got %+v", info)
	}
}
