package conversation

// Notification is a persisted, cross-view inbox alert surfaced in the global drawer.
type Notification struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Detail      string `json:"detail"`
	Source      string `json:"source"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	ThreadID    string `json:"thread_id,omitempty"`
	TaskID      string `json:"task_id,omitempty"`
	ActionLabel string `json:"action_label,omitempty"`
	Read        bool   `json:"read"`
	CreatedAt   string `json:"created_at"`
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
