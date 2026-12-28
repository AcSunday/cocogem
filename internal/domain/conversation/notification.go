package conversation

// Notification is a persisted, cross-view inbox alert surfaced in the global drawer.
type Notification struct {
	ID            string              `json:"id"`
	Kind          string              `json:"kind"`
	Title         string              `json:"title"`
	Detail        string              `json:"detail"`
	Source        string              `json:"source"`
	WorkspaceID   string              `json:"workspace_id,omitempty"`
	ThreadID      string              `json:"thread_id,omitempty"`
	TaskID        string              `json:"task_id,omitempty"`
	ActionLabel   string              `json:"action_label,omitempty"`
	Target        *NotificationTarget `json:"target,omitempty"`
	EventType     string              `json:"event_type,omitempty"`
	Previous      bool                `json:"previous,omitempty"`
	MessageCursor string              `json:"message_cursor,omitempty"`
	Read          bool                `json:"read"`
	CreatedAt     string              `json:"created_at"`
}

// ValidNotificationKind reports whether kind is a supported notification severity/category.
func ValidNotificationKind(kind string) bool {
	switch kind {
	case "info", "warn", "ok", "gem", "cat":
		return true
	default:
		return false
	}
}

// NotificationTarget identifies the destination even when a task also has a thread.
type NotificationTarget struct {
	Type         string       `json:"type"`
	RunID        string       `json:"run_id,omitempty"`
	MessageID    string       `json:"message_id,omitempty"`
	Artifact     *ArtifactRef `json:"artifact,omitempty"`
	QuestionID   string       `json:"question_id,omitempty"`
	PermissionID string       `json:"permission_id,omitempty"`
	PRNumber     int          `json:"pr_number,omitempty"`
	LocalOnly    bool         `json:"local_only,omitempty"`
}

// ResultEvent is independent of the bounded inbox and never carries raw run input or output.
type ResultEvent struct {
	Cursor               int64              `json:"cursor,omitempty"`
	ID                   string             `json:"id"`
	Type                 string             `json:"type"`
	WorkspaceID          string             `json:"workspace_id"`
	ThreadID             string             `json:"thread_id,omitempty"`
	RootTaskID           string             `json:"root_task_id,omitempty"`
	TaskID               string             `json:"task_id,omitempty"`
	TaskRevision         int                `json:"task_revision,omitempty"`
	EvaluationGeneration int                `json:"evaluation_generation,omitempty"`
	CompletionID         string             `json:"completion_id,omitempty"`
	Summary              string             `json:"summary"`
	Action               string             `json:"action,omitempty"`
	Target               NotificationTarget `json:"target"`
	CreatedAt            string             `json:"created_at"`
}
