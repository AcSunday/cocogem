package context

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// Handoff records exact committed inputs shared with a dependent step.
type Handoff struct {
	ContextRefs  []string                     `json:"context_refs,omitempty"`
	FromSteps    []string                     `json:"from_steps"`
	ToStep       string                       `json:"to_step"`
	ToAgentID    string                       `json:"to_agent_id"`
	Instruction  string                       `json:"instruction"`
	OriginalTask string                       `json:"original_task"`
	Messages     []domconv.Message            `json:"messages"`
	Artifacts    []domconv.Artifact           `json:"artifacts"`
	SourceIDs    []string                     `json:"source_ids"`
	MessageRefs  []string                     `json:"message_refs,omitempty"`
	ArtifactRefs []domconv.ArtifactRef        `json:"artifact_refs,omitempty"`
	Digests      map[string]string            `json:"digests,omitempty"`
	Structured   map[string]StructuredPreview `json:"structured_previews,omitempty"`
}

const (
	handoffArtifactBudget = 4096
	handoffFindingSources = 8
)

// StructuredPreview summarizes omitted structured artifact detail and names the
// exact read_context retrieval call for the complete deliverable.
type StructuredPreview struct {
	PreviewOmitted   bool   `json:"preview_omitted"`
	FindingsTotal    int    `json:"findings_total"`
	LimitationsTotal int    `json:"limitations_total"`
	SourceIDsTotal   int    `json:"source_ids_total"`
	ContentSHA256    string `json:"content_sha256"`
	Retrieve         string `json:"retrieve"`
}

// ShortTaskResult bounds a committed body for an inline preview while keeping
// both head and tail.
func ShortTaskResult(value string) string {
	const limit = 6000
	if len(value) <= limit {
		return value
	}
	head := limit * 2 / 5
	tail := limit - head
	for head > 0 && !utf8.RuneStart(value[head]) {
		head--
	}
	start := len(value) - tail
	for start < len(value) && !utf8.RuneStart(value[start]) {
		start++
	}
	omitted := len(value) - head - (len(value) - start)
	return value[:head] +
		fmt.Sprintf("\n[...省略 %d 字节，中间部分不是已读证据；请用 read_context（消息/产物版本）或 read_source（捕获来源）翻阅原件...]\n", omitted) +
		value[start:]
}

// CanonicalArtifact renders only the immutable deliverable content.
func CanonicalArtifact(a domconv.Artifact) string {
	value := struct {
		Type        string            `json:"type"`
		Title       string            `json:"title"`
		Body        string            `json:"body"`
		Findings    []domconv.Finding `json:"findings"`
		SourceIDs   []string          `json:"source_ids"`
		Limitations []string          `json:"limitations"`
	}{a.Type, a.Title, a.Body, a.Findings, a.SourceIDs, a.Limitations}
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

// ArtifactDigest computes the canonical raw-bytes SHA-256 of an artifact.
func ArtifactDigest(a domconv.Artifact) string {
	return domid.ContentDigestString(CanonicalArtifact(a))
}

// SplitArtifactRef splits "<id>@<version>" into its ID and version (0 if absent).
func SplitArtifactRef(ref string) (string, int) {
	id := ref
	version := 0
	if at := strings.LastIndexByte(ref, '@'); at > 0 {
		id = ref[:at]
		_, _ = fmt.Sscanf(ref[at+1:], "%d", &version)
	}
	return id, version
}

// BoundHandoffArtifact produces a bounded preview of an artifact for upstream handoff.
func BoundHandoffArtifact(artifact domconv.Artifact) (domconv.Artifact, *StructuredPreview) {
	preview := artifact
	preview.Body = ShortTaskResult(artifact.Body)
	preview.Findings, preview.Limitations, preview.SourceIDs = nil, nil, nil
	budget := handoffArtifactBudget
	truncated := false
	for _, finding := range artifact.Findings {
		item := finding
		if len(item.SourceIDs) > handoffFindingSources {
			item.SourceIDs = slices.Clone(item.SourceIDs[:handoffFindingSources])
			truncated = true
		}
		overhead := len(item.Title) + len(item.Status) + len(item.Severity) + 64
		for _, id := range item.SourceIDs {
			overhead += len(id) + 3
		}
		room := budget - overhead
		if room <= 0 {
			truncated = true
			break
		}
		cut := false
		if len(item.Detail) > room {
			item.Detail = TrimBytes(item.Detail, room) + "…"
			truncated, cut = true, true
		}
		budget -= overhead + len(item.Detail)
		preview.Findings = append(preview.Findings, item)
		if cut {
			break
		}
	}
	for _, limitation := range artifact.Limitations {
		room := budget - 3
		if room <= 0 {
			truncated = true
			break
		}
		item := limitation
		cut := false
		if len(item) > room {
			item = TrimBytes(item, room) + "…"
			truncated, cut = true, true
		}
		budget -= len(item) + 3
		preview.Limitations = append(preview.Limitations, item)
		if cut {
			break
		}
	}
	for _, id := range artifact.SourceIDs {
		size := len(id) + 3
		if size > budget {
			truncated = true
			break
		}
		budget -= size
		preview.SourceIDs = append(preview.SourceIDs, id)
	}
	if !truncated {
		return preview, nil
	}
	marker := StructuredPreview{
		PreviewOmitted:   true,
		FindingsTotal:    len(artifact.Findings),
		LimitationsTotal: len(artifact.Limitations),
		SourceIDsTotal:   len(artifact.SourceIDs),
		ContentSHA256:    ArtifactDigest(artifact),
		Retrieve:         fmt.Sprintf("read_context kind=artifact id=%s version=%d field=artifact_json; follow next_cursor for the complete findings, source IDs and limitations", artifact.ID, artifact.Version),
	}
	return preview, &marker
}

// AddHandoffArtifact attaches a bounded artifact preview and optional truncation marker.
func AddHandoffArtifact(handoff *Handoff, artifact domconv.Artifact) {
	preview, marker := BoundHandoffArtifact(artifact)
	handoff.Artifacts = append(handoff.Artifacts, preview)
	if marker == nil {
		return
	}
	if handoff.Structured == nil {
		handoff.Structured = map[string]StructuredPreview{}
	}
	handoff.Structured[fmt.Sprintf("%s@%d", artifact.ID, artifact.Version)] = *marker
}

// PrepareHandoff collects committed upstream step messages, artifacts and source IDs.
func PrepareHandoff(step domexec.Step, task string, messages []domconv.Message, artifacts []domconv.Artifact, sources []domconv.Source) Handoff {
	h := Handoff{
		FromSteps:    slices.Clone(step.DependsOn),
		ToStep:       step.ID,
		ToAgentID:    step.AgentID,
		Instruction:  step.Instruction,
		OriginalTask: task,
		Messages:     []domconv.Message{},
		Artifacts:    []domconv.Artifact{},
		SourceIDs:    []string{},
	}
	for _, message := range messages {
		if message.RunID == step.RunID && message.Status == "completed" && slices.Contains(step.DependsOn, message.StepID) && message.VisibleToMember(step.AgentID) {
			message.Content = ShortTaskResult(message.Content)
			h.Messages = append(h.Messages, message)
		}
	}
	for _, artifact := range artifacts {
		if artifact.RunID == step.RunID && slices.Contains(step.DependsOn, artifact.StepID) && artifact.VisibleToMember(step.AgentID) {
			AddHandoffArtifact(&h, artifact)
		}
	}
	for _, source := range sources {
		if source.VisibleToMember(step.AgentID) && !slices.Contains(h.SourceIDs, source.ID) {
			h.SourceIDs = append(h.SourceIDs, source.ID)
		}
	}
	return h
}

// AddReferencedInputs preserves exact explicitly selected inputs beyond the recent history window.
func AddReferencedInputs(tx *store.Tx, step domexec.Step, threadID string, handoff *Handoff) error {
	if len(step.ContextRefs) == 0 {
		return nil
	}
	messages, err := tx.MessagesMetadata(threadID)
	if err != nil {
		return err
	}
	artifacts, err := tx.ArtifactsMetadata(threadID)
	if err != nil {
		return err
	}
	sources, err := tx.SourceMetadata(threadID)
	if err != nil {
		return err
	}
	handoff.ContextRefs = slices.Clone(step.ContextRefs)
	for _, ref := range step.ContextRefs {
		found := false
		id, version := SplitArtifactRef(ref)
		for _, m := range messages {
			if m.ID != ref || m.Status != "completed" || !m.VisibleToMember(step.AgentID) {
				continue
			}
			preview, err := tx.MessagePreview(m.ID, 6000)
			if err != nil {
				return err
			}
			found = true
			if !slices.ContainsFunc(handoff.Messages, func(old domconv.Message) bool { return old.ID == preview.ID }) {
				handoff.Messages = append(handoff.Messages, preview)
			}
		}
		if version > 0 {
			for _, a := range artifacts {
				if a.ID != id || a.Version != version || !a.VisibleToMember(step.AgentID) {
					continue
				}
				exact, err := tx.Artifact(a.ID, a.Version)
				if err != nil {
					return err
				}
				found = true
				if !slices.ContainsFunc(handoff.Artifacts, func(old domconv.Artifact) bool { return old.ID == exact.ID && old.Version == exact.Version }) {
					AddHandoffArtifact(handoff, exact)
				}
			}
		}
		for _, source := range sources {
			if source.ID == ref && source.VisibleToMember(step.AgentID) {
				found = true
				if !slices.Contains(handoff.SourceIDs, source.ID) {
					handoff.SourceIDs = append(handoff.SourceIDs, source.ID)
				}
			}
		}
		if !found {
			return errors.New("referenced handoff input is no longer available")
		}
	}
	return nil
}

// SealHandoff adds exact refs and raw-bytes content digests without adding full bodies.
func SealHandoff(tx *store.Tx, handoff *Handoff) error {
	handoff.MessageRefs = []string{}
	handoff.ArtifactRefs = []domconv.ArtifactRef{}
	handoff.Digests = map[string]string{}
	for _, message := range handoff.Messages {
		digest, _, _, err := tx.MessageDigest(message.ID)
		if err != nil {
			return err
		}
		handoff.MessageRefs = append(handoff.MessageRefs, message.ID)
		handoff.Digests["message:"+message.ID] = digest
	}
	for _, artifact := range handoff.Artifacts {
		exact, err := tx.Artifact(artifact.ID, artifact.Version)
		if err != nil {
			return err
		}
		handoff.ArtifactRefs = append(handoff.ArtifactRefs, domconv.ArtifactRef{ID: artifact.ID, Version: artifact.Version})
		handoff.Digests[fmt.Sprintf("artifact:%s@%d", artifact.ID, artifact.Version)] = ArtifactDigest(exact)
	}
	for _, id := range handoff.SourceIDs {
		source, err := tx.Source(id)
		if err != nil {
			return err
		}
		handoff.Digests["source:"+id] = domid.ContentDigestString(source.Content)
	}
	return nil
}
