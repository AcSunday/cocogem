// Package conversation defines pure thread, message, source, artifact, delivery
// and replay event domain entities.
package conversation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/id"
)

// Thread is a shared, ordered conversation within one workspace. Status fields
// are a read projection of this thread's latest run, not persisted body fields.
// A soft-deleted thread keeps its identity and full history until purge.
type Thread struct {
	ID                 string   `json:"id"`
	WorkspaceID        string   `json:"workspace_id"`
	Title              string   `json:"title"`
	AgentIDs           []string `json:"agent_ids"`
	CoordinatorID      string   `json:"coordinator_id"`
	TaskID             string   `json:"task_id,omitempty"`
	ContinuityScopeID  string   `json:"continuity_scope_id,omitempty"`
	Internal           bool     `json:"internal,omitempty"`
	Revision           int      `json:"revision"`
	UpdatedAt          string   `json:"updated_at"`
	DeletedAt          string   `json:"deleted_at,omitempty"`
	PurgeAt            string   `json:"purge_at,omitempty"`
	LastRunID          string   `json:"last_run_id,omitempty"`
	LastRunStatus      string   `json:"last_run_status,omitempty"`
	ActiveRunID        string   `json:"active_run_id,omitempty"`
	ActiveRunStatus    string   `json:"active_run_status,omitempty"`
	PendingPermissions int      `json:"pending_permissions,omitempty"`
	OpenQuestions      int      `json:"open_questions,omitempty"`
	TaskStatus         string   `json:"task_status,omitempty"`
	TaskWaitingReason  string   `json:"task_waiting_reason,omitempty"`
	Unread             bool     `json:"unread,omitempty"`
}

// ArtifactRef identifies an immutable version, not whichever version is newest.
type ArtifactRef struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

// Delivery is the authoritative final result of a successful run.
type Delivery struct {
	MessageIDs   []string      `json:"message_ids"`
	ArtifactRefs []ArtifactRef `json:"artifact_refs"`
}

// Message is one stable timeline item, updated while streaming. Model fields
// snapshot the producing attempt so later configuration edits cannot relabel it.
type Message struct {
	ID               string   `json:"id"`
	ThreadID         string   `json:"thread_id"`
	RunID            string   `json:"run_id"`
	StepID           string   `json:"step_id"`
	AttemptID        string   `json:"attempt_id,omitempty"`
	AgentID          string   `json:"agent_id"`
	AgentName        string   `json:"agent_name"`
	Model            string   `json:"model,omitempty"`
	ResolvedModel    string   `json:"resolved_model,omitempty"`
	Role             string   `json:"role"`
	Content          string   `json:"content"`
	ContentFormat    string   `json:"content_format,omitempty"`
	ContentBytes     int      `json:"content_bytes,omitempty"`
	ContentTruncated bool     `json:"content_truncated,omitempty"`
	Status           string   `json:"status"`
	Audience         string   `json:"audience,omitempty"`
	VisibleTo        []string `json:"visible_to,omitempty"`
	BlindBatchID     string   `json:"blind_batch_id,omitempty"`
	UnsealedAt       string   `json:"unsealed_at,omitempty"`
	CreatedAt        string   `json:"created_at"`
}

// AudienceMeta returns the message's visibility boundary.
func (m Message) AudienceMeta() AudienceMeta {
	return AudienceMeta{
		Audience:     m.Audience,
		VisibleTo:    m.VisibleTo,
		BlindBatchID: m.BlindBatchID,
		UnsealedAt:   m.UnsealedAt,
	}
}

// VisibleToMember reports whether memberID may observe this message.
func (m Message) VisibleToMember(memberID string) bool {
	return m.AudienceMeta().VisibleToMember(memberID)
}

// ApplyAudience copies normalized audience visibility fields onto the message.
func (m *Message) ApplyAudience(meta AudienceMeta) {
	m.Audience = meta.Audience
	m.VisibleTo = slices.Clone(meta.VisibleTo)
	m.BlindBatchID = meta.BlindBatchID
	m.UnsealedAt = meta.UnsealedAt
}

// Format returns the stored format, with the legacy default made explicit.
func (m Message) Format() string {
	if m.ContentFormat == "" {
		return id.ContentFormatInline
	}
	return m.ContentFormat
}

// Source captures what was actually read; refreshing creates a new source.
type Source struct {
	ID              string   `json:"id"`
	WorkspaceID     string   `json:"workspace_id"`
	ThreadID        string   `json:"thread_id"`
	RunID           string   `json:"run_id"`
	Kind            string   `json:"kind"`
	Title           string   `json:"title"`
	URL             string   `json:"url"`
	Path            string   `json:"path"`
	StartLine       int      `json:"start_line"`
	EndLine         int      `json:"end_line"`
	SHA256          string   `json:"sha256"`
	Content         string   `json:"content"`
	CapturedAt      string   `json:"captured_at"`
	Truncated       bool     `json:"truncated"`
	ExitCode        int      `json:"exit_code,omitempty"`
	TimedOut        bool     `json:"timed_out,omitempty"`
	CaptureStepID   string   `json:"capture_step_id,omitempty"`
	ContentDigest   string   `json:"content_digest,omitempty"`
	OriginalContent string   `json:"original_content,omitempty"`
	OriginalDigest  string   `json:"original_digest,omitempty"`
	MediaType       string   `json:"media_type,omitempty"`
	FileSize        int      `json:"file_size,omitempty"`
	FileModifiedAt  string   `json:"file_modified_at,omitempty"`
	ParseStatus     string   `json:"parse_status,omitempty"`
	ParseError      string   `json:"parse_error,omitempty"`
	ParseQuality    string   `json:"parse_quality,omitempty"`
	ParserVersion   string   `json:"parser_version,omitempty"`
	SourceLocator   string   `json:"source_locator,omitempty"`
	Visibility      string   `json:"visibility,omitempty"`
	ExposureDigest  string   `json:"exposure_scope_digest,omitempty"`
	Audience        string   `json:"audience,omitempty"`
	VisibleTo       []string `json:"visible_to,omitempty"`
	BlindBatchID    string   `json:"blind_batch_id,omitempty"`
	UnsealedAt      string   `json:"unsealed_at,omitempty"`

	// TestReceipt exists only on test results captured by the host.
	TestReceipt *TestReceipt `json:"test_receipt,omitempty"`
}

// AudienceMeta returns the source's visibility boundary.
func (s Source) AudienceMeta() AudienceMeta {
	return AudienceMeta{
		Audience:     s.Audience,
		VisibleTo:    s.VisibleTo,
		BlindBatchID: s.BlindBatchID,
		UnsealedAt:   s.UnsealedAt,
	}
}

// VisibleToMember reports whether memberID may observe this source.
func (s Source) VisibleToMember(memberID string) bool {
	return s.AudienceMeta().VisibleToMember(memberID)
}

// ApplyAudience copies audience visibility fields onto the source without
// altering Source.Visibility (which belongs to DisclosureForSources).
func (s *Source) ApplyAudience(meta AudienceMeta) {
	s.Audience = meta.Audience
	s.VisibleTo = slices.Clone(meta.VisibleTo)
	s.BlindBatchID = meta.BlindBatchID
	s.UnsealedAt = meta.UnsealedAt
}

// SourceImport is an uploaded original and its bounded parse result.
type SourceImport struct {
	ID              string `json:"id"`
	WorkspaceID     string `json:"workspace_id"`
	ThreadID        string `json:"thread_id"`
	Kind            string `json:"kind"`
	Title           string `json:"title"`
	FileName        string `json:"file_name"`
	MediaType       string `json:"media_type"`
	Content         string `json:"content,omitempty"`
	ContentDigest   string `json:"content_digest,omitempty"`
	OriginalContent string `json:"original_content,omitempty"`
	OriginalDigest  string `json:"original_digest"`
	SHA256          string `json:"sha256"`
	CapturedAt      string `json:"captured_at"`
	Truncated       bool   `json:"truncated"`
	StartLine       int    `json:"start_line"`
	EndLine         int    `json:"end_line"`
	ParseStatus     string `json:"parse_status"`
	ParseError      string `json:"parse_error,omitempty"`
	ParseQuality    string `json:"parse_quality,omitempty"`
	ParserVersion   string `json:"parser_version,omitempty"`
	SourceLocator   string `json:"source_locator,omitempty"`
	Visibility      string `json:"visibility"`
}

// DisclosureForSources derives the most restrictive visibility and an auditable
// digest without including source bodies or credentials.
func DisclosureForSources(sources []Source) (string, string) {
	visibility := "task_chain"
	if len(sources) > 0 {
		visibility = "project"
	}
	rank := map[string]int{"project": 0, "project-visible": 0, "task_chain": 1, "role": 2, "private": 3}
	type entry struct {
		ID         string `json:"id"`
		Digest     string `json:"digest"`
		Visibility string `json:"visibility"`
		Exposure   string `json:"exposure"`
	}
	entries := make([]entry, 0, len(sources))
	for _, source := range sources {
		current := source.Visibility
		if current == "" {
			current = "task_chain"
		}
		if rank[current] > rank[visibility] || rank[current] == 0 && current != "project" && current != "project-visible" {
			visibility = current
		}
		if rank[current] == 0 && current != "project" && current != "project-visible" {
			visibility = "private"
		}
		digest := source.ContentDigest
		if digest == "" {
			digest = source.SHA256
		}
		entries = append(entries, entry{ID: source.ID, Digest: digest, Visibility: current, Exposure: source.ExposureDigest})
	}
	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.ID, b.ID) })
	encoded, _ := json.Marshal(entries)
	sum := sha256.Sum256(encoded)
	return visibility, hex.EncodeToString(sum[:])
}

// Finding preserves evidence and disagreement in typed reports.
type Finding struct {
	Title     string   `json:"title"`
	Detail    string   `json:"detail"`
	Status    string   `json:"status"`
	Severity  string   `json:"severity,omitempty"`
	SourceIDs []string `json:"source_ids"`
}

// Artifact is a versioned deliverable; feedback is separate from its content.
type Artifact struct {
	ID             string         `json:"id"`
	Version        int            `json:"version"`
	Revision       int            `json:"revision"`
	ThreadID       string         `json:"thread_id"`
	RunID          string         `json:"run_id"`
	StepID         string         `json:"step_id"`
	Type           string         `json:"type"`
	Title          string         `json:"title"`
	Body           string         `json:"body"`
	Files          []ArtifactFile `json:"files,omitempty"`
	Findings       []Finding      `json:"findings"`
	SourceIDs      []string       `json:"source_ids"`
	Limitations    []string       `json:"limitations"`
	Feedback       string         `json:"feedback"`
	FeedbackAt     string         `json:"feedback_at"`
	Visibility     string         `json:"visibility,omitempty"`
	ExposureDigest string         `json:"exposure_scope_digest,omitempty"`
	Audience       string         `json:"audience,omitempty"`
	VisibleTo      []string       `json:"visible_to,omitempty"`
	BlindBatchID   string         `json:"blind_batch_id,omitempty"`
	UnsealedAt     string         `json:"unsealed_at,omitempty"`
	CreatedAt      string         `json:"created_at"`
}

// AudienceMeta returns the artifact's visibility boundary.
func (a Artifact) AudienceMeta() AudienceMeta {
	return AudienceMeta{
		Audience:     a.Audience,
		VisibleTo:    a.VisibleTo,
		BlindBatchID: a.BlindBatchID,
		UnsealedAt:   a.UnsealedAt,
	}
}

// VisibleToMember reports whether memberID may observe this artifact.
func (a Artifact) VisibleToMember(memberID string) bool {
	return a.AudienceMeta().VisibleToMember(memberID)
}

// ApplyAudience copies audience visibility fields onto the artifact.
func (a *Artifact) ApplyAudience(meta AudienceMeta) {
	a.Audience = meta.Audience
	a.VisibleTo = slices.Clone(meta.VisibleTo)
	a.BlindBatchID = meta.BlindBatchID
	a.UnsealedAt = meta.UnsealedAt
}

// ArtifactFile identifies immutable bytes captured before the deliverable commits.
type ArtifactFile struct {
	SourceID  string `json:"source_id"`
	Name      string `json:"name"`
	MediaType string `json:"media_type"`
	Size      int    `json:"size"`
	SHA256    string `json:"sha256"`
}

// Event is the provider-neutral, replayable envelope consumed by the UI.
type Event struct {
	SchemaVersion int             `json:"schema_version"`
	RunID         string          `json:"run_id"`
	Seq           int64           `json:"seq"`
	Type          string          `json:"type"`
	OccurredAt    string          `json:"occurred_at"`
	StepID        string          `json:"step_id,omitempty"`
	AgentID       string          `json:"agent_id,omitempty"`
	Data          json.RawMessage `json:"data"`
}
