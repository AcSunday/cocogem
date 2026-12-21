package skill

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	builtinassets "github.com/AcSunday/cocogem/skills"
)

func mustBuiltinRegistry(t *testing.T) *Registry {
	t.Helper()
	reg, err := New(builtinassets.BuiltinFS)
	if err != nil {
		t.Fatalf("load builtin registry: %v", err)
	}
	return reg
}

func bundledFiles(t *testing.T) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	if err := fs.WalkDir(builtinassets.BuiltinFS, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(builtinassets.BuiltinFS, name)
		files[name] = &fstest.MapFile{Data: data}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func TestNewAndFlexibleLibrarySize(t *testing.T) {
	t.Parallel()
	const valid = "Use when a bounded scope is needed. Not for unbounded work. Output: the evidence."
	minimal := fstest.MapFS{
		"BOOTSTRAP.md": &fstest.MapFile{Data: []byte("# Skills\n")},
		"one/SKILL.md": &fstest.MapFile{Data: []byte("---\nname: one\ndescription: " + valid + "\n---\nBody\n")},
		"two/SKILL.md": &fstest.MapFile{Data: []byte("---\nname: two\ndescription: " + valid + "\n---\nBody\n")},
	}
	reg, err := New(minimal)
	if err != nil {
		t.Fatalf("flexible built-in count should be accepted: %v", err)
	}
	if len(reg.List()) != 2 {
		t.Fatalf("skills = %d, want 2", len(reg.List()))
	}

	for _, tt := range []struct {
		name string
		edit func(fstest.MapFS)
	}{
		{name: "missing bootstrap", edit: func(files fstest.MapFS) { delete(files, "BOOTSTRAP.md") }},
		{name: "missing entrypoint", edit: func(files fstest.MapFS) { delete(files, "task-handoff/SKILL.md") }},
		{name: "executable resource", edit: func(files fstest.MapFS) {
			files["task-handoff/scripts/send.sh"] = &fstest.MapFile{Data: []byte("echo send")}
		}},
		{name: "invalid skill ID", edit: func(files fstest.MapFS) {
			files["INVALID/SKILL.md"] = &fstest.MapFile{Data: []byte("---\nname: INVALID\ndescription: Invalid\n---\nBody")}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := bundledFiles(t)
			tt.edit(files)
			if _, err := New(files); err == nil {
				t.Fatal("invalid library was accepted")
			}
		})
	}
}

func TestBuiltinFSExcludesStrayFilesAndIndexesAllSharedRefs(t *testing.T) {
	t.Parallel()
	files := bundledFiles(t)
	for path := range files {
		if strings.HasSuffix(path, ".DS_Store") || strings.HasSuffix(path, ".go") {
			t.Fatalf("unexpected non-markdown file in BuiltinFS: %s", path)
		}
	}
	reg := mustBuiltinRegistry(t)
	for _, ref := range reg.SharedReferences() {
		name := strings.TrimPrefix(ref, "references/")
		if !strings.Contains(reg.bootstrap, name) {
			t.Fatalf("BOOTSTRAP.md does not index shared reference %s", name)
		}
	}
}

func TestParseInfo(t *testing.T) {
	t.Parallel()
	const valid = "Use when a bounded scope is needed. Not for unbounded work. Output: the evidence."
	info, err := parseInfo("test-skill", "---\nname: test-skill\ndescription: "+valid+"\ncategory: engineering\n---\nRead the evidence.\n")
	if err != nil || info.ID != "test-skill" || info.Name != "test-skill" || info.Description != valid || info.Category != "engineering" {
		t.Fatalf("parse metadata = %+v, %v", info, err)
	}
	folded, err := parseInfo("test-skill", "---\nname: test-skill\ndescription: >\n  Use when a bounded scope is needed.\n  Not for unbounded work.\n  Output: the evidence.\n---\nRead the evidence.\n")
	if err != nil || folded.Description != valid {
		t.Fatalf("folded description = %q, %v", folded.Description, err)
	}
	longBody := "---\nname: test-skill\ndescription: " + valid + "\n---\n" + strings.Repeat("line\n", 120)
	if _, err := parseInfo("test-skill", longBody); err != nil {
		t.Fatalf("120-line skill body should be accepted: %v", err)
	}
	for _, tt := range []struct {
		name    string
		content string
	}{
		{name: "no frontmatter", content: "Read the evidence."},
		{name: "no instructions", content: "---\nname: test-skill\ndescription: " + valid + "\n---\n"},
		{name: "wrong name", content: "---\nname: other-skill\ndescription: " + valid + "\n---\nBody"},
		{name: "missing description", content: "---\nname: test-skill\n---\nBody"},
		{name: "duplicate field", content: "---\nname: test-skill\nname: test-skill\ndescription: " + valid + "\n---\nBody"},
		{name: "unknown field", content: "---\nname: test-skill\ndescription: " + valid + "\ncommands: true\n---\nBody"},
		{name: "missing use-when", content: "---\nname: test-skill\ndescription: Not for work. Output: evidence.\n---\nBody"},
		{name: "description too long", content: "---\nname: test-skill\ndescription: Use when " + strings.Repeat("x", 240) + " Not for y Output: z\n---\nBody"},
		{name: "body too long", content: "---\nname: test-skill\ndescription: " + valid + "\n---\n" + strings.Repeat("x", maxBodyBytes+1)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := parseInfo("test-skill", tt.content); err == nil {
				t.Fatal("invalid skill metadata was accepted")
			}
		})
	}
}

func TestListReadCatalogueSnapshotHash(t *testing.T) {
	t.Parallel()
	reg := mustBuiltinRegistry(t)
	infos := reg.List()
	if len(infos) == 0 {
		t.Fatal("built-in skill library must not be empty")
	}
	ids := make([]string, 0, len(infos))
	seen := map[string]bool{}
	for _, info := range infos {
		if !validID(info.ID) || seen[info.ID] {
			t.Fatalf("invalid or duplicate skill ID: %+v", info)
		}
		seen[info.ID] = true
		ids = append(ids, info.ID)
		if info.Name != info.ID || info.Description == "" || len(info.Version) != 64 {
			t.Fatalf("incomplete skill metadata: %+v", info)
		}
	}
	if !slices.IsSorted(ids) {
		t.Fatalf("skill IDs are not sorted: %v", ids)
	}
	for _, core := range []string{"task-handoff", "independent-review"} {
		if !seen[core] {
			t.Fatalf("missing core skill %q in %v", core, ids)
		}
	}
	infos[0].Name = "mutated"
	if reg.List()[0].Name == "mutated" {
		t.Fatal("List exposed shared slice")
	}

	implicit, err := reg.Read("task-handoff", "")
	if err != nil {
		t.Fatal(err)
	}
	explicit, err := reg.Read("task-handoff", "SKILL.md")
	if err != nil || implicit != explicit || !strings.Contains(explicit, "handoff_task") {
		t.Fatalf("entrypoint read = %q, %v", explicit, err)
	}
	ref, err := reg.Read("task-handoff", "references/contract.md")
	if err != nil || !strings.Contains(ref, "target_agent_id") || !strings.Contains(ref, "continuation_id") {
		t.Fatalf("reference read = %q, %v", ref, err)
	}
	for _, tt := range []struct {
		id, resource string
	}{
		{"unknown", "SKILL.md"},
		{"../task-handoff", "SKILL.md"},
		{"task-handoff", "../BOOTSTRAP.md"},
		{"task-handoff", "../independent-review/SKILL.md"},
		{"task-handoff", "/etc/passwd"},
		{"task-handoff", `references\contract.md`},
		{"task-handoff", "references/../SKILL.md"},
		{"task-handoff", "references/missing.md"},
	} {
		if content, err := reg.Read(tt.id, tt.resource); content != "" || !errors.Is(err, ErrNotFound) {
			t.Fatalf("Read(%q, %q) = %q, %v", tt.id, tt.resource, content, err)
		}
	}

	catalogue, err := reg.Catalogue(nil)
	if err != nil {
		t.Fatal(err)
	}
	maxCatalogueRunes := len([]rune(reg.bootstrap)) + len(infos)*(maxDescription+128)
	if len([]rune(catalogue)) > maxCatalogueRunes {
		t.Fatalf("catalogue is %d characters, over proportional budget %d", len([]rune(catalogue)), maxCatalogueRunes)
	}
	if strings.Contains(catalogue, explicit) {
		t.Fatal("catalogue eagerly included skill body")
	}
	if disabled, err := reg.Catalogue([]string{}); err != nil || disabled != "" {
		t.Fatalf("disabled catalogue = %q, %v", disabled, err)
	}
	if _, err := reg.Resolve([]string{SharedSkillID}); err == nil {
		t.Fatal("_shared was accepted as enableable by Resolve")
	}
	if sharedCat, err := reg.Catalogue([]string{SharedSkillID}); err != nil || sharedCat != "" {
		t.Fatalf("tolerant Catalogue(_shared) = %q, %v, want empty without error", sharedCat, err)
	}

	allHash, err := reg.SnapshotHash(nil)
	if err != nil || len(allHash) != 64 {
		t.Fatalf("snapshot hash = %q, %v", allHash, err)
	}
	a, _ := reg.SnapshotHash([]string{"task-handoff", "independent-review"})
	b, _ := reg.SnapshotHash([]string{"independent-review", "task-handoff", "task-handoff"})
	if a != b {
		t.Fatal("ordering or duplicates changed snapshot hash")
	}
	for _, resource := range []string{"task-handoff/SKILL.md", "task-handoff/references/contract.md", "BOOTSTRAP.md", "_shared/references/delivery-summary.md"} {
		files := bundledFiles(t)
		files[resource].Data = append(files[resource].Data, []byte("\nExtra.\n")...)
		changed, err := New(files)
		if err != nil {
			t.Fatal(err)
		}
		got, err := changed.SnapshotHash(nil)
		if err != nil || got == allHash {
			t.Fatalf("editing %s did not change snapshot hash", resource)
		}
	}
}

func TestSharedInstructionsUseRuntimeMembersAndValidLinks(t *testing.T) {
	t.Parallel()
	files := bundledFiles(t)
	for name, file := range files {
		content := strings.ToLower(string(file.Data))
		for _, binding := range []string{"claude", "codex", "agy", "opencode", "antigravity", "gemini", "布偶猫", "缅因猫", "橘猫", "奶牛猫", "三花猫"} {
			if strings.Contains(content, binding) {
				t.Errorf("%s contains fixed member or CLI binding %q", name, binding)
			}
		}
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		text := string(file.Data)
		for idx := 0; idx < len(text); {
			open := strings.Index(text[idx:], "](")
			if open < 0 {
				break
			}
			start := idx + open + 2
			end := strings.Index(text[start:], ")")
			if end < 0 {
				break
			}
			link := strings.TrimSpace(text[start : start+end])
			idx = start + end + 1
			if link == "" || strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "https://") || strings.HasPrefix(link, "#") {
				continue
			}
			if hash := strings.Index(link, "#"); hash >= 0 {
				link = link[:hash]
			}
			target := filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(name), link)))
			if _, ok := files[target]; !ok {
				t.Errorf("%s has dead markdown link %q (resolved to %q)", name, link, target)
			}
		}
	}
}

func TestThreeTierMergeCachingAndSymlinkRejection(t *testing.T) {
	t.Parallel()
	userDir := t.TempDir()
	projRoot := t.TempDir()
	projDir := filepath.Join(projRoot, ".agents", "skills")
	if err := os.MkdirAll(projDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeSkill := func(base, id, desc, body string) {
		t.Helper()
		folder := filepath.Join(base, id)
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		content := "---\nname: " + id + "\ndescription: " + desc + "\n---\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// User layer defines user-only, shared-custom, and tries to shadow built-in tdd.
	writeSkill(userDir, "user-only", "用户级约定", "user body")
	writeSkill(userDir, "shared-custom", "用户级自定义", "from user")
	writeSkill(userDir, "tdd", "shadow built-in", "bad")
	// Project layer overrides shared-custom and tries to shadow built-in tdd.
	writeSkill(projDir, "shared-custom", "项目级自定义", "from project")
	writeSkill(projDir, "tdd", "shadow built-in", "bad project")

	reg, err := New(builtinassets.BuiltinFS, WithUserDir(userDir))
	if err != nil {
		t.Fatal(err)
	}
	snap := reg.Snapshot(projRoot)
	body, err := snap.Read("shared-custom", "SKILL.md")
	if err != nil || !strings.Contains(body, "from project") {
		t.Fatalf("project skill should override user skill, got %q, %v", body, err)
	}
	userBody, err := snap.Read("user-only", "SKILL.md")
	if err != nil || !strings.Contains(userBody, "user body") {
		t.Fatalf("user skill missing: %q, %v", userBody, err)
	}
	builtinTDD, err := snap.Read("tdd", "SKILL.md")
	if err != nil || strings.Contains(builtinTDD, "bad") {
		t.Fatalf("built-in tdd was shadowed: %q, %v", builtinTDD, err)
	}
	hashBefore, err := snap.SnapshotHash(nil)
	if err != nil {
		t.Fatal(err)
	}
	// Mutate disk after Snapshot: the frozen snapshot stays stable for the run.
	writeSkill(projDir, "shared-custom", "更新后", "updated on disk")
	hashCached, err := snap.SnapshotHash(nil)
	if err != nil || hashCached != hashBefore {
		t.Fatal("frozen snapshot drifted after on-disk edit")
	}
	hashFresh, err := reg.SnapshotHashFor(projRoot, nil)
	if err != nil || hashFresh == hashBefore {
		t.Fatal("fresh snapshot did not detect on-disk edit")
	}

	// Symlinked .agents degrades cleanly to built-ins.
	outside := t.TempDir()
	writeSkill(filepath.Join(outside, "skills"), "escape", "escaped", "secret")
	badRoot := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(badRoot, ".agents")); err == nil {
		if _, _, err := reg.projectSkills(badRoot); err == nil {
			t.Fatal("symlinked .agents should fail projectSkills")
		}
		plainReg := mustBuiltinRegistry(t)
		builtInHash, _ := plainReg.SnapshotHash(nil)
		gotHash, err := plainReg.SnapshotHashFor(badRoot, nil)
		if err != nil || gotHash != builtInHash {
			t.Fatalf("symlinked .agents leaked or errored: %q vs %q, err=%v", gotHash, builtInHash, err)
		}
	}
}

func TestResolveAndTolerantReadPaths(t *testing.T) {
	t.Parallel()
	reg := mustBuiltinRegistry(t)
	allIDs := make([]string, 0, len(reg.List()))
	for _, info := range reg.List() {
		allIDs = append(allIDs, info.ID)
	}

	// 1. Resolve(nil) returns all built-in IDs in catalogue order.
	gotAll, err := reg.Resolve(nil)
	if err != nil || !slices.Equal(gotAll, allIDs) {
		t.Fatalf("Resolve(nil) = %v, %v; want %v", gotAll, err, allIDs)
	}

	// 2. Resolve([]) returns non-nil []; Resolve deduplicates and sorts by catalogue order.
	gotEmpty, err := reg.Resolve([]string{})
	if err != nil || gotEmpty == nil || len(gotEmpty) != 0 {
		t.Fatalf("Resolve([]) = %#v, %v; want non-nil empty slice", gotEmpty, err)
	}
	gotSubset, err := reg.Resolve([]string{"tdd", "debugging", "tdd"})
	if err != nil || !slices.Equal(gotSubset, []string{"debugging", "tdd"}) {
		t.Fatalf("Resolve([tdd debugging tdd]) = %v, %v; want [debugging tdd]", gotSubset, err)
	}

	// 3. Resolve rejects _shared, unknown IDs, and project skill IDs.
	for _, bad := range [][]string{{SharedSkillID}, {"nope"}, {"debugging", "nope"}, {"proj-custom"}} {
		if got, err := reg.Resolve(bad); err == nil {
			t.Fatalf("Resolve(%v) = %v, want error", bad, got)
		}
	}

	// ResolveTolerant ignores unknown/removed IDs without error and preserves non-nil empty.
	if got := reg.ResolveTolerant([]string{"tdd", "removed-skill", "debugging", SharedSkillID}); !slices.Equal(got, []string{"debugging", "tdd"}) {
		t.Fatalf("ResolveTolerant = %v, want [debugging tdd]", got)
	}
	if got := reg.ResolveTolerant([]string{"removed-skill"}); got == nil || len(got) != 0 {
		t.Fatalf("ResolveTolerant([removed-skill]) = %#v, want non-nil empty slice", got)
	}

	// 4 & 5. Project skills are always enabled regardless of global selection, and
	// a project directory matching a disabled built-in never revives that built-in (I3/I5).
	projRoot := t.TempDir()
	projDir := filepath.Join(projRoot, ".agents", "skills")
	writeProjectSkill := func(id, desc, body string) {
		t.Helper()
		folder := filepath.Join(projDir, id)
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		content := "---\nname: " + id + "\ndescription: " + desc + "\n---\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeProjectSkill("proj-custom", "Project local workflow.", "Project instructions")
	writeProjectSkill("tdd", "Attempt to shadow disabled built-in.", "Shadow instructions")

	cat, err := reg.CatalogueFor(projRoot, []string{"debugging"})
	if err != nil {
		t.Fatalf("CatalogueFor(projRoot, [debugging]) err = %v", err)
	}
	if !strings.Contains(cat, "`debugging`") || !strings.Contains(cat, "`proj-custom`") {
		t.Fatalf("CatalogueFor missing debugging or proj-custom:\n%s", cat)
	}
	if strings.Contains(cat, "`tdd`") {
		t.Fatalf("disabled built-in tdd leaked into catalogue:\n%s", cat)
	}

	enabled, err := reg.Snapshot(projRoot).Enabled([]string{})
	if err != nil {
		t.Fatalf("Snapshot.Enabled([]) err = %v", err)
	}
	if len(enabled) != 1 || enabled[0].ID != "proj-custom" || !enabled[0].Project {
		t.Fatalf("Snapshot.Enabled([]) = %+v, want only proj-custom", enabled)
	}

	// 6. Read-path SnapshotHashFor tolerates unknown IDs and matches the cleaned selection.
	hashWithUnknown, err := reg.SnapshotHashFor(projRoot, []string{"debugging", "removed-builtin", SharedSkillID})
	if err != nil {
		t.Fatalf("SnapshotHashFor with unknown ID errored: %v", err)
	}
	hashClean, err := reg.SnapshotHashFor(projRoot, []string{"debugging"})
	if err != nil {
		t.Fatalf("SnapshotHashFor clean errored: %v", err)
	}
	if hashWithUnknown != hashClean {
		t.Fatalf("SnapshotHashFor mismatch: withUnknown=%q clean=%q", hashWithUnknown, hashClean)
	}

	// Legacy allowlist semantics: non-nil selection excludes unselected project skills.
	legacyEnabled := reg.Snapshot(projRoot).LegacyEnabled([]string{"debugging"})
	if len(legacyEnabled) != 1 || legacyEnabled[0].ID != "debugging" {
		t.Fatalf("LegacyEnabled([debugging]) = %+v, want only debugging", legacyEnabled)
	}
	legacyBuiltinOnlyHash := reg.LegacySnapshotHashFor(projRoot, []string{"debugging"})
	builtinOnlyHash, err := reg.SnapshotHash([]string{"debugging"})
	if err != nil || legacyBuiltinOnlyHash != builtinOnlyHash {
		t.Fatalf("LegacySnapshotHashFor([debugging]) = %q, want builtin-only hash %q (err=%v)", legacyBuiltinOnlyHash, builtinOnlyHash, err)
	}
	if legacyBuiltinOnlyHash == hashClean {
		t.Fatal("legacy allowlist hash unexpectedly included unselected project skill")
	}

	// CatalogueInfos renders strictly the pre-verified subset without re-adding extras.
	exactCat := reg.Snapshot(projRoot).CatalogueInfos([]Info{legacyEnabled[0]})
	if !strings.Contains(exactCat, "`debugging`") || strings.Contains(exactCat, "`proj-custom`") {
		t.Fatalf("CatalogueInfos leaked unselected project skill:\n%s", exactCat)
	}

	// P2-1: when all built-ins are disabled ([]), editing _shared still invalidates
	// the modern snapshot hash if a project skill is enabled (since _shared stays readable).
	extraOnlyBefore, err := reg.SnapshotHashFor(projRoot, []string{})
	if err != nil {
		t.Fatal(err)
	}
	editedFiles := bundledFiles(t)
	editedFiles["_shared/references/delivery-summary.md"].Data = append(
		editedFiles["_shared/references/delivery-summary.md"].Data,
		[]byte("\nUpdated shared guidance.\n")...,
	)
	editedReg, err := New(editedFiles)
	if err != nil {
		t.Fatal(err)
	}
	extraOnlyAfter, err := editedReg.SnapshotHashFor(projRoot, []string{})
	if err != nil {
		t.Fatal(err)
	}
	if extraOnlyAfter == extraOnlyBefore {
		t.Fatal("editing _shared did not change SnapshotHashFor when built-ins were disabled and project skill was enabled")
	}
}
