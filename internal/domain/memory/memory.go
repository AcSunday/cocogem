// Package memory defines immutable, scoped knowledge revisions and review commands.
package memory

import "errors"

var ErrGeneration = errors.New("memory generation changed")

type Proposal struct {
	RequestID       string   `json:"request_id"`
	WorkspaceIDs    []string `json:"workspace_ids,omitempty"`
	Scope           string   `json:"scope"`
	MemberID        string   `json:"member_id,omitempty"`
	Kind            string   `json:"kind"`
	Topic           string   `json:"topic"`
	Body            string   `json:"body"`
	AppliesWhen     string   `json:"applies_when,omitempty"`
	Hints           []string `json:"hints,omitempty"`
	Hard            bool     `json:"hard,omitempty"`
	ExpiresAt       string   `json:"expires_at,omitempty"`
	SourceMessageID string   `json:"source_message_id,omitempty"`
	SourceThreadID  string   `json:"source_thread_id,omitempty"`
	RecipientIDs    []string `json:"recipient_ids,omitempty"`
}

type Entry struct {
	CurrentRevision int      `json:"current_revision,omitempty"`
	CleanupPending  bool     `json:"cleanup_pending,omitempty"`
	ID              string   `json:"id"`
	Revision        int      `json:"revision"`
	Generation      int      `json:"generation"`
	WorkspaceID     string   `json:"workspace_id"`
	WorkspaceIDs    []string `json:"workspace_ids,omitempty"`
	Scope           string   `json:"scope"`
	MemberID        string   `json:"member_id,omitempty"`
	Kind            string   `json:"kind"`
	Topic           string   `json:"topic"`
	Body            string   `json:"body"`
	AppliesWhen     string   `json:"applies_when,omitempty"`
	Hints           []string `json:"hints,omitempty"`
	Hard            bool     `json:"hard,omitempty"`
	ExpiresAt       string   `json:"expires_at,omitempty"`
	SourceMessageID string   `json:"source_message_id,omitempty"`
	SourceThreadID  string   `json:"source_thread_id,omitempty"`
	RecipientIDs    []string `json:"recipient_ids,omitempty"`
	Status          string   `json:"status"`
	EvidenceGrade   string   `json:"evidence_grade"`
	Digest          string   `json:"digest"`
	CreatedAt       string   `json:"created_at"`
	AuthorID        string   `json:"author_id"`
	MatchReason     string   `json:"match_reason,omitempty"`
}

type Decision struct {
	Correction    *Correction `json:"correction,omitempty"`
	ConfirmForget bool        `json:"confirm_forget,omitempty"`
	Action        string      `json:"action"`
	RequestID     string      `json:"request_id"`
	Digest        string      `json:"digest"`
	Revision      int         `json:"revision"`
	Reason        string      `json:"reason,omitempty"`
}

type Correction struct {
	Topic       string   `json:"topic"`
	Body        string   `json:"body"`
	AppliesWhen string   `json:"applies_when,omitempty"`
	Hints       []string `json:"hints,omitempty"`
	ExpiresAt   string   `json:"expires_at,omitempty"`
}

type LearningSettings struct {
	MemoryEnabled         bool `json:"memory_enabled"`
	ReflectionEnabled     bool `json:"reflection_enabled"`
	ReflectionDailyBudget int  `json:"reflection_daily_budget"`
}

type Query struct {
	Kinds                                                 []string
	Text, Kind, Status, MemberID, Cursor, SourceMessageID string
	Limit                                                 int
}

type Page struct {
	AffectedThreads int     `json:"affected_threads"`
	AffectedRuns    int     `json:"affected_runs"`
	Items           []Entry `json:"items"`
	NextCursor      string  `json:"next_cursor,omitempty"`
	Partial         bool    `json:"partial"`
}
