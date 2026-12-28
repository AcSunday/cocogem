package learningsvc

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/embedding"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	"github.com/AcSunday/cocogem/internal/storage/learningdb"
)

// Overview bundles the full state rendered by the 「越用越好」 UI page.
type Overview struct {
	Status     domlearn.LearningStatus `json:"status"`
	Recent     []domlearn.Entry        `json:"recent"`
	Habits     []domlearn.Entry        `json:"habits"`
	Facts      []domlearn.Entry        `json:"facts"`
	Superseded []domlearn.Entry        `json:"superseded"`
}

// CreateEntryInput adds a manual habit or fact memory.
type CreateEntryInput struct {
	Type        domlearn.EntryType `json:"type"`
	Scope       domlearn.Scope     `json:"scope"`
	WorkspaceID string             `json:"workspace_id,omitempty"`
	SkillID     string             `json:"skill_id,omitempty"`
	Title       string             `json:"title"`
	Body        string             `json:"body,omitempty"`
	Pinned      bool               `json:"pinned,omitempty"`
	Hints       []string           `json:"hints,omitempty"`
}

// UpdateEntryPatch modifies an existing habit or fact.
type UpdateEntryPatch struct {
	Title       *string         `json:"title,omitempty"`
	Body        *string         `json:"body,omitempty"`
	Scope       *domlearn.Scope `json:"scope,omitempty"`
	WorkspaceID *string         `json:"workspace_id,omitempty"`
	SkillID     *string         `json:"skill_id,omitempty"`
	Pinned      *bool           `json:"pinned,omitempty"`
	Reactivate  *bool           `json:"reactivate,omitempty"`
	ClearReview *bool           `json:"clear_review,omitempty"`
}

// SettingsPatch updates device-wide learning settings.
type SettingsPatch struct {
	AutoLearningDisabled *bool                 `json:"auto_learning_disabled,omitempty"`
	LearnerAgentID       *string               `json:"learner_agent_id,omitempty"`
	DailyTokenLimit      *int                  `json:"daily_token_limit,omitempty"`
	Embedding            *EmbeddingConfigPatch `json:"embedding,omitempty"`
}

// EmbeddingConfigPatch allows omitting APIKey to preserve the stored secret.
type EmbeddingConfigPatch struct {
	Enabled     *bool   `json:"enabled,omitempty"`
	Endpoint    *string `json:"endpoint,omitempty"`
	Model       *string `json:"model,omitempty"`
	APIKey      *string `json:"api_key,omitempty"`
	ClearAPIKey *bool   `json:"clear_api_key,omitempty"`
}

// Status computes live learner state, skill habit badges, and isolated parse errors.
func (s *Service) Status(ctx context.Context) (domlearn.LearningStatus, error) {
	settings, _ := s.fs.LoadSettings()
	usage, _ := s.db.DailyUsage(ctx, s.todayKey())
	pending, _ := s.db.CountPendingJobs(ctx)
	parseErrors, _ := s.db.ParseErrors(ctx)
	if parseErrors == nil {
		parseErrors = []domlearn.FileDiagnostic{}
	}
	learner, hasLearner := s.pickLearnerAgent(ctx, settings)
	quotaPaused := hasLearner && s.isQuotaPaused(ctx, learner)
	budgetPaused := settings.HasDailyLimit() && usage.InputTokens+usage.OutputTokens >= int64(settings.DailyTokenLimit)

	state := "idle"
	label := "空闲"
	switch {
	case quotaPaused:
		state = "paused_quota"
		label = "额度紧张，已暂停学习"
	case budgetPaused:
		state = "paused_budget"
		label = "今日额度已满，明日继续学习"
	case settings.AutoLearningDisabled && !s.learningNow.Load():
		state = "manual_only"
		label = "自动学习已关闭"
	case s.learningNow.Load() || pending > 0:
		state = "learning"
		label = "学习中"
	}

	skillCounts := map[string]int{}
	allHabits, _ := s.db.ListEntries(ctx, learningdb.ListFilter{
		Type:                  domlearn.TypeHabit,
		Scope:                 domlearn.ScopeSkill,
		IncludeGlobalAndSkill: true,
		Statuses:              []domlearn.Status{domlearn.StatusActive, domlearn.StatusNeedsReview},
	})
	for _, h := range allHabits {
		if h.SkillID != "" {
			skillCounts[h.SkillID]++
		}
	}

	return domlearn.LearningStatus{
		State:            state,
		Label:            label,
		QuotaPaused:      quotaPaused,
		BudgetPaused:     budgetPaused,
		EmbeddingActive:  settings.Embedding.Enabled && strings.TrimSpace(settings.Embedding.Endpoint) != "",
		PendingJobs:      pending,
		TodayTokensUsed:  usage.InputTokens + usage.OutputTokens,
		DailyTokenLimit:  settings.DailyTokenLimit,
		SkillHabitCounts: skillCounts,
		ParseErrors:      parseErrors,
	}, nil
}

// Overview returns the grouped habits, recent additions/replacements, and facts.
func (s *Service) Overview(ctx context.Context, workspaceID, query string) (Overview, error) {
	status, err := s.Status(ctx)
	if err != nil {
		return Overview{}, err
	}
	all, err := s.db.ListEntries(ctx, learningdb.ListFilter{
		WorkspaceID:           workspaceID,
		IncludeGlobalAndSkill: true,
		Statuses: []domlearn.Status{
			domlearn.StatusActive,
			domlearn.StatusNeedsReview,
			domlearn.StatusPullOnly,
			domlearn.StatusObserving,
			domlearn.StatusRetired,
			domlearn.StatusDormant,
		},
	})
	if err != nil {
		return Overview{}, err
	}
	// Keep manually disabled entries manageable, without resurfacing anything
	// deleted in the editor or dismissed from a chat receipt.
	all = slices.DeleteFunc(all, func(e domlearn.Entry) bool {
		return e.Status == domlearn.StatusDormant && e.DormantReason != domlearn.DormantDisabled
	})
	titles := make(map[string]string, len(all))
	for _, e := range all {
		titles[e.ID] = e.Title
	}
	threadWS := s.resolveSourceWorkspaces(ctx, all)
	ov := Overview{
		Status:     status,
		Recent:     []domlearn.Entry{},
		Habits:     []domlearn.Entry{},
		Facts:      []domlearn.Entry{},
		Superseded: []domlearn.Entry{},
	}
	for i := range all {
		e := all[i]
		if e.SourceThreadID != "" {
			e.SourceWorkspaceID = threadWS[e.SourceThreadID]
		}
		if e.Supersedes != "" {
			e.SupersededTitle = titles[e.Supersedes]
		}
		if e.Status == domlearn.StatusRetired {
			ov.Superseded = append(ov.Superseded, e)
			continue
		}
		if e.Type == domlearn.TypeHabit {
			ov.Habits = append(ov.Habits, e)
			if e.Status == domlearn.StatusActive || e.Status == domlearn.StatusNeedsReview {
				ov.Recent = append(ov.Recent, e)
			}
		} else {
			ov.Facts = append(ov.Facts, e)
		}
	}

	if q := strings.TrimSpace(query); q != "" {
		hits, hErr := s.db.SearchHybrid(ctx, q, s.queryVectorFailOpen(ctx, q), learningdb.SearchOptions{
			WorkspaceID: workspaceID,
			Type:        domlearn.TypeFact,
			Statuses:    []domlearn.Status{domlearn.StatusActive, domlearn.StatusPullOnly, domlearn.StatusNeedsReview},
			Limit:       domlearn.MaxSearchResults,
		})
		if hErr == nil {
			filtered := make([]domlearn.Entry, 0, len(hits))
			for _, h := range hits {
				filtered = append(filtered, h.Entry)
			}
			// Dormant entries never enter the retrieval index. Match their text
			// only in this management view, so a search can also re-enable them.
			needle := strings.ToLower(q)
			for _, e := range ov.Facts {
				if e.Status == domlearn.StatusDormant && strings.Contains(strings.ToLower(e.Title+" "+e.Body), needle) {
					filtered = append(filtered, e)
				}
			}
			ov.Facts = filtered
		}
	}

	slices.SortFunc(ov.Recent, func(a, b domlearn.Entry) int {
		return strings.Compare(b.UpdatedAt, a.UpdatedAt)
	})
	if len(ov.Recent) > 8 {
		ov.Recent = ov.Recent[:8]
	}
	return ov, nil
}

// CreateEntry validates and persists a user-created habit or fact memory.
func (s *Service) CreateEntry(ctx context.Context, in CreateEntryInput) (domlearn.Entry, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return domlearn.Entry{}, errors.New("标题不能为空")
	}
	eType := in.Type
	if eType != domlearn.TypeHabit && eType != domlearn.TypeFact {
		eType = domlearn.TypeHabit
	}
	scope := in.Scope
	if scope != domlearn.ScopeGlobal && scope != domlearn.ScopeSkill && scope != domlearn.ScopeProject {
		if eType == domlearn.TypeFact && in.WorkspaceID != "" {
			scope = domlearn.ScopeProject
		} else {
			scope = domlearn.ScopeGlobal
		}
	}
	wsID := ""
	if scope == domlearn.ScopeProject {
		wsID = strings.TrimSpace(in.WorkspaceID)
		if wsID == "" {
			return domlearn.Entry{}, errors.New("仅本项目生效需要指定项目")
		}
	}
	skillID := ""
	if scope == domlearn.ScopeSkill {
		skillID = strings.TrimSpace(in.SkillID)
		if skillID == "" {
			return domlearn.Entry{}, errors.New("技能作用域需要指定技能")
		}
	}
	body := strings.TrimSpace(in.Body)
	if body == "" {
		body = title
	}
	e := domlearn.Entry{
		ID:             domid.NewID(),
		Type:           eType,
		Scope:          scope,
		WorkspaceID:    wsID,
		SkillID:        skillID,
		Title:          title,
		Body:           body,
		Status:         domlearn.StatusActive,
		Activation:     activationFor(eType, scope, domlearn.StatusActive),
		Pinned:         in.Pinned,
		Origin:         domlearn.OriginManual,
		LastVerifiedAt: s.nowFn().Format("2006-01-02T15:04:05Z"),
		DormantKey:     domlearn.NormalizeDormantKey(eType, scope, skillID, wsID, title),
		Hints:          in.Hints,
	}
	e.InitStats()
	sf, err := s.fs.SaveEntry(e)
	if err != nil {
		return domlearn.Entry{}, err
	}
	if _, err := s.db.SyncFromFS(ctx, s.fs); err != nil {
		return domlearn.Entry{}, err
	}
	if e.Type == domlearn.TypeHabit {
		_ = s.enforceHabitCaps(ctx, e.WorkspaceID)
	}
	if settings, sErr := s.fs.LoadSettings(); sErr == nil {
		s.embedEntryBestEffort(ctx, settings, sf.Entry.ID, sf.SHA256, sf.Entry.Title+"\n"+sf.Entry.Body)
	}
	return sf.Entry, nil
}

// UpdateEntry modifies text, pin flag, scope, or active status.
func (s *Service) UpdateEntry(ctx context.Context, id string, patch UpdateEntryPatch) (domlearn.Entry, error) {
	e, _, err := s.fs.LoadEntry(id)
	if err != nil {
		return domlearn.Entry{}, learningdb.ErrNotFound
	}
	if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
		e.Title = strings.TrimSpace(*patch.Title)
	}
	if patch.Body != nil {
		e.Body = strings.TrimSpace(*patch.Body)
	}
	if patch.Scope != nil {
		nextScope := *patch.Scope
		if nextScope == domlearn.ScopeGlobal || nextScope == domlearn.ScopeSkill || nextScope == domlearn.ScopeProject {
			e.Scope = nextScope
			if nextScope == domlearn.ScopeGlobal {
				e.WorkspaceID = ""
				e.SkillID = ""
			}
		}
	}
	if patch.WorkspaceID != nil && e.Scope == domlearn.ScopeProject {
		e.WorkspaceID = strings.TrimSpace(*patch.WorkspaceID)
	}
	if patch.SkillID != nil && e.Scope == domlearn.ScopeSkill {
		e.SkillID = strings.TrimSpace(*patch.SkillID)
	}
	if patch.Pinned != nil {
		e.Pinned = *patch.Pinned
	}
	if patch.Reactivate != nil && *patch.Reactivate {
		e.Status = domlearn.StatusActive
		e.LastVerifiedAt = s.nowFn().Format("2006-01-02T15:04:05Z")
	}
	if patch.ClearReview != nil && *patch.ClearReview {
		e.Status = domlearn.StatusActive
		e.RecurrenceCount = 0
		e.LastVerifiedAt = s.nowFn().Format("2006-01-02T15:04:05Z")
	}
	e.Activation = activationFor(e.Type, e.Scope, e.Status)
	e.DormantKey = domlearn.NormalizeDormantKey(e.Type, e.Scope, e.SkillID, e.WorkspaceID, e.Title)
	sf, err := s.fs.SaveEntry(e)
	if err != nil {
		return domlearn.Entry{}, err
	}
	if _, err := s.db.SyncFromFS(ctx, s.fs); err != nil {
		return domlearn.Entry{}, err
	}
	if e.Type == domlearn.TypeHabit && e.Status == domlearn.StatusActive {
		_ = s.enforceHabitCaps(ctx, e.WorkspaceID)
	}
	return sf.Entry, nil
}

// RevokeEntry marks an entry dormant and stores its normalized dormant_key so
// background learning will not re-learn the same rejected rule.
func (s *Service) RevokeEntry(ctx context.Context, id string, reason domlearn.DormantReason) (domlearn.Entry, error) {
	e, _, err := s.fs.LoadEntry(id)
	if err != nil {
		return domlearn.Entry{}, learningdb.ErrNotFound
	}
	e.Status = domlearn.StatusDormant
	e.Activation = domlearn.ActivationQuery
	if e.DormantKey == "" {
		e.DormantKey = domlearn.NormalizeDormantKey(e.Type, e.Scope, e.SkillID, e.WorkspaceID, e.Title)
	}
	if reason != "" {
		e.DormantReason = reason
	}
	sf, err := s.fs.SaveEntry(e)
	if err != nil {
		return domlearn.Entry{}, err
	}
	if _, err := s.db.SyncFromFS(ctx, s.fs); err != nil {
		return domlearn.Entry{}, err
	}
	return sf.Entry, nil
}

// RestoreEntry restores a retired/superseded version (retiring the replacement)
// or reactivates a pull_only/dormant entry.
func (s *Service) RestoreEntry(ctx context.Context, id string) (domlearn.Entry, error) {
	e, _, err := s.fs.LoadEntry(id)
	if err != nil {
		return domlearn.Entry{}, learningdb.ErrNotFound
	}
	// If this entry was replaced by a newer one, retire the replacement cleanly.
	if e.SupersededBy != "" {
		if newer, _, nErr := s.fs.LoadEntry(e.SupersededBy); nErr == nil && newer.Status == domlearn.StatusActive {
			newer.Status = domlearn.StatusRetired
			newer.Activation = domlearn.ActivationQuery
			newer.SupersededBy = e.ID
			_, _ = s.fs.SaveEntry(newer)
		}
		e.SupersededBy = ""
	}
	e.Status = domlearn.StatusActive
	e.Activation = activationFor(e.Type, e.Scope, e.Status)
	e.DormantReason = ""
	e.LastVerifiedAt = s.nowFn().Format("2006-01-02T15:04:05Z")
	sf, err := s.fs.SaveEntry(e)
	if err != nil {
		return domlearn.Entry{}, err
	}
	if _, err := s.db.SyncFromFS(ctx, s.fs); err != nil {
		return domlearn.Entry{}, err
	}
	return sf.Entry, nil
}

// Settings returns the persisted device-wide learning settings (API key omitted).
func (s *Service) Settings() (domlearn.LearningSettings, error) {
	return s.fs.LoadSettings()
}

// UpdateSettings validates and persists learning settings to learning-settings.json.
func (s *Service) UpdateSettings(ctx context.Context, patch SettingsPatch) (domlearn.LearningSettings, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	cur, err := s.fs.LoadSettings()
	if err != nil {
		return cur, err
	}
	if patch.AutoLearningDisabled != nil {
		cur.AutoLearningDisabled = *patch.AutoLearningDisabled
	}
	if patch.LearnerAgentID != nil {
		cur.LearnerAgentID = strings.TrimSpace(*patch.LearnerAgentID)
	}
	if patch.DailyTokenLimit != nil {
		if *patch.DailyTokenLimit < 0 || *patch.DailyTokenLimit > 1_000_000_000 {
			return cur, errors.New("每日 Token 上限无效")
		}
		cur.DailyTokenLimit = *patch.DailyTokenLimit
	}
	if patch.Embedding != nil {
		ep := patch.Embedding
		if ep.Enabled != nil {
			cur.Embedding.Enabled = *ep.Enabled
		}
		if ep.Endpoint != nil {
			cur.Embedding.Endpoint = strings.TrimSpace(*ep.Endpoint)
		}
		if ep.Model != nil {
			cur.Embedding.Model = strings.TrimSpace(*ep.Model)
		}
		if ep.ClearAPIKey != nil && *ep.ClearAPIKey {
			cur.Embedding.APIKey = ""
		} else if ep.APIKey != nil && strings.TrimSpace(*ep.APIKey) != "" {
			cur.Embedding.APIKey = strings.TrimSpace(*ep.APIKey)
		}
		cur.Embedding.HasAPIKey = cur.Embedding.APIKey != ""
	}
	if err := s.fs.SaveSettings(cur); err != nil {
		return cur, err
	}
	resuming := patch.AutoLearningDisabled != nil && !cur.AutoLearningDisabled
	if resuming || (cur.Embedding.Enabled && strings.TrimSpace(cur.Embedding.Endpoint) != "") {
		s.Notify()
	}
	return cur, nil
}

// TestEmbedding probes an explicit (or saved) external HTTP embedding config.
func (s *Service) TestEmbedding(ctx context.Context, cfg domlearn.EmbeddingConfig) embedding.TestResult {
	if cfg.APIKey == "" {
		if saved, err := s.fs.LoadSettings(); err == nil && saved.Embedding.Endpoint == cfg.Endpoint {
			cfg.APIKey = saved.Embedding.APIKey
		}
	}
	return s.embed.Test(ctx, cfg)
}

// Rebuild performs a full sync from Markdown truth storage into learning.sqlite.
func (s *Service) Rebuild(ctx context.Context) ([]domlearn.FileDiagnostic, error) {
	return s.db.SyncFromFS(ctx, s.fs)
}

// OnWorkspaceDeleted cascades deletion of project-scoped habits, memories,
// and SQLite index rows when a workspace is removed.
func (s *Service) OnWorkspaceDeleted(ctx context.Context, workspaceID string) {
	if s == nil || workspaceID == "" {
		return
	}
	_ = s.fs.DeleteWorkspace(workspaceID)
	_ = s.db.DeleteWorkspace(ctx, workspaceID)
}
