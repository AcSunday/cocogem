package learningsvc

import (
	"context"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/embedding"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	"github.com/AcSunday/cocogem/internal/storage/learningdb"
)

func (s *Service) applyAnalysisOutput(ctx context.Context, sig domlearn.Signal, out AnalysisOutput, settings domlearn.LearningSettings) (int, error) {
	applied := 0
	for _, item := range out.Items {
		if item.IsOneOff || item.Action == "skip" {
			continue
		}
		title := strings.TrimSpace(item.Title)
		if title == "" {
			continue
		}
		if len([]rune(title)) > 80 {
			title = string([]rune(title)[:80])
		}
		body := strings.TrimSpace(item.Body)
		if body == "" {
			body = title
		}
		if len([]rune(body)) > 2000 {
			body = string([]rune(body)[:2000])
		}
		eType := domlearn.TypeHabit
		if item.Type == string(domlearn.TypeFact) {
			eType = domlearn.TypeFact
		}
		scope := domlearn.Scope(item.Scope)
		switch scope {
		case domlearn.ScopeGlobal, domlearn.ScopeSkill, domlearn.ScopeProject:
		default:
			if eType == domlearn.TypeFact {
				scope = domlearn.ScopeProject
			} else {
				scope = domlearn.ScopeGlobal
			}
		}
		wsID := ""
		if scope == domlearn.ScopeProject {
			wsID = sig.WorkspaceID
			if wsID == "" {
				scope = domlearn.ScopeGlobal
			}
		}
		skillID := ""
		if scope == domlearn.ScopeSkill {
			skillID = strings.TrimSpace(item.SkillID)
			if skillID == "" || (s.skills != nil && !s.skills.HasBuiltin(skillID)) {
				scope = domlearn.ScopeGlobal
				skillID = ""
			}
		}

		// Dormant shield: never re-learn a revoked/deleted entry matching the same key.
		dormantKey := domlearn.NormalizeDormantKey(eType, scope, skillID, wsID, title)
		if has, _ := s.db.HasDormantKey(ctx, dormantKey); has {
			continue
		}

		action := item.Action
		if action == "" {
			action = "create"
		}

		switch action {
		case "recurrence":
			if item.TargetID == "" {
				continue
			}
			old, err := s.db.GetEntry(ctx, item.TargetID)
			if err != nil {
				continue
			}
			old.RecurrenceCount++
			if old.RecurrenceCount >= 2 && old.Status == domlearn.StatusActive {
				old.Status = domlearn.StatusNeedsReview
			}
			if _, err := s.fs.SaveEntry(old); err == nil {
				applied++
			}

		case "reinforce":
			if item.TargetID == "" {
				continue
			}
			old, err := s.db.GetEntry(ctx, item.TargetID)
			if err != nil {
				continue
			}
			if old.Status == domlearn.StatusObserving {
				old.Status = domlearn.StatusActive
				if old.Scope == domlearn.ScopeSkill {
					old.Activation = domlearn.ActivationScoped
				} else {
					old.Activation = domlearn.ActivationAlwaysOn
				}
				old.LastVerifiedAt = s.nowFn().Format("2006-01-02T15:04:05Z")
				if _, err := s.fs.SaveEntry(old); err == nil {
					applied++
				}
			}

		case "supersede":
			var oldEntry *domlearn.Entry
			if item.TargetID != "" {
				if existing, err := s.db.GetEntry(ctx, item.TargetID); err == nil {
					oldEntry = &existing
				}
			}
			newEntry := s.buildNewEntry(sig, eType, scope, wsID, skillID, title, body, item.Hints, dormantKey)
			if oldEntry != nil {
				newEntry.Supersedes = oldEntry.ID
				newEntry.Status = domlearn.StatusActive
				newEntry.Activation = activationFor(eType, scope, newEntry.Status)
				oldEntry.Status = domlearn.StatusRetired
				oldEntry.SupersededBy = newEntry.ID
				if _, err := s.fs.SaveEntry(*oldEntry); err != nil {
					return applied, err
				}
			}
			sf, err := s.fs.SaveEntry(newEntry)
			if err != nil {
				return applied, err
			}
			applied++
			s.embedEntryBestEffort(ctx, settings, sf.Entry.ID, sf.SHA256, sf.Entry.Title+"\n"+sf.Entry.Body)

		default: // create
			// Check if an identical observing entry already exists -> promote on 2nd occurrence.
			if existing, err := s.findByDormantKeyNonDormant(ctx, dormantKey); err == nil {
				if existing.Status == domlearn.StatusObserving {
					existing.Status = domlearn.StatusActive
					existing.Activation = activationFor(existing.Type, existing.Scope, existing.Status)
					existing.LastVerifiedAt = s.nowFn().Format("2006-01-02T15:04:05Z")
					if _, err := s.fs.SaveEntry(existing); err == nil {
						applied++
					}
					continue
				}
				if existing.Status == domlearn.StatusActive {
					// Already active; skip creating a duplicate.
					continue
				}
			}
			newEntry := s.buildNewEntry(sig, eType, scope, wsID, skillID, title, body, item.Hints, dormantKey)
			sf, err := s.fs.SaveEntry(newEntry)
			if err != nil {
				return applied, err
			}
			applied++
			s.embedEntryBestEffort(ctx, settings, sf.Entry.ID, sf.SHA256, sf.Entry.Title+"\n"+sf.Entry.Body)
		}
	}
	if applied > 0 {
		if _, err := s.db.SyncFromFS(ctx, s.fs); err != nil {
			return applied, err
		}
		_ = s.enforceHabitCaps(ctx, sig.WorkspaceID)
	}
	return applied, nil
}

func (s *Service) buildNewEntry(sig domlearn.Signal, eType domlearn.EntryType, scope domlearn.Scope, wsID, skillID, title, body string, hints []string, dormantKey string) domlearn.Entry {
	origin := domlearn.OriginInferred
	status := domlearn.StatusObserving
	if eType == domlearn.TypeFact {
		status = domlearn.StatusPullOnly
	} else if sig.Kind == domlearn.SignalExplicitChat {
		origin = domlearn.OriginExplicitChat
		status = domlearn.StatusActive
	}
	e := domlearn.Entry{
		ID:              domid.NewID(),
		Type:            eType,
		Scope:           scope,
		WorkspaceID:     wsID,
		SkillID:         skillID,
		Title:           title,
		Body:            body,
		Status:          status,
		Activation:      activationFor(eType, scope, status),
		Origin:          origin,
		SourceThreadID:  sig.ThreadID,
		SourceMessageID: sig.MessageID,
		DormantKey:      dormantKey,
		Hints:           hints,
	}
	if status == domlearn.StatusActive {
		e.LastVerifiedAt = s.nowFn().Format("2006-01-02T15:04:05Z")
	}
	e.InitStats()
	return e
}

func activationFor(eType domlearn.EntryType, scope domlearn.Scope, status domlearn.Status) domlearn.Activation {
	if status != domlearn.StatusActive {
		return domlearn.ActivationQuery
	}
	if eType == domlearn.TypeFact {
		return domlearn.ActivationQuery
	}
	if scope == domlearn.ScopeSkill {
		return domlearn.ActivationScoped
	}
	return domlearn.ActivationAlwaysOn
}

func (s *Service) findByDormantKeyNonDormant(ctx context.Context, dormantKey string) (domlearn.Entry, error) {
	if dormantKey == "" {
		return domlearn.Entry{}, learningdb.ErrNotFound
	}
	all, err := s.db.ListEntries(ctx, learningdb.ListFilter{
		AllWorkspaces: true,
		Statuses:      []domlearn.Status{domlearn.StatusObserving, domlearn.StatusActive, domlearn.StatusNeedsReview, domlearn.StatusPullOnly},
	})
	if err != nil {
		return domlearn.Entry{}, err
	}
	for _, e := range all {
		if e.DormantKey == dormantKey {
			return e, nil
		}
	}
	return domlearn.Entry{}, learningdb.ErrNotFound
}

// enforceHabitCaps demotes overflow non-pinned active habits to pull_only
// (never deletes user rules): global <= 10, per-skill <= 5, per-project <= 10.
func (s *Service) enforceHabitCaps(ctx context.Context, workspaceID string) error {
	demoteExcess := func(entries []domlearn.Entry, capN int) error {
		if len(entries) <= capN {
			return nil
		}
		slices.SortFunc(entries, func(a, b domlearn.Entry) int {
			if a.Pinned != b.Pinned {
				if a.Pinned {
					return -1
				}
				return 1
			}
			ap, _ := a.AppliedValue()
			bp, _ := b.AppliedValue()
			if ap != bp {
				if ap > bp {
					return -1
				}
				return 1
			}
			if a.UpdatedAt != b.UpdatedAt {
				if a.UpdatedAt > b.UpdatedAt {
					return -1
				}
				return 1
			}
			return strings.Compare(a.ID, b.ID)
		})
		for i := capN; i < len(entries); i++ {
			if entries[i].Pinned {
				continue
			}
			e := entries[i]
			e.Status = domlearn.StatusPullOnly
			e.Activation = domlearn.ActivationQuery
			if _, err := s.fs.SaveEntry(e); err != nil {
				return err
			}
		}
		return nil
	}

	globalHabits, err := s.db.ListEntries(ctx, learningdb.ListFilter{
		Type:     domlearn.TypeHabit,
		Scope:    domlearn.ScopeGlobal,
		Statuses: []domlearn.Status{domlearn.StatusActive},
	})
	if err != nil {
		return err
	}
	if err := demoteExcess(globalHabits, domlearn.MaxGlobalHabits); err != nil {
		return err
	}

	if workspaceID != "" {
		projHabits, err := s.db.ListEntries(ctx, learningdb.ListFilter{
			WorkspaceID: workspaceID,
			Type:        domlearn.TypeHabit,
			Scope:       domlearn.ScopeProject,
			Statuses:    []domlearn.Status{domlearn.StatusActive},
		})
		if err == nil {
			_ = demoteExcess(projHabits, domlearn.MaxProjectHabits)
		}
	}

	skillHabits, err := s.db.ListEntries(ctx, learningdb.ListFilter{
		Type:     domlearn.TypeHabit,
		Scope:    domlearn.ScopeSkill,
		Statuses: []domlearn.Status{domlearn.StatusActive},
	})
	if err == nil {
		bySkill := map[string][]domlearn.Entry{}
		for _, h := range skillHabits {
			bySkill[h.SkillID] = append(bySkill[h.SkillID], h)
		}
		for _, list := range bySkill {
			_ = demoteExcess(list, domlearn.MaxSkillHabits)
		}
	}
	_, err = s.db.SyncFromFS(ctx, s.fs)
	return err
}

func (s *Service) embedEntryBestEffort(ctx context.Context, settings domlearn.LearningSettings, entryID, sha, text string) {
	if !settings.Embedding.Enabled || strings.TrimSpace(settings.Embedding.Endpoint) == "" {
		return
	}
	vecs, err := s.embed.Embed(ctx, settings.Embedding, []string{text})
	if err != nil || len(vecs) == 0 || len(vecs[0]) == 0 {
		// Fail-open: FTS5 remains fully operational.
		return
	}
	epDigest := embedding.EndpointDigest(settings.Embedding)
	_, _ = s.db.CheckEmbeddingMeta(ctx, settings.Embedding.Model, len(vecs[0]), epDigest)
	_ = s.db.UpsertVector(ctx, entryID, sha, settings.Embedding.Model, vecs[0])
}
