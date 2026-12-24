package skill

import (
	"fmt"
	"strings"
	"testing"

	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

func TestRenderGlobalHabitsOverlayRespectsCapAndPinPriority(t *testing.T) {
	habits := make([]domlearn.Entry, 0, 15)
	for i := 1; i <= 14; i++ {
		habits = append(habits, domlearn.Entry{
			ID:           fmt.Sprintf("h-%02d", i),
			Type:         domlearn.TypeHabit,
			Scope:        domlearn.ScopeGlobal,
			Title:        fmt.Sprintf("习惯 %02d", i),
			Status:       domlearn.StatusActive,
			Pinned:       i == 14,
			AppliedCount: domlearn.IntPtr(i),
			StatsKnown:   true,
			UpdatedAt:    fmt.Sprintf("2026-12-%02dT00:00:00Z", i),
		})
	}
	// Non-active entry must never be injected.
	habits = append(habits, domlearn.Entry{
		ID:     "h-pull",
		Type:   domlearn.TypeHabit,
		Scope:  domlearn.ScopeGlobal,
		Title:  "不应注入",
		Status: domlearn.StatusPullOnly,
		Pinned: true,
	})

	text, included := RenderGlobalHabitsOverlay(habits)
	if len(included) != domlearn.MaxGlobalHabits {
		t.Fatalf("expected cap %d, got %d", domlearn.MaxGlobalHabits, len(included))
	}
	if included[0].ID != "h-14" {
		t.Fatalf("expected pinned habit first, got %s", included[0].ID)
	}
	if strings.Contains(text, "不应注入") {
		t.Fatalf("pull_only habit leaked into overlay: %s", text)
	}
}

func TestRenderSkillHabitsOverlayAppendsWithoutMutatingOfficial(t *testing.T) {
	official := "# File Delivery\n\nDeliver real files."
	habits := make([]domlearn.Entry, 0, 8)
	for i := 1; i <= 7; i++ {
		habits = append(habits, domlearn.Entry{
			ID:        fmt.Sprintf("sh-%d", i),
			Type:      domlearn.TypeHabit,
			Scope:     domlearn.ScopeSkill,
			SkillID:   "file-delivery",
			Title:     fmt.Sprintf("交付习惯 %d", i),
			Status:    domlearn.StatusActive,
			UpdatedAt: fmt.Sprintf("2026-12-0%dT00:00:00Z", i),
		})
	}
	habits = append(habits, domlearn.Entry{
		ID:      "other-skill",
		Type:    domlearn.TypeHabit,
		Scope:   domlearn.ScopeSkill,
		SkillID: "debugging",
		Title:   "其他技能习惯",
		Status:  domlearn.StatusActive,
	})

	rendered, attached := RenderSkillHabitsOverlay("file-delivery", official, habits)
	if len(attached) != domlearn.MaxSkillHabits {
		t.Fatalf("expected skill habit cap %d, got %d", domlearn.MaxSkillHabits, len(attached))
	}
	if !strings.HasPrefix(rendered, official) {
		t.Fatal("official skill body must remain untouched at start of rendered output")
	}
	if strings.Contains(rendered, "其他技能习惯") {
		t.Fatal("unrelated skill habit leaked into file-delivery overlay")
	}
}
