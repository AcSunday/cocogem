package skill

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
)

func testBuiltinFS(bootstrap, shared, body string) fstest.MapFS {
	return fstest.MapFS{
		"BOOTSTRAP.md":                   &fstest.MapFile{Data: []byte(bootstrap)},
		"_shared/references/evidence.md": &fstest.MapFile{Data: []byte(shared)},
		"debugging/SKILL.md": &fstest.MapFile{
			Data: []byte("---\nname: debugging\ndescription: Use when root cause is unknown. Not for guesses. Output: evidence.\n---\n" + body + "\n"),
		},
		"debugging/references/check.md": &fstest.MapFile{Data: []byte("# Checklist\nVerify logs.\n")},
	}
}

func TestBuildBundleAndBoundViewIsolation(t *testing.T) {
	projRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	projFile := filepath.Join(projRoot, ".agents", "skills", "proj-guide", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(projFile), 0o700); err != nil {
		t.Fatal(err)
	}
	v1Body := "---\nname: proj-guide\ndescription: Project guide v1.\n---\nFollow V1.\n"
	if err := os.WriteFile(projFile, []byte(v1Body), 0o600); err != nil {
		t.Fatal(err)
	}

	reg, err := New(testBuiltinFS("# Bootstrap v1\n", "# Evidence v1\n", "Debug v1."))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := reg.Snapshot(projRoot).BuildBundle([]string{"debugging"})
	if err != nil {
		t.Fatal(err)
	}
	view, err := NewBoundView(resolved)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(view.EnabledIDs(), []string{"debugging", "proj-guide"}) {
		t.Fatalf("EnabledIDs = %v", view.EnabledIDs())
	}

	// Mutate project file on disk after bundle creation; BoundView must still serve V1.
	if err := os.WriteFile(projFile, []byte("---\nname: proj-guide\ndescription: Project guide v2.\n---\nFollow V2.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body, ver, digest, err := view.Read("proj-guide", "")
	if err != nil {
		t.Fatal(err)
	}
	if body != v1Body || digest != domid.ContentDigestString(v1Body) || ver != digest {
		t.Fatalf("BoundView served mutated bytes: body=%q ver=%s digest=%s", body, ver, digest)
	}
	sharedBody, _, sharedDigest, err := view.Read(SharedSkillID, "references/evidence.md")
	if err != nil || !strings.Contains(sharedBody, "Evidence v1") || sharedDigest != domid.ContentDigestString(sharedBody) {
		t.Fatalf("shared read mismatch: %q %s %v", sharedBody, sharedDigest, err)
	}
	if !strings.Contains(view.CataloguePrompt(), "Bootstrap v1") || !strings.Contains(view.CataloguePrompt(), "`proj-guide`") {
		t.Fatalf("unexpected catalogue: %s", view.CataloguePrompt())
	}
}

func TestOfficialAndBundleDigestDetectSharedAndBootstrapChanges(t *testing.T) {
	r1, err := New(testBuiltinFS("# Boot v1\n", "# Shared v1\n", "Debug."))
	if err != nil {
		t.Fatal(err)
	}
	rShared, err := New(testBuiltinFS("# Boot v1\n", "# Shared v2\n", "Debug."))
	if err != nil {
		t.Fatal(err)
	}
	rBoot, err := New(testBuiltinFS("# Boot v2\n", "# Shared v1\n", "Debug."))
	if err != nil {
		t.Fatal(err)
	}
	if r1.OfficialDigest("debugging") == rShared.OfficialDigest("debugging") {
		t.Fatal("shared reference change did not change OfficialDigest")
	}
	if r1.OfficialDigest("debugging") == rBoot.OfficialDigest("debugging") {
		t.Fatal("BOOTSTRAP.md change did not change OfficialDigest")
	}
	b1, err := r1.Snapshot("").BuildBundle([]string{"debugging"})
	if err != nil {
		t.Fatal(err)
	}
	bShared, err := rShared.Snapshot("").BuildBundle([]string{"debugging"})
	if err != nil {
		t.Fatal(err)
	}
	bBoot, err := rBoot.Snapshot("").BuildBundle([]string{"debugging"})
	if err != nil {
		t.Fatal(err)
	}
	if b1.Bundle.BundleDigest == bShared.Bundle.BundleDigest || b1.Bundle.BundleDigest == bBoot.Bundle.BundleDigest {
		t.Fatalf("bundle digests did not react to shared/bootstrap changes: %s %s %s", b1.Bundle.BundleDigest, bShared.Bundle.BundleDigest, bBoot.Bundle.BundleDigest)
	}
}

func TestNewBoundViewFailsClosedOnCorruption(t *testing.T) {
	reg, err := New(testBuiltinFS("# Boot\n", "# Shared\n", "Debug body."))
	if err != nil {
		t.Fatal(err)
	}
	base, err := reg.Snapshot("").BuildBundle([]string{"debugging"})
	if err != nil {
		t.Fatal(err)
	}

	// Corrupt one blob.
	corrupt := base
	corrupt.Blobs = map[string]string{}
	for k, v := range base.Blobs {
		corrupt.Blobs[k] = v + "TAMPERED"
	}
	if _, err := NewBoundView(corrupt); !errors.Is(err, ErrBundleCorrupted) {
		t.Fatalf("corrupted blob err = %v, want ErrBundleCorrupted", err)
	}

	// Delete one blob.
	missing := base
	missing.Blobs = map[string]string{}
	if _, err := NewBoundView(missing); !errors.Is(err, ErrBundleCorrupted) {
		t.Fatalf("missing blob err = %v, want ErrBundleCorrupted", err)
	}

	// Empty selection yields valid empty bundle.
	empty, err := reg.Snapshot("").BuildBundle([]string{})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := NewBoundView(empty)
	if err != nil {
		t.Fatal(err)
	}
	if len(ev.EnabledIDs()) != 0 || ev.CataloguePrompt() != "" {
		t.Fatalf("empty bundle unexpectedly exposed skills: %v %q", ev.EnabledIDs(), ev.CataloguePrompt())
	}
	if _, _, _, err := ev.Read(SharedSkillID, "references/evidence.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty bundle allowed _shared read: %v", err)
	}

	// Swapped resource inside a project skill_versions record must fail closed.
	projRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	projFile := filepath.Join(projRoot, ".agents", "skills", "swap-me", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(projFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projFile, []byte("---\nname: swap-me\ndescription: Swap test.\n---\nLegit.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	projBundle, err := reg.Snapshot(projRoot).BuildBundle([]string{})
	if err != nil {
		t.Fatal(err)
	}
	altBody := "---\nname: swap-me\ndescription: Swap test.\n---\nSWAPPED.\n"
	altDigest := domid.ContentDigestString(altBody)
	projBundle.Blobs[altDigest] = altBody
	ver := projBundle.Versions["swap-me"]
	ver.Resources = map[string]string{"SKILL.md": altDigest}
	projBundle.Versions["swap-me"] = ver
	if _, err := NewBoundView(projBundle); !errors.Is(err, ErrBundleCorrupted) {
		t.Fatalf("swapped project resource err = %v, want ErrBundleCorrupted", err)
	}
}
