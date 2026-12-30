//go:build darwin

package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompileDarwinSBPLStrictnessAndUnifiedSensitiveDenial(t *testing.T) {
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(root, ".env")
	if err := os.WriteFile(envFile, []byte("SECRET_ENV_VALUE"), 0600); err != nil {
		t.Fatal(err)
	}
	sb, err := NewNative(filepath.Join(area, "private"))
	if err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(root)
	profilePath, err := sb.Profile("strict", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	profile := string(data)
	for _, forbidden := range []string{"(allow process*)", "(allow mach-lookup)\n", ".cargo\""} {
		if strings.Contains(profile, forbidden) {
			t.Fatalf("unified Seatbelt profile still contains overly broad rule %q:\n%s", forbidden, profile)
		}
	}
	for _, required := range []string{
		"(deny default)",
		"(deny appleevent-send)",
		`(deny process-exec (literal "/bin/launchctl") (literal "/usr/bin/osascript"))`,
		`(deny file-read-data (literal "/bin/launchctl") (literal "/usr/bin/osascript"))`,
		"(deny file-read-data (regex #",
	} {
		if !strings.Contains(profile, required) {
			t.Fatalf("unified Seatbelt profile missing %q:\n%s", required, profile)
		}
	}

	// Real kernel check: sandboxed native command cannot read project .env.
	wrapped := sb.Wrap(profilePath, root, "cat "+ShellQuote(envFile))
	out, err := exec.Command("/bin/bash", "--noprofile", "--norc", "-c", wrapped).CombinedOutput()
	if err == nil || strings.Contains(string(out), "SECRET_ENV_VALUE") {
		t.Fatalf("project .env was readable inside native sandbox: err=%v out=%q", err, out)
	}

	// Real kernel check: one-shot sensitive approval re-allows the exact file.
	approvedProfile, err := sb.Profile("approved-env", []string{envFile}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wrappedApproved := sb.Wrap(approvedProfile, root, "cat "+ShellQuote(envFile))
	out, err = exec.Command("/bin/bash", "--noprofile", "--norc", "-c", wrappedApproved).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "SECRET_ENV_VALUE") {
		t.Fatalf("approved one-shot sensitive read failed: err=%v out=%q", err, out)
	}

	// Real kernel check: osascript / launchctl cannot execute.
	wrappedHelper := sb.Wrap(profilePath, root, "/usr/bin/osascript -e 'return 1'")
	if out, err := exec.Command("/bin/bash", "--noprofile", "--norc", "-c", wrappedHelper).CombinedOutput(); err == nil {
		t.Fatalf("osascript unexpectedly succeeded inside sandbox: %q", out)
	}
}

func TestCompileDarwinSBPLProtectsSensitiveReadOnlyRoots(t *testing.T) {
	area := t.TempDir()
	work := filepath.Join(area, "work")
	source := filepath.Join(area, "source")
	if err := os.MkdirAll(work, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(source, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "README.md"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, ".env"), []byte("TOP_SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, ".git", "config"), []byte("[core]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	profile := CompileDarwinSBPL(Policy{
		ProjectRoots:           []string{work},
		SensitiveReadOnlyRoots: []string{source},
		ExecRoots:              []string{"/bin/cat", "/bin/sh"},
	})
	if !strings.Contains(profile, `(deny file-write* (literal `) {
		t.Fatalf("missing write deny for SensitiveReadOnlyRoots:\n%s", profile)
	}
	if strings.Count(profile, "(deny file-read-data (regex #") < 2 {
		t.Fatalf("expected SensitiveRegex read deny for both ProjectRoots and SensitiveReadOnlyRoots:\n%s", profile)
	}
	if strings.Count(profile, "(deny file-write* (regex #") < 2 {
		t.Fatalf("expected SensitiveRegex write deny for both ProjectRoots and SensitiveReadOnlyRoots:\n%s", profile)
	}
}
