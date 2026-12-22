package memory

type Use struct {
	RunID           string `json:"run_id"`
	StepID          string `json:"step_id"`
	AttemptID       string `json:"attempt_id"`
	MemberID        string `json:"member_id"`
	MemoryID        string `json:"memory_id"`
	Revision        int    `json:"revision"`
	Event           string `json:"event"`
	Channel         string `json:"channel"`
	CreatedAt       string `json:"created_at"`
	CallKey         string `json:"call_key,omitempty"`
	Offset          int    `json:"offset,omitempty"`
	Length          int    `json:"length,omitempty"`
	Dispatch        int    `json:"dispatch,omitempty"`
	Topic           string `json:"topic,omitempty"`
	MatchReason     string `json:"match_reason,omitempty"`
	Reason          string `json:"reason,omitempty"`
	SourceMessageID string `json:"source_message_id,omitempty"`
	SourceThreadID  string `json:"source_thread_id,omitempty"`
	OutputRef       string `json:"output_ref,omitempty"`
	EvidenceGrade   string `json:"evidence_grade,omitempty"`
	Scope           string `json:"scope,omitempty"`
	Excerpt         string `json:"excerpt,omitempty"`
	Digest          string `json:"digest,omitempty"`
}

type QueryReceipt struct {
	CreatedAt    string   `json:"created_at"`
	Trigger      string   `json:"trigger,omitempty"`
	MethodDigest string   `json:"method_digest,omitempty"`
	AttemptID    string   `json:"attempt_id"`
	LogicalStep  string   `json:"logical_step"`
	Key          string   `json:"key"`
	Parent       string   `json:"parent,omitempty"`
	Mode         string   `json:"mode"`
	Version      string   `json:"version"`
	Digest       string   `json:"digest"`
	Cutoff       string   `json:"cutoff"`
	Hits         []string `json:"hits,omitempty"`
	Tokens       int      `json:"tokens"`
	ElapsedMS    int64    `json:"elapsed_ms"`
	Stop         string   `json:"stop,omitempty"`
	Partial      bool     `json:"partial,omitempty"`
}
