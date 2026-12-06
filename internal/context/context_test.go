package context_test

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	appctx "github.com/AcSunday/cocogem/internal/context"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func testScope() domtask.EligibleScope {
	return domtask.EligibleScope{
		WorkspaceID:          "ws",
		TaskID:               "task",
		TaskRevision:         20,
		CollaborationScopeID: "scope",
		Entries: []domtask.ContextEntry{
			{Ref: "task@20", Kind: "task", Digest: domid.ContentDigestString("当前约束：不得新增 Redis"), Required: true, Content: "当前约束：不得新增 Redis"},
			{Ref: "source@1", Kind: "source", Digest: "source-digest"},
			{Ref: "task@1", Kind: "task", Digest: domid.ContentDigestString("旧约束：可以使用 Redis"), Content: "旧约束：可以使用 Redis"},
		},
	}
}

func TestBuildKeepsCurrentRequirementsAndExactOriginalEntry(t *testing.T) {
	manifest, err := appctx.BuildManifest(testScope(), domtask.ContextBudget{HostInput: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(manifest.Brief, "不得新增 Redis") || strings.Contains(manifest.Brief, "可以使用 Redis") {
		t.Fatalf("brief revived a replaced constraint: %s", manifest.Brief)
	}
	if !strings.Contains(manifest.Brief, "source@1") || manifest.RenderedDigest == manifest.ScopeDigest || manifest.WorkDigest == manifest.RenderedDigest {
		t.Fatalf("manifest digests or exact entry are invalid: %+v", manifest)
	}
	if manifest.Items[0].Mode == "inline" && !manifest.Items[0].Required {
		t.Fatal("optional old material displaced required state")
	}
}

func TestMinimumStateAndKnownWindowFailClosed(t *testing.T) {
	tooSmall := testScope()
	tooSmall.Entries[0].Content = strings.Repeat("必须完整保留", 100)
	tooSmall.Entries[0].Digest = domid.ContentDigestString(tooSmall.Entries[0].Content)
	if _, err := appctx.BuildManifest(tooSmall, domtask.ContextBudget{HostInput: 20}); !appctx.IsCode(err, "context_budget_exhausted") {
		t.Fatalf("required state was silently truncated: %v", err)
	}
	if _, err := appctx.BuildManifest(testScope(), domtask.ContextBudget{HostInput: 1000, KnownModelWindow: 1100, OutputReserve: 200}); !appctx.IsCode(err, "context_budget_exhausted") {
		t.Fatalf("known native window was ignored: %v", err)
	}
}

func TestReadManifestPageBindsRawBytesDigestAndReceipts(t *testing.T) {
	manifest, err := appctx.BuildManifest(testScope(), domtask.ContextBudget{})
	if err != nil {
		t.Fatal(err)
	}
	manifest.ID = "manifest"
	content := "0123456789abcdef"
	digest := domid.ContentDigestString(content)
	for index := range manifest.Items {
		if manifest.Items[index].Ref == "source@1" {
			manifest.Items[index].Digest = digest
		}
	}
	page, receipt, err := appctx.ReadManifestPage(manifest, "source@1", content, digest, "", 8)
	if err != nil {
		t.Fatal(err)
	}
	if page.Content != "01234567" || !page.HasMore || receipt.Bytes != 8 || receipt.Complete {
		t.Fatalf("page/receipt = %+v / %+v", page, receipt)
	}
	if _, _, err := appctx.ReadManifestPage(manifest, "source@1", "changed", digest, "", 8); !appctx.IsCode(err, "disclosure_denied") {
		t.Fatalf("changed original was accepted: %v", err)
	}
	if _, _, err := appctx.ReadManifestPage(manifest, "task@1", "旧约束：可以使用 Redis", domid.ContentDigestString("旧约束：可以使用 Redis"), "", 8); !appctx.IsCode(err, "disclosure_denied") {
		t.Fatalf("excluded old content became readable: %v", err)
	}
}

func TestManifestReuseKeyAndMeasurementsBindExactPolicyScopeAndBytes(t *testing.T) {
	first, err := appctx.BuildManifest(testScope(), domtask.ContextBudget{HostInput: 1000})
	if err != nil {
		t.Fatal(err)
	}
	replay, err := appctx.BuildManifest(testScope(), domtask.ContextBudget{HostInput: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if first.ReuseKey == "" || first.ReuseKey != replay.ReuseKey {
		t.Fatalf("identical policy/scope/content did not produce a stable reuse key: %+v %+v", first, replay)
	}
	if first.HostInputBytes != len([]byte(first.Brief)) || first.HostInputEstimate <= 0 || first.InlineItems != 1 || first.ReferenceItems != 2 || first.InlineItems+first.ReferenceItems != len(first.Items) {
		t.Fatalf("manifest measurements are inaccurate: %+v", first)
	}
	changedSource := testScope()
	changedSource.Entries[1].Digest = "new-source-digest"
	changed, err := appctx.BuildManifest(changedSource, domtask.ContextBudget{HostInput: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if changed.ReuseKey == first.ReuseKey || changed.ScopeDigest == first.ScopeDigest {
		t.Fatal("source snapshot change reused the previous context key")
	}
}

// TestStructuredInlineItemPreservesBracketNewlinesAndQuestions proves the two
// legacy context_delta bugs are permanently eliminated:
// 1. Inline content containing "\n[" is never corrupted by Brief string splitting.
// 2. WorkSnapshot includes Questions in both CompileTaskManifest and ResolveItem.
func TestStructuredInlineItemPreservesBracketNewlinesAndQuestions(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := domid.Now()
	ws := domws.Workspace{ID: "ws-1", Name: "ws", Revision: 1}
	th := domconv.Thread{ID: "th-1", WorkspaceID: ws.ID, ContinuityScopeID: "scope-1", Revision: 1, UpdatedAt: now}
	task := domtask.Task{
		ID: "task-1", WorkspaceID: ws.ID, ThreadID: th.ID, ContinuityScopeID: th.ContinuityScopeID,
		Title: "bracket test", CurrentRevision: 1, OwnerMemberID: "m1", RootTaskID: "task-1",
		BudgetAccountID: "b1", CollaborationScopeID: "collab-1", Status: "ready",
		EvaluationGeneration: 1, EvaluationStatus: "incomplete", CreatedAt: now, UpdatedAt: now,
	}
	// Goal intentionally contains "\n[" which broke the old manifest.Brief splitter.
	rev := domtask.TaskRevision{
		TaskID: task.ID, Revision: 1,
		Goal:   "line1\n[fake section header]\nline2",
		Digest: "rev-digest", CreatedAt: now,
	}
	question := domtask.Question{
		ID: "q-1", TaskID: task.ID, TaskRevision: 1, BlockingScope: "task",
		Body: "confirm migration\n[bracket inside question]", Status: "open", CreatedAt: now,
	}
	source := domconv.Source{
		ID: "src-1", WorkspaceID: ws.ID, ThreadID: th.ID, RunID: "run-1",
		Kind: "file", Content: "exact source payload\n[not a header]", Visibility: "task_chain",
	}
	run := domexec.Run{
		ID: "run-1", WorkspaceID: ws.ID, ThreadID: th.ID, TaskID: task.ID, TaskRevision: 1,
		Status: "running", CreatedAt: now,
	}

	var manifest domtask.ContextManifest
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertTask(task); err != nil {
			return err
		}
		if err := tx.InsertTaskRevision(rev); err != nil {
			return err
		}
		if err := tx.SaveQuestion(question); err != nil {
			return err
		}
		if err := tx.InsertRun(run, "idem-1", "hash-1"); err != nil {
			return err
		}
		if err := tx.SaveSource(source); err != nil {
			return err
		}
		var compileErr error
		manifest, compileErr = appctx.CompileTaskManifest(tx, task.ID, 1, 64000, now)
		if compileErr != nil {
			return compileErr
		}
		run.ContextRef = manifest.ID
		return tx.SaveRun(run)
	}); err != nil {
		t.Fatal(err)
	}

	// Verify both inline items AND ref-mode work snapshot resolve identically.
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		loaded, err := tx.ContextManifest(manifest.ID)
		if err != nil {
			return err
		}
		for _, item := range loaded.Items {
			got, err := appctx.ResolveItem(tx, loaded, task, item)
			if err != nil {
				t.Fatalf("ResolveItem(%s, mode=%s): %v", item.Ref, item.Mode, err)
			}
			if item.Kind == "task" && !strings.Contains(got, "[fake section header]") {
				t.Fatalf("inline task content corrupted: %s", got)
			}
			if item.Kind == "work" {
				if !strings.Contains(got, "confirm migration") {
					t.Fatalf("work snapshot missing question: %s", got)
				}
				// Also test ref-mode resolution of the same work item to prove
				// WorkSnapshot digest matches CompileTaskManifest identically!
				refItem := item
				refItem.Mode = "ref"
				refItem.Content = ""
				refGot, err := appctx.ResolveItem(tx, loaded, task, refItem)
				if err != nil {
					t.Fatalf("ref-mode ResolveItem(work) drifted from CompileTaskManifest: %v", err)
				}
				if refGot != got {
					t.Fatalf("inline vs ref work snapshot mismatch:\ninline=%s\nref=%s", got, refGot)
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Verify appended post-submission source via sqlite.SaveSource uses raw-bytes
	// SHA-256 matching ReadSourcePage!
	lateSource := domconv.Source{
		ID: "src-late", WorkspaceID: ws.ID, ThreadID: th.ID, RunID: run.ID,
		Kind: "file", Content: "late captured \"quoted\"\nbytes", Visibility: "task_chain",
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveSource(lateSource)
	}); err != nil {
		t.Fatal(err)
	}
	page, err := appctx.ReadSourcePage(t.Context(), db, run, lateSource, "", 1024)
	if err != nil {
		t.Fatalf("ReadSourcePage on post-submission source failed (digest mismatch?): %v", err)
	}
	if page.Content != lateSource.Content {
		t.Fatalf("ReadSourcePage content=%q want %q", page.Content, lateSource.Content)
	}
}

func TestContextImportsOnlyDomainAndStorage(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range parsed.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if !strings.HasPrefix(path, "github.com/AcSunday/cocogem/") {
				continue
			}
			allowed := strings.HasPrefix(path, "github.com/AcSunday/cocogem/internal/domain/") ||
				path == "github.com/AcSunday/cocogem/internal/storage/sqlite"
			if !allowed {
				t.Errorf("%s imports disallowed internal package %q (L3 context may import only domain/* and storage/sqlite)", file, path)
			}
		}
	}
}
