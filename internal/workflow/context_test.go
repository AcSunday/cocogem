package workflow

import (
	"encoding/json"
	"fmt"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"slices"
	"strings"
	"testing"
)

func TestRecentHistoryPrefersWholeLatestRounds(t *testing.T) {
	round := func(id, text string) []domconv.Message {
		return []domconv.Message{{ID: id + "-user", RunID: id, Role: "user", Content: text, Status: "completed"}, {ID: id + "-reply", RunID: id, Role: "assistant", Content: "answer", Status: "completed"}}
	}
	history := append(round("old", strings.Repeat("a", 16000)), round("new", "latest correction")...)
	history = append(history, round("current", "current question")...)
	for _, tc := range []struct {
		name       string
		count      int
		tokenLimit int
		want       []string
	}{
		{"token budget", 12, 4000, []string{"new-user", "new-reply"}},
		{"message budget", 3, 50000, []string{"new-user", "new-reply"}},
		// A newest round that does not fit by count keeps its final reply.
		{"latest round over count", 1, 50000, []string{"new-reply"}},
		// A newest round that does not fit by tokens keeps real IDs in bounded previews.
		{"latest round too large", 12, 5, []string{"new-user", "new-reply"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := recentHistory(history, "current", tc.count, tc.tokenLimit)
			ids := []string{}
			tokens := 0
			for _, message := range got {
				ids = append(ids, message.ID)
				tokens += messageTokens(message)
			}
			if !slices.Equal(ids, tc.want) {
				t.Fatalf("history IDs=%v, want %v", ids, tc.want)
			}
			if tokens > tc.tokenLimit {
				t.Fatalf("history preview used %d tokens, budget %d", tokens, tc.tokenLimit)
			}
		})
	}
	failed := round("failed", "failed question")
	failed[1].Status = "failed"
	history = append(round("good", "retained question"), failed...)
	if got := recentHistory(history, "current", 12, 16000); len(got) != 2 || got[0].RunID != "good" {
		t.Fatalf("included unfinished round: %+v", got)
	}
}

func TestRecentHistoryKeepsCommittedContextFromLatestFailedRound(t *testing.T) {
	history := []domconv.Message{
		{ID: "old-user", RunID: "old", Role: "user", Content: "earlier question", Status: "completed"},
		{ID: "old-reply", RunID: "old", Role: "assistant", Content: "earlier answer", Status: "completed"},
		{ID: "failed-user", RunID: "failed", Role: "user", Content: "discussion question", Status: "completed"},
		{ID: "failed-view", RunID: "failed", Role: "assistant", Content: "committed independent view", Status: "completed"},
		{ID: "failed-final", RunID: "failed", Role: "assistant", Content: "uncommitted failure body", Status: "failed"},
	}
	got := recentHistory(history, "current", 12, 16000)
	ids := make([]string, 0, len(got))
	for _, message := range got {
		ids = append(ids, message.ID)
		if message.Content == "uncommitted failure body" {
			t.Fatal("failed message body entered shared history")
		}
	}
	if !slices.Equal(ids, []string{"old-user", "old-reply", "failed-user", "failed-view"}) {
		t.Fatalf("history IDs=%v", ids)
	}
}

func TestOlderIncompleteRoundsDoNotCrowdOutCommittedRounds(t *testing.T) {
	history := []domconv.Message{
		{ID: "old-user", RunID: "old", Role: "user", Content: "old question", Status: "completed"},
		{ID: "old-reply", RunID: "old", Role: "assistant", Content: "old answer", Status: "completed"},
		{ID: "older-failed-view", RunID: "older-failed", Role: "assistant", Content: "older failed attempt", Status: "completed"},
		{ID: "older-failed-error", RunID: "older-failed", Role: "assistant", Content: "older failure body", Status: "failed"},
		{ID: "latest-user", RunID: "latest", Role: "user", Content: "latest question", Status: "completed"},
		{ID: "latest-reply", RunID: "latest", Role: "assistant", Content: "latest answer", Status: "completed"},
	}
	got := recentHistory(history, "current", 12, 16000)
	ids := make([]string, 0, len(got))
	for _, message := range got {
		ids = append(ids, message.ID)
	}
	if !slices.Equal(ids, []string{"old-user", "old-reply", "latest-user", "latest-reply"}) {
		t.Fatalf("history IDs=%v", ids)
	}
}

func TestHistoryLimitsScaleWithMemberContextAndStayBounded(t *testing.T) {
	e := Engine{}
	fallback := e.historyLimitsFor(domws.Agent{})
	if fallback != DefaultHistoryLimits() || fallback.Messages != 256 || fallback.Tokens != 120000 {
		t.Fatalf("fallback history limits = %+v", fallback)
	}
	if preview := fallback.PreviewBytes(); preview != 30000 {
		t.Fatalf("fallback preview = %d, want 30000", preview)
	}
	small := e.historyLimitsFor(domws.Agent{ContextSize: 100000})
	if small.Tokens != 60000 {
		t.Fatalf("small member history tokens = %d, want 60000", small.Tokens)
	}
	large := e.historyLimitsFor(domws.Agent{ContextSize: 4_000_000})
	if large.Tokens != 2_400_000 {
		t.Fatalf("large member history tokens = %d, want 2400000", large.Tokens)
	}
	if preview := large.PreviewBytes(); preview != 128000 {
		t.Fatalf("large member preview = %d, want capped 128000", preview)
	}
	run := domexec.Run{Agents: []domws.Agent{{ContextSize: 100000}, {ContextSize: 4_000_000}}}
	if preview := e.historyPreviewBytes(run); preview != 128000 {
		t.Fatalf("run preview = %d, want largest member preview 128000", preview)
	}
}

func TestFullDiscussionRoundFitsSharedHistory(t *testing.T) {
	history := []domconv.Message{{ID: "task", RunID: "discussion", Role: "user", Content: "原问题", Status: "completed"}}
	for i := 0; i < 14; i++ {
		history = append(history, domconv.Message{ID: fmt.Sprintf("reply-%02d", i), RunID: "discussion", Role: "assistant", Content: strings.Repeat("观", 500), Status: "completed"})
	}
	selected := recentHistory(history, "follow-up", historyMessages, historyTokens)
	if len(selected) != len(history) {
		t.Fatalf("full discussion history selected=%d, want %d", len(selected), len(history))
	}
}

func TestLatestOverBudgetHistoryRoundKeepsFinalReplyAndRealIDs(t *testing.T) {
	history := []domconv.Message{{ID: "latest-user", RunID: "previous-research", Role: "user", Status: "completed", Content: "研究问题"}}
	for _, id := range []string{"research", "critique", "response", "recheck", "final"} {
		history = append(history, domconv.Message{ID: id, RunID: "previous-research", Role: "assistant", Status: "completed", Content: strings.Repeat("e", 4000)})
	}
	selected := recentHistory(history, "follow-up", 12, 2000)
	if len(selected) != len(history) {
		t.Fatalf("over-budget latest round was erased: selected=%d want=%d", len(selected), len(history))
	}
	tokens := 0
	for i, message := range selected {
		tokens += messageTokens(message)
		if message.ID != history[i].ID || message.RunID != "previous-research" || message.Status != "completed" || message.Role != history[i].Role {
			t.Fatalf("bounded preview lost identity at %d: %+v", i, message)
		}
	}
	if tokens > 2000 {
		t.Fatalf("bounded preview used %d tokens, budget 2000", tokens)
	}
	if !selected[1].ContentTruncated || !selected[len(selected)-1].ContentTruncated {
		t.Fatal("cut previews are not marked truncated")
	}
	if selected[len(selected)-1].ID != "final" {
		t.Fatalf("final reply ID was lost: %+v", selected)
	}
	if selected[0].ContentBytes != len(history[0].Content) || selected[1].ContentBytes != 4000 {
		t.Fatalf("full content size was lost: first=%d second=%d", selected[0].ContentBytes, selected[1].ContentBytes)
	}
}

func TestLatestHistoryRoundCountCutKeepsOriginalTaskAndFinalReply(t *testing.T) {
	history := []domconv.Message{{ID: "task", RunID: "discussion", Role: "user", Status: "completed", Content: "original task"}}
	for i := 0; i < 14; i++ {
		history = append(history, domconv.Message{ID: fmt.Sprintf("reply-%02d", i), RunID: "discussion", Role: "assistant", Status: "completed", Content: "reply"})
	}
	selected := recentHistory(history, "follow-up", 12, 16000)
	if len(selected) != 12 {
		t.Fatalf("bounded round count = %d, want 12", len(selected))
	}
	if selected[0].ID != "task" || selected[len(selected)-1].ID != "reply-13" {
		t.Fatalf("original task or final reply was lost: first=%s last=%s", selected[0].ID, selected[len(selected)-1].ID)
	}
}

func TestHandoffRetainsExactMessagesArtifactsAndSources(t *testing.T) {
	step := domexec.Step{ID: "review", RunID: "run", AgentID: "critic", Instruction: "Challenge the findings", DependsOn: []string{"research"}}
	messages := []domconv.Message{
		{ID: "upstream-message", RunID: "run", StepID: "research", Status: "completed", Content: "See the structured report"},
		{ID: "incomplete", RunID: "run", StepID: "research", Status: "processing"},
		{ID: "sibling", RunID: "run", StepID: "independent", Status: "completed"},
		{ID: "other-run", RunID: "another", StepID: "research", Status: "completed"},
	}
	artifacts := []domconv.Artifact{
		{ID: "report", Version: 2, RunID: "run", StepID: "research", Body: "Exact captured body", Findings: []domconv.Finding{{Title: "Disputed claim", Status: "disputed", SourceIDs: []string{"source"}}}, Limitations: []string{"Limited evidence"}, SourceIDs: []string{"source"}},
		{ID: "other-report", Version: 1, RunID: "another", StepID: "research"},
	}
	handoff := prepareHandoff(step, "Compare alternatives", messages, artifacts, []domconv.Source{{ID: "source"}, {ID: "source"}})
	encoded, err := json.Marshal(handoff)
	if err != nil {
		t.Fatal(err)
	}
	var got Handoff
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if got.ToAgentID != "critic" || got.OriginalTask != "Compare alternatives" || !slices.Equal(got.FromSteps, []string{"research"}) || len(got.Messages) != 1 || got.Messages[0].ID != "upstream-message" || len(got.Artifacts) != 1 || got.Artifacts[0].ID != "report" || got.Artifacts[0].Version != 2 {
		t.Fatalf("lost exact handoff identity: %+v", got)
	}
	if got.Artifacts[0].Body != "Exact captured body" || got.Artifacts[0].Findings[0].Status != "disputed" || got.Artifacts[0].Limitations[0] != "Limited evidence" || !slices.Equal(got.SourceIDs, []string{"source"}) {
		t.Fatalf("lost structured evidence: %+v", got)
	}
}
