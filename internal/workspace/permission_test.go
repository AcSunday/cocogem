package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

// TestNormalizeScopeResolvesSymlinksAndMissingSegments proves the scope guard is
// a real-path comparison, not a string prefix:
//   - a relative target resolves against the root, never the process cwd;
//   - a symlink inside the root that points outside resolves to the outside
//     target and is therefore not "inside" the root;
//   - a not-yet-existing child under that symlink keeps the resolved outside
//     prefix instead of a lexical inside prefix.
func TestNormalizeScopeResolvesSymlinksAndMissingSegments(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "inside.txt"), []byte("in"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	resolvedRoot := pathscope.NormalizeScope(root, root)
	if resolvedRoot == "" {
		t.Fatal("root scope was not resolved")
	}
	t.Run("relative target resolves against the root", func(t *testing.T) {
		got := pathscope.NormalizeScope(root, "inside.txt")
		if !pathscope.ScopeContains(resolvedRoot, got) {
			t.Fatalf("relative in-root target = %q, root = %q", got, resolvedRoot)
		}
	})
	t.Run("relative escape is outside", func(t *testing.T) {
		got := pathscope.NormalizeScope(root, "../"+filepath.Base(outside))
		if pathscope.ScopeContains(resolvedRoot, got) {
			t.Fatalf("relative escaping target %q was treated as inside %q", got, resolvedRoot)
		}
	})
	t.Run("symlink to outside is outside", func(t *testing.T) {
		got := pathscope.NormalizeScope(root, link)
		if pathscope.ScopeContains(resolvedRoot, got) {
			t.Fatalf("symlink target %q was treated as inside %q", got, resolvedRoot)
		}
	})
	t.Run("missing child under an escaping symlink is outside", func(t *testing.T) {
		got := pathscope.NormalizeScope(root, filepath.Join(link, "newdir", "file.txt"))
		if pathscope.ScopeContains(resolvedRoot, got) {
			t.Fatalf("missing child under an escaping symlink %q was treated as inside %q", got, resolvedRoot)
		}
		if !pathscope.ScopeContains(pathscope.NormalizeScope(outside, outside), got) {
			t.Fatalf("missing child did not resolve under the real outside dir: %q", got)
		}
	})
	t.Run("absolute inside path is inside", func(t *testing.T) {
		got := pathscope.NormalizeScope(root, filepath.Join(root, "inside.txt"))
		if !pathscope.ScopeContains(resolvedRoot, got) {
			t.Fatalf("absolute inside target %q was treated as outside %q", got, resolvedRoot)
		}
	})
	t.Run("sibling prefix is not inside", func(t *testing.T) {
		sibling := root + "-sibling"
		if err := os.MkdirAll(sibling, 0700); err != nil {
			t.Fatal(err)
		}
		if pathscope.ScopeContains(resolvedRoot, pathscope.NormalizeScope(root, sibling)) {
			t.Fatalf("sibling path prefix was accepted as inside %q", resolvedRoot)
		}
	})
}

// TestRequestableActionsCoverDeniableClasses pins the request offer: every class
// a mode can deny must be requestable, otherwise an outside effect fails with no
// way for the member to ask.
func TestRequestableActionsCoverDeniableClasses(t *testing.T) {
	for _, mode := range []string{ExecutionWorkspaceAutonomous, ExecutionWorkspaceAutonomous} {
		for _, action := range []string{"read", "write", "run_test", "execute", "network", "publish_artifact"} {
			if !containsAction(RequestableActions(mode), action) {
				t.Fatalf("%s cannot request %q: %v", mode, action, RequestableActions(mode))
			}
		}
	}
	if got := RequestableActions(ExecutionFullAccess); len(got) != 0 {
		t.Fatalf("full access should ask nothing: %v", got)
	}
}

func containsAction(actions []string, want string) bool {
	for _, action := range actions {
		if action == want {
			return true
		}
	}
	return false
}

// TestDirectoryScopeGrantsStayInsideTheirSubtree is the A12 regression: a
// directory grant covers a new file in that subtree and any read, but a broader
// root is refused and a sibling stays outside.
func TestDirectoryScopeGrantsStayInsideTheirSubtree(t *testing.T) {
	parent := t.TempDir()
	ext := filepath.Join(parent, "ext-dir")
	if err := os.MkdirAll(filepath.Join(ext, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(ext)
	if err != nil {
		t.Fatal(err)
	}
	grant := pathscope.NormalizeScope(resolved, resolved)
	for _, target := range []string{
		filepath.Join(resolved, "nested", "new-file.txt"),
		filepath.Join(resolved, "another.txt"),
	} {
		if !pathscope.ScopeContains(grant, pathscope.NormalizeScope(resolved, target)) {
			t.Fatalf("directory grant did not cover %s", target)
		}
	}
	if pathscope.ScopeContains(grant, pathscope.NormalizeScope(resolved, filepath.Join(parent, "sibling.txt"))) {
		t.Fatal("a directory grant covered a sibling outside its subtree")
	}
	if !GrantCoversAction("write", "read") || !GrantCoversAction("execute", "write") {
		t.Fatal("a higher grant level must cover a lower request")
	}
	if GrantCoversAction("read", "write") || GrantCoversAction("read", "execute") {
		t.Fatal("a read grant must not authorize a write or command")
	}
	if !pathscope.BroadDirectoryScope("/") || !pathscope.BroadDirectoryScope("/Users") || !pathscope.BroadDirectoryScope("/tmp") {
		t.Fatal("a system-level directory was not classified as broad")
	}
	if pathscope.BroadDirectoryScope(filepath.Join(parent, "ext-dir")) {
		t.Fatal("a bounded project subtree was classified as broad")
	}
}
