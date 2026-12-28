package task

// TaskProgress describes the current objective, including actions in its descendants.
type TaskProgress struct {
	Milestones      []TaskMilestone    `json:"milestones,omitempty"`
	Phase           string             `json:"phase"`
	Action          TaskProgressAction `json:"action"`
	Activity        string             `json:"activity,omitempty"`
	ActorID         string             `json:"actor_id,omitempty"`
	ActorName       string             `json:"actor_name,omitempty"`
	WaitingReason   string             `json:"waiting_reason,omitempty"`
	Decisions       int                `json:"decisions,omitempty"`
	CapturedSources int                `json:"captured_sources,omitempty"`
	Outcome         string             `json:"outcome,omitempty"`
	Limitation      string             `json:"limitation,omitempty"`
	Results         []TaskResult       `json:"results,omitempty"`
	Reviews         int                `json:"reviews,omitempty"`
	Approved        int                `json:"approved,omitempty"`
	OpenIssues      int                `json:"open_issues,omitempty"`
	IssueTaskID     string             `json:"issue_task_id,omitempty"`
	Issues          []TaskIssue        `json:"issues,omitempty"`
	Children        *TaskChildProgress `json:"children,omitempty"`
}

type TaskProgressAction struct {
	Kind          string `json:"kind"`
	TaskID        string `json:"task_id"`
	ThreadID      string `json:"thread_id,omitempty"`
	QuestionID    string `json:"question_id,omitempty"`
	BlockingScope string `json:"blocking_scope,omitempty"`
	Prompt        string `json:"prompt,omitempty"`
	Since         string `json:"since,omitempty"`
}

type TaskChildProgress struct {
	Settled   int `json:"settled"`
	Total     int `json:"total"`
	Delivered int `json:"delivered"`
	Accepted  int `json:"accepted"`
	Canceled  int `json:"canceled"`
}

type TaskResult struct {
	BaseBranch        string `json:"base_branch,omitempty"`
	PendingAcceptance bool   `json:"pending_acceptance,omitempty"`
	NeedsPush         bool   `json:"needs_push,omitempty"`
	TaskID            string `json:"task_id"`
	Kind              string `json:"kind"`
	Status            string `json:"status"`
	Title             string `json:"title,omitempty"`
	ArtifactID        string `json:"artifact_id,omitempty"`
	Version           int    `json:"version,omitempty"`
	PRNumber          int    `json:"pr_number,omitempty"`
	URL               string `json:"url,omitempty"`
}

type TaskIssue struct {
	ID       string          `json:"id"`
	TaskID   string          `json:"task_id"`
	Revision int             `json:"revision"`
	Status   string          `json:"status"`
	Category string          `json:"category"`
	Summary  string          `json:"summary"`
	OwnerID  string          `json:"owner_id,omitempty"`
	Evidence []IssueEvidence `json:"evidence"`
}

type IssueEvidence struct {
	ReviewerID   string `json:"reviewer_id"`
	ReviewerName string `json:"reviewer_name,omitempty"`
	Location     string `json:"location"`
	Evidence     string `json:"evidence"`
	Resolved     bool   `json:"resolved"`
}

type TaskMilestone struct {
	Kind      string `json:"kind"`
	At        string `json:"at,omitempty"`
	ActorName string `json:"actor_name,omitempty"`
}
