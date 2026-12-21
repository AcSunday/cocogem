package context_test

import (
	"strings"
	"testing"

	appctx "github.com/AcSunday/cocogem/internal/context"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
)

func TestMemoryMaterialPreservesFullConstraintsAndBoundsOptional(t *testing.T) {
	hard := memory.Entry{ID: "hard", Revision: 2, Hard: true, Body: strings.Repeat("完整", 450)}
	hits := []memory.Entry{}
	for _, topic := range []string{"one", "one", "two", "three", "four"} {
		hits = append(hits, memory.Entry{ID: topic, Revision: 1, Topic: topic, Body: strings.Repeat("中文", 500), SourceMessageID: "not-for-member"})
	}
	block := appctx.MemoryMaterial([]memory.Entry{hard}, hits, 600)
	if !strings.Contains(block.Required, hard.Body) || len(block.Items) != 3 || id.EstimateTokens(block.Optional) > 600 || strings.Contains(block.Optional, "not-for-member") {
		t.Fatalf("%d items with %d tokens", len(block.Items), id.EstimateTokens(block.Optional))
	}
	tight := appctx.MemoryMaterial([]memory.Entry{hard}, hits, 1)
	if tight.Required != block.Required || tight.Optional != "" || len(tight.Items) != 0 {
		t.Fatal("required content was lost or optional content exceeded budget")
	}
	if appctx.MemoryMaterial(nil, nil, 600).Required != "" {
		t.Fatal("empty requests should not get an extra prompt")
	}
}
