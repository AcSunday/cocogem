package pathscope

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestNormalizeScopeResolvesSymlinksAndMissingSegments(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	root := filepath.Join(base, "project")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}

	resolvedRoot := NormalizeScope(root, root)
	if resolvedRoot == "" {
		t.Fatal("failed to resolve root")
	}
	if got := NormalizeScope(root, "inside.txt"); !ScopeContains(resolvedRoot, got) {
		t.Fatalf("inside target %q not contained in %q", got, resolvedRoot)
	}
	if got := NormalizeScope(root, "../"+filepath.Base(outside)); ScopeContains(resolvedRoot, got) {
		t.Fatalf("escaped target %q was contained in %q", got, resolvedRoot)
	}
	if got := NormalizeScope(root, link); ScopeContains(resolvedRoot, got) {
		t.Fatalf("symlink %q was contained in %q", got, resolvedRoot)
	}
	// Multi-level missing segments beneath a symlink must resolve through the
	// symlink target rather than staying lexically under root.
	nested := filepath.Join(link, "a", "b", "c.txt")
	got := NormalizeScope(root, nested)
	if ScopeContains(resolvedRoot, got) {
		t.Fatalf("nested missing path %q under symlink stayed inside %q", got, resolvedRoot)
	}
	if !ScopeContains(NormalizeScope(outside, outside), got) {
		t.Fatalf("nested missing path %q did not resolve under outside %q", got, outside)
	}
}

func TestBroadDirectoryScope(t *testing.T) {
	t.Parallel()
	for _, broad := range []string{"", "/", "/tmp", "/private/tmp", "/Users", "/home", "/Users/alice", "/etc"} {
		if !BroadDirectoryScope(broad) {
			t.Fatalf("BroadDirectoryScope(%q) = false, want true", broad)
		}
	}
	if BroadDirectoryScope("/tmp/cocogem-bounded-dir") {
		t.Fatal("bounded /tmp subdirectory should be allowed")
	}
	if BroadDirectoryScope("/Users/alice/work/project") {
		t.Fatal("bounded user subdirectory should be allowed")
	}
}

func TestSensitiveAndDeniedPolicyAndRegex(t *testing.T) {
	t.Parallel()
	root := "/work/pro.ject+(x)[y]"
	pattern := regexp.MustCompile(SensitiveRegex(root))
	for _, path := range []string{
		".env", ".env.local", ".ENV", ".EnV.local",
		".git/config", ".GiT/config", "sub/.git/config",
		"secrets/token", "SeCreTs/token",
		"keys/server.key", "keys/server.KEY",
		"id_rsa", "ID_RSA", ".git-credentials",
		".ssh/id_ed25519", ".cocogem/x", "app.sqlite",
	} {
		if !SensitivePath(path) || !DeniedPath(path) {
			t.Fatalf("%s must be both SensitivePath and DeniedPath", path)
		}
		if !pattern.MatchString(root + "/" + path) {
			t.Fatalf("SensitiveRegex missed %s", path)
		}
	}
	for _, path := range []string{"node_modules/pkg/index.js", "dist/app.js", "build/out"} {
		if SensitivePath(path) || !DeniedPath(path) {
			t.Fatalf("%s must be DeniedPath only, not SensitivePath", path)
		}
		if pattern.MatchString(root + "/" + path) {
			t.Fatalf("SensitiveRegex must not deny %s", path)
		}
	}
	if SensitivePath("src/main.go") || DeniedPath("src/main.go") {
		t.Fatal("normal source file was denied")
	}
	if pattern.MatchString("/work/proXject+(x)[y]/.env") {
		t.Fatal("root regex metacharacters were not escaped")
	}
}
