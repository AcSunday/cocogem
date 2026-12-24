package learningsvc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	appctx "github.com/AcSunday/cocogem/internal/context"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	"github.com/AcSunday/cocogem/internal/skill"
	"github.com/AcSunday/cocogem/internal/storage/learningdb"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// TurnContext contains the bounded habit overlay and active auto-facts for one turn.
type TurnContext struct {
	HabitsText string
	FactsText  string
	Presented  []domlearn.Entry
}

// PrepareTurn selects up to 10 active global/project habits (external overlay)
// and up to 3 active facts (<= 600 tokens) strictly isolated to workspaceID.
// pull_only, observing, retired, and dormant entries are NEVER auto-injected.
func (s *Service) PrepareTurn(ctx context.Context, workspaceID, runID, stepID, queryText string) (TurnContext, error) {
	if s == nil {
		return TurnContext{}, nil
	}
	var out TurnContext
	habits, err := s.db.ListEntries(ctx, learningdb.ListFilter{
		WorkspaceID:           workspaceID,
		Type:                  domlearn.TypeHabit,
		Statuses:              []domlearn.Status{domlearn.StatusActive},
		IncludeGlobalAndSkill: true,
	})
	if err != nil {
		return out, err
	}
	var generalHabits []domlearn.Entry
	for _, h := range habits {
		if h.Scope == domlearn.ScopeGlobal || (h.Scope == domlearn.ScopeProject && h.WorkspaceID == workspaceID) {
			generalHabits = append(generalHabits, h)
		}
	}
	var presentedHabits []domlearn.Entry
	out.HabitsText, presentedHabits = skill.RenderGlobalHabitsOverlay(generalHabits)
	out.Presented = append(out.Presented, presentedHabits...)

	// Active facts only (pull_only facts are strictly pull-only via search_memory).
	queryVec := s.queryVectorFailOpen(ctx, queryText)
	factHits, fErr := s.db.SearchHybrid(ctx, queryText, queryVec, learningdb.SearchOptions{
		WorkspaceID: workspaceID,
		Type:        domlearn.TypeFact,
		Statuses:    []domlearn.Status{domlearn.StatusActive},
		Limit:       domlearn.MaxAutoFacts,
	})
	if fErr == nil && len(factHits) > 0 {
		facts := make([]domlearn.Entry, len(factHits))
		for i, h := range factHits {
			facts[i] = h.Entry
		}
		var presentedFacts []domlearn.Entry
		out.FactsText, presentedFacts = appctx.FormatAutoFacts(facts)
		out.Presented = append(out.Presented, presentedFacts...)
	}

	if runID != "" && len(out.Presented) > 0 {
		ids := make([]string, len(out.Presented))
		for i, e := range out.Presented {
			ids[i] = e.ID
		}
		s.recordPresentedBatch(ctx, ids, runID, stepID, "turn_inject")
	}
	return out, nil
}

// AttachSkillHabits appends up to 5 active skill-scoped habits after the
// read-only skill body without ever modifying the official SKILL.md bytes.
func (s *Service) AttachSkillHabits(ctx context.Context, workspaceID, runID, stepID, skillID, officialBody string) (string, []domlearn.Entry, error) {
	if s == nil || skillID == "" || skillID == skill.SharedSkillID {
		return officialBody, nil, nil
	}
	habits, err := s.db.ListEntries(ctx, learningdb.ListFilter{
		WorkspaceID:           workspaceID,
		Type:                  domlearn.TypeHabit,
		Scope:                 domlearn.ScopeSkill,
		SkillID:               skillID,
		Statuses:              []domlearn.Status{domlearn.StatusActive},
		IncludeGlobalAndSkill: true,
	})
	if err != nil {
		return officialBody, nil, err
	}
	rendered, attached := skill.RenderSkillHabitsOverlay(skillID, officialBody, habits)
	if runID != "" && len(attached) > 0 {
		ids := make([]string, len(attached))
		for i, e := range attached {
			ids[i] = e.ID
		}
		s.recordPresentedBatch(ctx, ids, runID, stepID, "skill_overlay")
	}
	return rendered, attached, nil
}

// SearchMemory executes hybrid RAG search (FTS5 + optional CJK 1.5x RRF vector,
// fail-open to FTS5) including pull_only drafts, strictly isolated to workspaceID,
// and enforces <= 5 items / <= 2000 tokens.
func (s *Service) SearchMemory(ctx context.Context, workspaceID, runID, stepID, query string) (string, error) {
	queryVec := s.queryVectorFailOpen(ctx, query)
	hits, err := s.db.SearchHybrid(ctx, query, queryVec, learningdb.SearchOptions{
		WorkspaceID: workspaceID,
		Statuses:    []domlearn.Status{domlearn.StatusActive, domlearn.StatusPullOnly, domlearn.StatusNeedsReview},
		Limit:       domlearn.MaxSearchResults,
	})
	if err != nil {
		return "", err
	}
	wire, presented := appctx.FormatSearchMemoryWire(hits)
	if runID != "" && len(presented) > 0 {
		ids := make([]string, len(presented))
		for i, e := range presented {
			ids[i] = e.ID
		}
		s.recordPresentedBatch(ctx, ids, runID, stepID, "search_memory")
	}
	return wire, nil
}

// ReadMemory returns a bounded UTF-8 page of one visible non-dormant entry.
func (s *Service) ReadMemory(ctx context.Context, workspaceID, runID, stepID, entryID, cursor string) (string, error) {
	e, err := s.db.GetEntry(ctx, entryID)
	if err != nil {
		return "", err
	}
	if e.Status == domlearn.StatusDormant || e.Status == domlearn.StatusRetired {
		return "", learningdb.ErrNotFound
	}
	if e.Scope == domlearn.ScopeProject && e.WorkspaceID != workspaceID {
		return "", learningdb.ErrNotFound
	}
	wire, err := appctx.FormatReadMemoryPage(e, cursor, 4096)
	if err == nil && runID != "" {
		s.recordPresentedBatch(ctx, []string{e.ID}, runID, stepID, "read_memory")
	}
	return wire, err
}

// ReportMemoryUse records explicit member adoption ("applied") or dismissal
// ("ignored"). A pull_only fact adopted 2 times automatically promotes to active!
func (s *Service) ReportMemoryUse(ctx context.Context, workspaceID, runID, stepID, entryID, event, reason string) (string, error) {
	e, err := s.db.GetEntry(ctx, entryID)
	if err != nil {
		return "", err
	}
	if e.Scope == domlearn.ScopeProject && e.WorkspaceID != workspaceID {
		return "", learningdb.ErrNotFound
	}
	evType := "applied"
	if event == "dismissed" || event == "ignored" {
		evType = "ignored"
	}
	_ = s.db.RecordUsageEvent(ctx, domlearn.UsageEvent{
		EntryID:   e.ID,
		RunID:     runID,
		StepID:    stepID,
		EventType: evType,
		Reason:    reason,
	})
	promoted := false
	if evType == "applied" {
		if latest, _, lErr := s.fs.LoadEntry(e.ID); lErr == nil {
			latest.LastVerifiedAt = s.nowFn().Format("2006-01-02T15:04:05Z")
			if latest.StatsKnown && latest.AppliedCount != nil {
				*latest.AppliedCount++
			} else {
				p, a := 0, 1
				if latest.PresentedCount != nil {
					p = *latest.PresentedCount
				}
				latest.StatsKnown = true
				latest.PresentedCount = &p
				latest.AppliedCount = &a
			}
			// Fact memory promotes from pull_only -> active after 2 adoptions.
			if latest.Type == domlearn.TypeFact && latest.Status == domlearn.StatusPullOnly && latest.AppliedCount != nil && *latest.AppliedCount >= 2 {
				latest.Status = domlearn.StatusActive
				promoted = true
			}
			if _, sErr := s.fs.SaveEntry(latest); sErr == nil {
				_, _ = s.db.SyncFromFS(ctx, s.fs)
			}
		}
	}
	raw, _ := json.Marshal(map[string]any{"recorded": true, "promoted": promoted})
	return string(raw), nil
}

// LinkMessageAttribution binds all unlinked usage events from (runID, stepID)
// to the committed assistant messageID for L1 collapsible citation display.
func (s *Service) LinkMessageAttribution(ctx context.Context, runID, stepID, messageID string) {
	if s == nil {
		return
	}
	_ = s.db.LinkStepUsageMessage(ctx, runID, stepID, messageID)
}

// ThreadLearningView bundles L1 immediate chat receipts and collapsible message citations.
type ThreadLearningView struct {
	Receipts  []domlearn.ChatReceipt       `json:"receipts"`
	Citations []domlearn.RecallAttribution `json:"citations"`
}

// ThreadLearning returns explicit-chat receipts created from threadID and
// honest citations (presented / applied / unknown) linked to assistant replies.
func (s *Service) ThreadLearning(ctx context.Context, threadID string) (ThreadLearningView, error) {
	view := ThreadLearningView{
		Receipts:  []domlearn.ChatReceipt{},
		Citations: []domlearn.RecallAttribution{},
	}
	if s == nil || threadID == "" {
		return view, nil
	}
	var runIDs []string
	var wsID string
	if s.stateDB != nil {
		if err := s.stateDB.Read(ctx, func(tx *store.Tx) error {
			th, err := tx.Thread(threadID)
			if err != nil {
				return err
			}
			wsID = th.WorkspaceID
			runIDs, err = tx.ThreadRunIDs(threadID)
			return err
		}); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return view, learningdb.ErrNotFound
			}
			return view, err
		}
	}

	// Receipts: non-dormant, non-retired entries created via explicit chat in this thread.
	entries, err := s.db.ListEntries(ctx, learningdb.ListFilter{
		WorkspaceID:           wsID,
		IncludeGlobalAndSkill: true,
		Statuses:              []domlearn.Status{domlearn.StatusActive, domlearn.StatusNeedsReview, domlearn.StatusPullOnly, domlearn.StatusObserving},
	})
	if err != nil {
		return view, err
	}
	byID := make(map[string]domlearn.Entry, len(entries))
	threadWS := s.resolveSourceWorkspaces(ctx, entries)
	for _, e := range entries {
		if e.SourceThreadID != "" {
			e.SourceWorkspaceID = threadWS[e.SourceThreadID]
		}
		byID[e.ID] = e
		if e.SourceThreadID == threadID && e.Origin == domlearn.OriginExplicitChat {
			action := "created"
			supTitle := ""
			if e.Supersedes != "" {
				action = "superseded"
				if old, oErr := s.db.GetEntry(ctx, e.Supersedes); oErr == nil {
					supTitle = old.Title
				}
			}
			view.Receipts = append(view.Receipts, domlearn.ChatReceipt{
				EntryID:           e.ID,
				Title:             e.Title,
				Scope:             e.Scope,
				SkillID:           e.SkillID,
				WorkspaceID:       e.WorkspaceID,
				SourceWorkspaceID: e.SourceWorkspaceID,
				SourceThreadID:    e.SourceThreadID,
				SourceMessageID:   e.SourceMessageID,
				Action:            action,
				SupersededID:      e.Supersedes,
				SupersededTitle:   supTitle,
			})
		}
	}

	// Citations: deduplicate per (message_id, entry_id), promoting state to "applied"
	// only when the member explicitly reported adoption.
	events, _ := s.db.RunUsageEvents(ctx, runIDs)
	type citKey struct{ msgID, entryID string }
	citIdx := map[citKey]int{}
	for _, ev := range events {
		if ev.EventType == "ignored" || ev.MessageID == "" {
			continue
		}
		e, ok := byID[ev.EntryID]
		if !ok {
			continue
		}
		k := citKey{ev.MessageID, ev.EntryID}
		if idx, exists := citIdx[k]; exists {
			if ev.EventType == "applied" {
				view.Citations[idx].State = "applied"
				if ev.Reason != "" {
					view.Citations[idx].Reason = ev.Reason
				}
			}
			continue
		}
		state := "presented"
		if !e.StatsKnown {
			state = "unknown"
		}
		if ev.EventType == "applied" {
			state = "applied"
		}
		citIdx[k] = len(view.Citations)
		view.Citations = append(view.Citations, domlearn.RecallAttribution{
			EntryID:           e.ID,
			Type:              e.Type,
			Scope:             e.Scope,
			SkillID:           e.SkillID,
			Title:             e.Title,
			State:             state,
			Reason:            ev.Reason,
			SourceWorkspaceID: e.SourceWorkspaceID,
			SourceThreadID:    e.SourceThreadID,
			SourceMessageID:   e.SourceMessageID,
			MessageID:         ev.MessageID,
			RunID:             ev.RunID,
			StepID:            ev.StepID,
		})
	}
	return view, nil
}

func (s *Service) resolveSourceWorkspaces(ctx context.Context, entries []domlearn.Entry) map[string]string {
	out := map[string]string{}
	if s.stateDB == nil || len(entries) == 0 {
		return out
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if e.SourceThreadID != "" {
			seen[e.SourceThreadID] = true
		}
	}
	if len(seen) == 0 {
		return out
	}
	_ = s.stateDB.Read(ctx, func(tx *store.Tx) error {
		for thID := range seen {
			if th, err := tx.ThreadAny(thID); err == nil {
				out[thID] = th.WorkspaceID
			}
		}
		return nil
	})
	return out
}

func (s *Service) recordPresentedBatch(ctx context.Context, entryIDs []string, runID, stepID, reason string) {
	dirty := false
	for _, entryID := range entryIDs {
		_ = s.db.RecordUsageEvent(ctx, domlearn.UsageEvent{
			EntryID:   entryID,
			RunID:     runID,
			StepID:    stepID,
			EventType: "presented",
			Reason:    reason,
		})
		if latest, _, err := s.fs.LoadEntry(entryID); err == nil {
			if latest.StatsKnown && latest.PresentedCount != nil {
				*latest.PresentedCount++
			} else {
				p, a := 1, 0
				if latest.AppliedCount != nil {
					a = *latest.AppliedCount
				}
				latest.StatsKnown = true
				latest.PresentedCount = &p
				latest.AppliedCount = &a
			}
			if _, sErr := s.fs.SaveEntryNoIndex(latest); sErr == nil {
				dirty = true
			}
		}
	}
	if dirty {
		_, _ = s.db.SyncFromFS(ctx, s.fs)
	}
}

func (s *Service) queryVectorFailOpen(ctx context.Context, query string) []float32 {
	if strings.TrimSpace(query) == "" {
		return nil
	}
	settings, err := s.fs.LoadSettings()
	if err != nil || !settings.Embedding.Enabled || strings.TrimSpace(settings.Embedding.Endpoint) == "" {
		return nil
	}
	vecs, err := s.embed.Embed(ctx, settings.Embedding, []string{query})
	if err != nil || len(vecs) == 0 || len(vecs[0]) == 0 {
		// Fail-open: seamlessly degrade to FTS5.
		return nil
	}
	return vecs[0]
}
