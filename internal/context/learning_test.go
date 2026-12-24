package context

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

func TestFormatAutoFactsExcludesPullOnlyAndCaps(t *testing.T) {
	facts := []domlearn.Entry{
		{ID: "f-pull", Type: domlearn.TypeFact, Status: domlearn.StatusPullOnly, Title: "未转正草稿", Body: "不应该自动注入"},
		{ID: "f-1", Type: domlearn.TypeFact, Status: domlearn.StatusActive, Title: "项目用 pnpm", Body: "使用 pnpm test"},
		{ID: "f-2", Type: domlearn.TypeFact, Status: domlearn.StatusActive, Title: "接口返回 GBK", Body: "需要转码 UTF-8"},
		{ID: "f-3", Type: domlearn.TypeFact, Status: domlearn.StatusActive, Title: "端口 8741", Body: "默认监听 loopback"},
		{ID: "f-4", Type: domlearn.TypeFact, Status: domlearn.StatusActive, Title: "超帽条目", Body: "不应出现"},
	}
	text, presented := FormatAutoFacts(facts)
	if len(presented) != 3 {
		t.Fatalf("expected cap of 3 active facts, got %d", len(presented))
	}
	if strings.Contains(text, "未转正草稿") || strings.Contains(text, "超帽条目") {
		t.Fatalf("pull_only or capped fact leaked: %s", text)
	}
	if domid.EstimateTokens(text) > domlearn.MaxAutoFactTokens {
		t.Fatalf("auto facts exceeded token cap")
	}
}

func TestFormatSearchMemoryWireCapsCountAndTokens(t *testing.T) {
	var hits []domlearn.SearchHit
	for i := 0; i < 10; i++ {
		hits = append(hits, domlearn.SearchHit{
			Entry: domlearn.Entry{
				ID:     fmt.Sprintf("e-%d", i),
				Type:   domlearn.TypeFact,
				Scope:  domlearn.ScopeGlobal,
				Status: domlearn.StatusPullOnly,
				Title:  fmt.Sprintf("记忆 %d", i),
				Body:   strings.Repeat("非常长的中文记忆正文内容测试截断上限。", 100),
			},
			Score:   float64(10 - i),
			Matched: "fts",
		})
	}
	wire, presented := FormatSearchMemoryWire(hits)
	if len(presented) > domlearn.MaxSearchResults {
		t.Fatalf("search results exceeded %d: got %d", domlearn.MaxSearchResults, len(presented))
	}
	if domid.EstimateTokens(wire) > domlearn.MaxSearchTokens {
		t.Fatalf("search wire exceeded %d tokens: got %d", domlearn.MaxSearchTokens, domid.EstimateTokens(wire))
	}
	var parsed struct {
		Items []learningSearchItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(wire), &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Items) != len(presented) || !parsed.Items[0].Partial {
		t.Fatalf("expected partial truncated excerpt, got %+v", parsed.Items)
	}
}
