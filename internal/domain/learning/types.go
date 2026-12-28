// Package learning defines pure domain models, intent classifiers, secret
// redaction guards, and budget/cap invariants for Cocogem's personalized global
// RSI and long-term memory subsystem. Zero OS, HTTP, SQL, or image IO allowed.
package learning

// EntryType distinguishes user habits from factual memories.
type EntryType string

const (
	TypeHabit EntryType = "habit"
	TypeFact  EntryType = "fact"
)

// Scope defines where an entry applies.
type Scope string

const (
	ScopeGlobal  Scope = "global"
	ScopeSkill   Scope = "skill"
	ScopeProject Scope = "project"
)

// Status tracks an entry's lifecycle in Markdown frontmatter.
type Status string

const (
	StatusObserving   Status = "observing"
	StatusActive      Status = "active"
	StatusPullOnly    Status = "pull_only"
	StatusNeedsReview Status = "needs_review"
	StatusRetired     Status = "retired"
	StatusDormant     Status = "dormant"
)

// Activation controls how an entry reaches a member prompt.
type Activation string

const (
	ActivationAlwaysOn Activation = "always_on"
	ActivationScoped   Activation = "scoped"
	ActivationQuery    Activation = "query"
)

// Origin records how an entry entered the system.
type Origin string

const (
	OriginExplicitChat Origin = "explicit_chat"
	OriginInferred     Origin = "inferred"
	OriginManual       Origin = "manual"
	OriginMigrated     Origin = "migrated"
)

// DormantReason is the optional lightweight reason recorded on revoke/delete.
type DormantReason string

const (
	// Disabled entries stay in the management view so the user can re-enable them.
	DormantDisabled  DormantReason = "disabled"
	DormantNotNeeded DormantReason = "not_needed"
	DormantWrong     DormantReason = "wrong"
	DormantOneOff    DormantReason = "one_off"
	DormantOther     DormantReason = "other"
)

// Entry is the canonical representation of a Markdown habit or fact file.
// PresentedCount and AppliedCount are nil when StatsKnown is false so legacy
// or migrated records honestly report "unknown" instead of fake zeroes.
type Entry struct {
	ID                string        `json:"id"`
	Type              EntryType     `json:"type"`
	Scope             Scope         `json:"scope"`
	WorkspaceID       string        `json:"workspace_id,omitempty"`
	SkillID           string        `json:"skill_id,omitempty"`
	Title             string        `json:"title"`
	Body              string        `json:"body"`
	Status            Status        `json:"status"`
	Activation        Activation    `json:"activation"`
	Pinned            bool          `json:"pinned"`
	Origin            Origin        `json:"origin"`
	SourceWorkspaceID string        `json:"source_workspace_id,omitempty"`
	SourceThreadID    string        `json:"source_thread_id,omitempty"`
	SourceMessageID   string        `json:"source_message_id,omitempty"`
	CreatedAt         string        `json:"created_at"`
	UpdatedAt         string        `json:"updated_at"`
	LastVerifiedAt    string        `json:"last_verified_at,omitempty"`
	StatsKnown        bool          `json:"stats_known"`
	PresentedCount    *int          `json:"presented_count,omitempty"`
	AppliedCount      *int          `json:"applied_count,omitempty"`
	RecurrenceCount   int           `json:"recurrence_count"`
	SupersededBy      string        `json:"superseded_by,omitempty"`
	Supersedes        string        `json:"supersedes,omitempty"`
	SupersededTitle   string        `json:"superseded_title,omitempty"`
	DormantKey        string        `json:"dormant_key,omitempty"`
	DormantReason     DormantReason `json:"dormant_reason,omitempty"`
	Hints             []string      `json:"hints,omitempty"`
}

// IntPtr returns a pointer to n for honest optional counts.
func IntPtr(n int) *int { return &n }

// InitStats sets StatsKnown=true with zeroed counts for newly created entries.
func (e *Entry) InitStats() {
	z1, z2 := 0, 0
	e.StatsKnown = true
	e.PresentedCount = &z1
	e.AppliedCount = &z2
}

// PresentedValue returns the count and whether it is known.
func (e Entry) PresentedValue() (int, bool) {
	if !e.StatsKnown || e.PresentedCount == nil {
		return 0, false
	}
	return *e.PresentedCount, true
}

// AppliedValue returns the count and whether it is known.
func (e Entry) AppliedValue() (int, bool) {
	if !e.StatsKnown || e.AppliedCount == nil {
		return 0, false
	}
	return *e.AppliedCount, true
}

// EmbeddingConfig configures the optional external OpenAI/Ollama-compatible
// HTTP /v1/embeddings endpoint. Empty/disabled fails open to pure FTS5.
type EmbeddingConfig struct {
	Enabled   bool   `json:"enabled"`
	Endpoint  string `json:"endpoint,omitempty"`
	Model     string `json:"model,omitempty"`
	APIKey    string `json:"-"`
	HasAPIKey bool   `json:"has_api_key"`
}

// LearningSettings persists device-wide learning preferences outside learning.sqlite.
// DailyTokenLimit == 0 means unlimited (default); background learning still pauses
// when active runs are in flight or QuotaWaits detects quota pressure.
type LearningSettings struct {
	AutoLearningDisabled bool            `json:"auto_learning_disabled,omitempty"`
	LearnerAgentID       string          `json:"learner_agent_id,omitempty"`
	DailyTokenLimit      int             `json:"daily_token_limit"`
	Embedding            EmbeddingConfig `json:"embedding"`
}

// DefaultSettings returns the out-of-the-box defaults (unlimited daily token cap).
func DefaultSettings() LearningSettings {
	return LearningSettings{
		DailyTokenLimit: 0,
	}
}

// HasDailyLimit reports whether the user configured an explicit daily token cap.
func (s LearningSettings) HasDailyLimit() bool {
	return s.DailyTokenLimit > 0
}

// FileDiagnostic reports one isolated malformed Markdown file.
type FileDiagnostic struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

// LearningStatus summarizes the live learner state shown in the page header.
type LearningStatus struct {
	State            string           `json:"state"` // idle | learning | paused_quota | paused_budget | manual_only
	Label            string           `json:"label"`
	QuotaPaused      bool             `json:"quota_paused"`
	BudgetPaused     bool             `json:"budget_paused"`
	EmbeddingActive  bool             `json:"embedding_active"`
	PendingJobs      int              `json:"pending_jobs"`
	TodayTokensUsed  int64            `json:"today_tokens_used"`
	DailyTokenLimit  int              `json:"daily_token_limit"`
	SkillHabitCounts map[string]int   `json:"skill_habit_counts,omitempty"`
	ParseErrors      []FileDiagnostic `json:"parse_errors,omitempty"`
}

// SignalKind names the 4 supported background learning triggers.
type SignalKind string

const (
	SignalExplicitChat       SignalKind = "explicit_chat"
	SignalImplicitCorrection SignalKind = "implicit_correction"
	SignalReworkToPass       SignalKind = "rework_to_pass"
	SignalRepeatedFailure    SignalKind = "repeated_failure"
)

// Signal describes a captured learning candidate before queueing.
type Signal struct {
	Kind        SignalKind `json:"kind"`
	WorkspaceID string     `json:"workspace_id"`
	ThreadID    string     `json:"thread_id,omitempty"`
	MessageID   string     `json:"message_id,omitempty"`
	TaskID      string     `json:"task_id,omitempty"`
	RunID       string     `json:"run_id,omitempty"`
	FailureKind string     `json:"failure_kind,omitempty"`
	Summary     string     `json:"summary"`
	Note        string     `json:"note,omitempty"`
	RootTaskIDs []string   `json:"root_task_ids,omitempty"`
	DedupeKey   string     `json:"dedupe_key"`
}

// RecallAttribution represents one L1 citation attached to an assistant message.
// State strictly distinguishes "presented", "applied", and "unknown".
type RecallAttribution struct {
	EntryID           string    `json:"entry_id"`
	Type              EntryType `json:"type"`
	Scope             Scope     `json:"scope"`
	SkillID           string    `json:"skill_id,omitempty"`
	Title             string    `json:"title"`
	State             string    `json:"state"` // presented | applied | unknown
	Reason            string    `json:"reason,omitempty"`
	SourceWorkspaceID string    `json:"source_workspace_id,omitempty"`
	SourceThreadID    string    `json:"source_thread_id,omitempty"`
	SourceMessageID   string    `json:"source_message_id,omitempty"`
	MessageID         string    `json:"message_id,omitempty"`
	RunID             string    `json:"run_id,omitempty"`
	StepID            string    `json:"step_id,omitempty"`
}

// ChatReceipt is the L1 immediate confirmation shown when an explicit chat
// instruction is remembered as a habit.
type ChatReceipt struct {
	EntryID           string `json:"entry_id"`
	Title             string `json:"title"`
	Scope             Scope  `json:"scope"`
	SkillID           string `json:"skill_id,omitempty"`
	WorkspaceID       string `json:"workspace_id,omitempty"`
	SourceWorkspaceID string `json:"source_workspace_id,omitempty"`
	SourceThreadID    string `json:"source_thread_id,omitempty"`
	SourceMessageID   string `json:"source_message_id,omitempty"`
	Action            string `json:"action"` // created | superseded | updated
	SupersededID      string `json:"superseded_id,omitempty"`
	SupersededTitle   string `json:"superseded_title,omitempty"`
}

// SearchHit pairs one retrieved entry with its fusion rank score and match mode.
type SearchHit struct {
	Entry   Entry   `json:"entry"`
	Score   float64 `json:"score"`
	Matched string  `json:"matched"` // fts | hybrid | vector | like
}

// Job tracks one queued/completed learning analysis job in learning.sqlite.
type Job struct {
	ID          string     `json:"id"`
	DedupeKey   string     `json:"dedupe_key"`
	TriggerType SignalKind `json:"trigger_type"`
	WorkspaceID string     `json:"workspace_id"`
	ThreadID    string     `json:"thread_id,omitempty"`
	MessageID   string     `json:"message_id,omitempty"`
	RunID       string     `json:"run_id,omitempty"`
	TaskID      string     `json:"task_id,omitempty"`
	PayloadJSON string     `json:"payload_json"`
	Status      string     `json:"status"` // queued | running | succeeded | skipped | failed
	Attempts    int        `json:"attempts"`
	TokensUsed  int        `json:"tokens_used"`
	LastError   string     `json:"last_error,omitempty"`
	CreatedAt   string     `json:"created_at"`
	UpdatedAt   string     `json:"updated_at"`
	FinishedAt  string     `json:"finished_at,omitempty"`
}

// UsageEvent records one presented/applied/ignored event retained for 90 days.
type UsageEvent struct {
	ID        string `json:"id"`
	EntryID   string `json:"entry_id"`
	RunID     string `json:"run_id,omitempty"`
	StepID    string `json:"step_id,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	EventType string `json:"event_type"` // presented | applied | ignored
	Reason    string `json:"reason,omitempty"`
	CreatedAt string `json:"created_at"`
}

// UsageDaily tracks daily pure token usage (input_tokens + output_tokens).
type UsageDaily struct {
	Day          string `json:"day"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	RunsCount    int    `json:"runs_count"`
}
