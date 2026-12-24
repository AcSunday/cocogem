package learningfs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

func TestRoundTripRedactionScopeMoveAndUnknownStats(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := domlearn.Entry{
		ID:              "h-test-1",
		Type:            domlearn.TypeHabit,
		Scope:           domlearn.ScopeGlobal,
		Title:           "导出 CSV 检查 BOM，key=sk-proj-abcdefghijklmnopqrstuvwxyz123456",
		Body:            "避免乱码 Bearer eyJhbGciOiJIUzI1NiJ9.abcdef123456.signature789012",
		Status:          domlearn.StatusActive,
		Activation:      domlearn.ActivationAlwaysOn,
		Pinned:          true,
		Origin:          domlearn.OriginExplicitChat,
		SourceThreadID:  "th-1",
		SourceMessageID: "msg-1",
		StatsKnown:      false,
		Hints:           []string{"csv", "utf8", "bom"},
	}
	sf, err := s.SaveEntry(e)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(sf.AbsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-proj-") || strings.Contains(string(raw), "eyJhbGciOi") {
		t.Fatalf("secret leaked into markdown file:\n%s", string(raw))
	}

	got, rel, err := s.LoadEntry("h-test-1")
	if err != nil {
		t.Fatal(err)
	}
	if rel != "habits/global/h-test-1.md" || !got.Pinned || got.SourceMessageID != "msg-1" {
		t.Fatalf("unexpected loaded entry: rel=%q entry=%+v", rel, got)
	}
	if got.StatsKnown || got.PresentedCount != nil || got.AppliedCount != nil {
		t.Fatalf("expected unknown stats to remain nil/false, got %+v", got)
	}

	// Move scope to project and verify old global file is removed.
	got.Scope = domlearn.ScopeProject
	got.WorkspaceID = "ws-alpha"
	if _, err := s.SaveEntry(got); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.DataDir(), "habits", "global", "h-test-1.md")); !os.IsNotExist(err) {
		t.Fatalf("expected old global file removed after scope move, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(s.DataDir(), "habits", "projects", "ws-alpha", "h-test-1.md")); err != nil {
		t.Fatalf("expected new project file present, err=%v", err)
	}

	// Delete workspace removes project files cleanly.
	if err := s.DeleteWorkspace("ws-alpha"); err != nil {
		t.Fatal(err)
	}
	if s.EntryExists("h-test-1") {
		t.Fatal("expected project entry removed after DeleteWorkspace")
	}
}

func TestCorruptFileIsolationAndIndex200LineCap(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Write a broken file alongside valid entries.
	badPath := filepath.Join(s.DataDir(), "habits", "global", "broken.md")
	if err := os.WriteFile(badPath, []byte("not valid frontmatter\n---\nbroken"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 230; i++ {
		e := domlearn.Entry{
			ID:     fmt.Sprintf("h-%03d", i),
			Type:   domlearn.TypeHabit,
			Scope:  domlearn.ScopeGlobal,
			Title:  fmt.Sprintf("习惯条目 %03d", i),
			Status: domlearn.StatusActive,
			Origin: domlearn.OriginManual,
		}
		e.InitStats()
		if _, err := s.SaveEntry(e); err != nil {
			t.Fatal(err)
		}
	}

	files, diags, err := s.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(diags) != 1 || !strings.Contains(diags[0].Path, "broken.md") {
		t.Fatalf("expected exactly 1 corrupt file diagnostic, got %+v", diags)
	}
	validCount := 0
	for _, f := range files {
		if f.Err == "" {
			validCount++
		}
	}
	if validCount != 230 {
		t.Fatalf("expected 230 valid entries despite broken file, got %d", validCount)
	}

	idxRaw, err := os.ReadFile(filepath.Join(s.DataDir(), "habits", "HABITS.md"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(idxRaw), "\n"), "\n")
	if len(lines) > domlearn.MaxIndexLines {
		t.Fatalf("HABITS.md exceeded %d lines: got %d", domlearn.MaxIndexLines, len(lines))
	}
}
