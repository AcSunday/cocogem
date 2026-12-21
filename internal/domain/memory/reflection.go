package memory

// ReflectionTrigger enumerates supported events that enqueue async reflection.
type ReflectionTrigger string

const (
	TriggerUserCorrection  ReflectionTrigger = "user_correction"
	TriggerReworkToPass    ReflectionTrigger = "rework_to_pass"
	TriggerRepeatedFailure ReflectionTrigger = "repeated_failure"
)

// DefaultReflectionDailyBudget is the per-workspace daily cap for reflection jobs.
const DefaultReflectionDailyBudget = 6

// MaxReflectionDailyBudget bounds per-workspace daily reflection jobs.
const MaxReflectionDailyBudget = 100

// ReflectionPayload holds immutable event evidence copied at enqueue time.
type ReflectionPayload struct {
	WorkspaceID    string   `json:"workspace_id"`
	ThreadID       string   `json:"thread_id,omitempty"`
	TaskID         string   `json:"task_id,omitempty"`
	TaskRevision   int      `json:"task_revision,omitempty"`
	RunID          string   `json:"run_id,omitempty"`
	MessageID      string   `json:"message_id,omitempty"`
	MemoryID       string   `json:"memory_id,omitempty"`
	FailureKind    string   `json:"failure_kind,omitempty"`
	Summary        string   `json:"summary"`
	CorrectionNote string   `json:"correction_note,omitempty"`
	EvidenceRefs   []string `json:"evidence_refs,omitempty"`
	Hints          []string `json:"hints,omitempty"`
	RootTaskIDs    []string `json:"root_task_ids,omitempty"`
	ExpectedKind   string   `json:"expected_kind,omitempty"`
}

// ReflectionJob tracks one asynchronous reflection extraction task.
type ReflectionJob struct {
	ID             string            `json:"id"`
	WorkspaceID    string            `json:"workspace_id"`
	TriggerType    ReflectionTrigger `json:"trigger_type"`
	DedupeKey      string            `json:"dedupe_key"`
	Status         string            `json:"status"`
	Attempts       int               `json:"attempts"`
	LeaseOwner     string            `json:"-"`
	LeaseEpoch     int               `json:"-"`
	LeaseExpiresAt string            `json:"-"`
	MemoryID       string            `json:"memory_id,omitempty"`
	LastError      string            `json:"last_error,omitempty"`
	CreatedAt      string            `json:"created_at"`
	UpdatedAt      string            `json:"updated_at"`
	FinishedAt     string            `json:"finished_at,omitempty"`
	Payload        ReflectionPayload `json:"payload"`
}

// ReflectionDraft is a read-only extraction result ready to become a proposed memory.
type ReflectionDraft struct {
	Kind        string
	Topic       string
	Body        string
	AppliesWhen string
	Hints       []string
}
