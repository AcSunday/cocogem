package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/AcSunday/cocogem/internal/agent"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/nativecli"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/tools"

	// readScope freezes exactly what an attempt may retrieve. Hot items (current
	// upstream, explicit refs and inline recent history) carry eager digests; older
	// committed conversation history stays in a lightweight metadata-only frozen
	// archive whose digests are computed lazily on first read_context call so
	// buildReadScope never scans message_chunks under the SQLite write lock.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

type readScope struct {
	mu               sync.Mutex
	messages         map[string]scopedMessage
	artifacts        map[string][]scopedArtifact
	sources          map[string]scopedSource
	history          []string
	archiveMessages  map[string]archivedMessage
	archiveArtifacts map[string][]archivedArtifact
	historyCatalog   []historyCatalogEntry
	runArtifacts     map[string][]domconv.ArtifactRef
	deliveryMsgIDs   map[string]bool
}

type scopedSource struct {
	digest string
	ref    string
}

type scopedMessage struct {
	digest  string
	version int
	format  string
}

type scopedArtifact struct {
	version int
	digest  string
	typ     string
	title   string
}

type archivedMessage struct {
	contentBytes int
	format       string
	digest       string
}

type archivedArtifact struct {
	version int
	digest  string
	typ     string
	title   string
}

type historyCatalogEntry struct {
	id        string
	runID     string
	role      string
	agentID   string
	agentName string
	createdAt string
}

func (s *readScope) empty() bool {
	return len(s.messages) == 0 && len(s.artifacts) == 0 && len(s.archiveMessages) == 0 && len(s.archiveArtifacts) == 0
}

func (s *readScope) hasHistory() bool {
	return s != nil && len(s.historyCatalog) > 0
}

// buildReadScope records committed upstream messages/artifacts, explicit
// references, the selected inline window and a lightweight frozen archive of
// earlier committed conversation history. In-flight siblings, retry ancestors,
// promotion directives and other threads remain excluded by construction.
func buildReadScope(tx *store.Tx, run domexec.Run, step domexec.Step, historyIDs []string, sources []domconv.Source) (*readScope, error) {
	scope := &readScope{
		messages:         map[string]scopedMessage{},
		artifacts:        map[string][]scopedArtifact{},
		sources:          map[string]scopedSource{},
		history:          slices.Clone(historyIDs),
		archiveMessages:  map[string]archivedMessage{},
		archiveArtifacts: map[string][]archivedArtifact{},
		runArtifacts:     map[string][]domconv.ArtifactRef{},
		deliveryMsgIDs:   map[string]bool{},
	}
	messages, err := tx.MessagesMetadata(run.ThreadID)
	if err != nil {
		return nil, err
	}
	selectedHistory := map[string]bool{}
	for _, id := range historyIDs {
		selectedHistory[id] = true
	}
	runs, err := tx.Runs(run.ThreadID)
	if err != nil {
		return nil, err
	}
	retryAncestors := map[string]bool{}
	if run.RetryOfStepID != "" {
		for id := run.Input.RetryOfRunID; id != "" && !retryAncestors[id]; {
			prior, err := tx.Run(id)
			if err != nil || prior.ThreadID != run.ThreadID {
				return nil, errors.New("member retry history is unavailable")
			}
			retryAncestors[id] = true
			id = prior.Input.RetryOfRunID
		}
		for changed := true; changed; {
			changed = false
			for _, related := range runs {
				if related.ID != run.ID && !retryAncestors[related.ID] && retryAncestors[related.Input.RetryOfRunID] {
					retryAncestors[related.ID], changed = true, true
				}
			}
		}
	}
	promotionSteps := map[string]bool{}
	if run.TaskPromotionStepID != "" {
		promotionSteps[run.TaskPromotionStepID] = true
	}
	for _, prior := range runs {
		if prior.TaskPromotionStepID != "" {
			promotionSteps[prior.TaskPromotionStepID] = true
		}
	}
	explicitMessage := map[string]bool{}
	explicitArtifact := map[string]map[int]bool{}
	for _, ref := range step.ContextRefs {
		id, version := splitArtifactRef(ref)
		if version > 0 {
			if explicitArtifact[id] == nil {
				explicitArtifact[id] = map[int]bool{}
			}
			explicitArtifact[id][version] = true
			continue
		}
		explicitMessage[id] = true
	}
	for _, ref := range run.Input.ArtifactRefs {
		if ref.ID == "" || ref.Version <= 0 {
			continue
		}
		if explicitArtifact[ref.ID] == nil {
			explicitArtifact[ref.ID] = map[int]bool{}
		}
		explicitArtifact[ref.ID][ref.Version] = true
	}
	// The task-promotion step's message is a directive, not evidence: dependent
	// steps consume it for scheduling but may never read its content.
	planningRoot := run.TaskPromotionStepID
	dependencies := map[string]bool{}
	for _, id := range step.DependsOn {
		dependencies[id] = true
	}
	for _, message := range messages {
		if message.ThreadID != run.ThreadID || message.Status != "completed" || message.StepID == step.ID {
			continue
		}
		allowed := message.StepID != planningRoot && message.StepID != run.TaskPromotionStepID && (dependencies[message.StepID] || explicitMessage[message.ID] || selectedHistory[message.ID])
		if retryAncestors[message.RunID] && !explicitMessage[message.ID] {
			allowed = false
		}
		priorHistory := message.RunID != run.ID && !retryAncestors[message.RunID] && !promotionSteps[message.StepID]
		if priorHistory {
			scope.historyCatalog = append(scope.historyCatalog, historyCatalogEntry{
				id:        message.ID,
				runID:     message.RunID,
				role:      message.Role,
				agentID:   message.AgentID,
				agentName: message.AgentName,
				createdAt: message.CreatedAt,
			})
		}
		if allowed {
			digest, version, format, err := messageDigest(tx, message.ID)
			if err != nil {
				return nil, err
			}
			scope.messages[message.ID] = scopedMessage{digest: digest, version: version, format: format}
			continue
		}
		if priorHistory {
			scope.archiveMessages[message.ID] = archivedMessage{
				contentBytes: message.ContentBytes,
				format:       message.Format(),
			}
		}
	}
	slices.Reverse(scope.historyCatalog)
	// Hot deliveredRuns covers runs present in the inline window (for eager
	// artifactScopeIndex). Older succeeded runs keep their formal deliveries in
	// the lightweight frozen archive so list_history + read_context can still
	// inspect them after they slide out of inline history.
	deliveredRuns := map[string]domexec.Run{}
	archivedDeliveredRuns := map[string]domexec.Run{}
	selectedRunIDs := map[string]bool{}
	for _, message := range messages {
		if message.Status == "completed" && selectedHistory[message.ID] && message.RunID != run.ID {
			selectedRunIDs[message.RunID] = true
		}
	}
	for _, prior := range runs {
		if prior.ID == run.ID || prior.Status != "succeeded" || prior.Delivery == nil || retryAncestors[prior.ID] {
			continue
		}
		if len(prior.Delivery.ArtifactRefs) > 0 {
			scope.runArtifacts[prior.ID] = slices.Clone(prior.Delivery.ArtifactRefs)
		}
		for _, id := range prior.Delivery.MessageIDs {
			scope.deliveryMsgIDs[id] = true
		}
		archivedDeliveredRuns[prior.ID] = prior
		if selectedRunIDs[prior.ID] {
			for _, message := range messages {
				if message.RunID == prior.ID && selectedHistory[message.ID] && slices.Contains(prior.Delivery.MessageIDs, message.ID) {
					deliveredRuns[prior.ID] = prior
					break
				}
			}
		}
	}
	artifacts, err := tx.ArtifactsMetadata(run.ThreadID)
	if err != nil {
		return nil, err
	}
	for _, artifact := range artifacts {
		if artifact.ThreadID != run.ThreadID {
			continue
		}
		allowed := artifact.StepID != planningRoot && (dependencies[artifact.StepID] || explicitArtifact[artifact.ID][artifact.Version])
		if !allowed {
			if prior, ok := deliveredRuns[artifact.RunID]; ok && domexec.IsDeliveredArtifact(prior, artifact) {
				allowed = true
			}
		}
		if allowed {
			exact, err := tx.Artifact(artifact.ID, artifact.Version)
			if err != nil {
				return nil, err
			}
			scope.artifacts[artifact.ID] = append(scope.artifacts[artifact.ID], scopedArtifact{version: artifact.Version, digest: artifactDigest(exact), typ: artifact.Type, title: artifact.Title})
			continue
		}
		if prior, ok := archivedDeliveredRuns[artifact.RunID]; ok && !promotionSteps[artifact.StepID] && domexec.IsDeliveredArtifact(prior, artifact) {
			scope.archiveArtifacts[artifact.ID] = append(scope.archiveArtifacts[artifact.ID], archivedArtifact{
				version: artifact.Version,
				typ:     artifact.Type,
				title:   artifact.Title,
			})
		}
	}
	for id := range scope.artifacts {
		slices.SortFunc(scope.artifacts[id], func(a, b scopedArtifact) int { return a.version - b.version })
	}
	for id := range scope.archiveArtifacts {
		slices.SortFunc(scope.archiveArtifacts[id], func(a, b archivedArtifact) int { return a.version - b.version })
	}
	for _, source := range sources {
		digest, err := sourceDigest(tx, source)
		if err != nil {
			return nil, err
		}
		scope.sources[source.ID] = scopedSource{digest: digest, ref: sourceRef(source, digest)}
	}
	return scope, nil
}

// artifactScopeIndex names only the exact artifact versions frozen for this
// attempt, with bounded type/title metadata. Bodies stay out of the prompt;
// read_context pages them on demand.
func artifactScopeIndex(scope *readScope) string {
	if scope == nil || len(scope.artifacts) == 0 {
		return ""
	}
	type entry struct {
		id      string
		version int
		typ     string
		title   string
	}
	entries := []entry{}
	for id, versions := range scope.artifacts {
		for _, version := range versions {
			entries = append(entries, entry{id: id, version: version.version, typ: version.typ, title: version.title})
		}
	}
	slices.SortFunc(entries, func(a, b entry) int {
		if order := strings.Compare(a.id, b.id); order != 0 {
			return order
		}
		return a.version - b.version
	})
	const budget = 8192
	text := strings.Builder{}
	text.WriteString("\nReadable artifact versions frozen for this attempt (exact id@version; bodies are not inlined. Read one with read_context kind=artifact id=<id> version=<version> field=artifact_json, then follow next_cursor while has_more=true):\n")
	for i, entry := range entries {
		line := fmt.Sprintf("- %s@%d type=%s title=%q\n", entry.id, entry.version, boundedField(entry.typ, 40), boundedField(entry.title, 200))
		if text.Len()+len(line) > budget {
			fmt.Fprintf(&text, "- … %d more frozen artifact versions omitted from this index; their exact refs remain in the upstream handoff or get_task\n", len(entries)-i)
			break
		}
		text.WriteString(line)
	}
	return text.String()
}

// sourceRef binds a capture's immutable coordinates and content digest, never
// its random capture ID alone: a duplicate capture of the same bytes is not a
// new input.
func sourceRef(source domconv.Source, digest string) string {
	return fmt.Sprintf("source:%s:%d-%d:%s:%s:%s:%s", source.Kind, source.StartLine, source.EndLine, source.URL, source.Path, source.SHA256, digest)
}

func splitArtifactRef(ref string) (string, int) {
	id := ref
	version := 0
	if at := strings.LastIndexByte(ref, '@'); at > 0 {
		id = ref[:at]
		_, _ = fmt.Sscanf(ref[at+1:], "%d", &version)
	}
	return id, version
}

func contentDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// canonicalArtifact renders only the immutable deliverable content. IDs,
// version, revision, feedback and creation time are identity/audit fields, so
// an identical payload under a new UUID is not new progress.
func canonicalArtifact(a domconv.Artifact) string {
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

func artifactDigest(a domconv.Artifact) string { return contentDigest(canonicalArtifact(a)) }

// checkpointArtifactDigest is the progress digest: it hashes deliverable
// content, but rewrites every source UUID to its canonical capture reference
// (coordinates plus content hash). A same-content capture under a new UUID is
// therefore not new progress, while any real finding or limitation change is.
func checkpointArtifactDigest(tx *store.Tx, a domconv.Artifact) (string, error) {
	type finding struct {
		Title     string   `json:"title"`
		Detail    string   `json:"detail"`
		Status    string   `json:"status"`
		Severity  string   `json:"severity,omitempty"`
		SourceIDs []string `json:"source_ids"`
	}
	value := struct {
		Type        string    `json:"type"`
		Title       string    `json:"title"`
		Body        string    `json:"body"`
		Findings    []finding `json:"findings"`
		SourceIDs   []string  `json:"source_ids"`
		Limitations []string  `json:"limitations"`
	}{Type: a.Type, Title: a.Title, Body: a.Body, Limitations: a.Limitations}
	refs, err := canonicalSourceRefs(tx, a.SourceIDs)
	if err != nil {
		return "", err
	}
	value.SourceIDs = refs
	for _, f := range a.Findings {
		refs, err := canonicalSourceRefs(tx, f.SourceIDs)
		if err != nil {
			return "", err
		}
		value.Findings = append(value.Findings, finding{Title: f.Title, Detail: f.Detail, Status: f.Status, Severity: f.Severity, SourceIDs: refs})
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return contentDigest(string(encoded)), nil
}

func canonicalSourceRefs(tx *store.Tx, ids []string) ([]string, error) {
	refs := make([]string, 0, len(ids))
	for _, id := range ids {
		source, err := tx.Source(id)
		if err != nil {
			return nil, err
		}
		digest := source.ContentDigest
		if digest == "" {
			digest = contentDigest(source.Content)
		}
		refs = append(refs, sourceRef(source, digest))
	}
	sort.Strings(refs)
	return slices.Compact(refs), nil
}

// sourceDigest uses the capture-time digest when the metadata projection kept
// it, otherwise streams one exact capture from the store.
func sourceDigest(tx *store.Tx, source domconv.Source) (string, error) {
	if source.ContentDigest != "" {
		return source.ContentDigest, nil
	}
	exact, err := tx.Source(source.ID)
	if err != nil {
		return "", err
	}
	return contentDigest(exact.Content), nil
}

// messageDigest hashes one complete body without retaining it in memory.
func messageDigest(tx *store.Tx, id string) (string, int, string, error) {
	return tx.MessageDigest(id)
}

// readContext implements the workflow-owned bounded retrieval tool. Every
// call revalidates membership and the workspace root before reading.
func (e *Engine) readContext(ctx context.Context, run domexec.Run, step domexec.Step, scope *readScope, raw json.RawMessage) (string, error) {
	return e.readContextForAttempt(ctx, run, step, scope, raw, "")
}

func (e *Engine) readContextForAttempt(ctx context.Context, run domexec.Run, step domexec.Step, scope *readScope, raw json.RawMessage, attemptID string) (string, error) {
	var in struct {
		Kind     string `json:"kind"`
		ID       string `json:"id"`
		Version  int    `json:"version"`
		Field    string `json:"field"`
		Cursor   string `json:"cursor"`
		MaxBytes int    `json:"max_bytes"`
	}
	if err := tools.Decode(raw, &in); err != nil {
		return "", err
	}
	if in.Kind != "message" && in.Kind != "artifact" {
		return "", errors.New("read_context kind must be message or artifact")
	}
	field := in.Field
	if field == "" {
		field = "body"
	}
	if field != "body" && field != "artifact_json" {
		return "", errors.New("read_context field must be body or artifact_json")
	}
	if in.Kind == "message" && field != "body" {
		return "", errors.New("read_context field=artifact_json applies only to artifacts")
	}
	if in.Version < 0 {
		return "", errors.New("read_context version must be a positive integer when provided")
	}
	maxBytes := in.MaxBytes
	if maxBytes == 0 {
		maxBytes = domid.MaxTextPageBytes
	}
	if maxBytes < 1 || maxBytes > domid.MaxTextPageBytes {
		return "", fmt.Errorf("read_context max_bytes must be between 1 and %d", domid.MaxTextPageBytes)
	}
	if scope == nil {
		return "", errors.New("read_context has no frozen input scope")
	}
	var requestErr error
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		if err := e.validateMember(tx, run, step.AgentID); err != nil {
			requestErr = err
		}
		return nil
	}); err != nil {
		return "", err
	}
	if requestErr != nil {
		return "", requestErr
	}
	switch in.Kind {
	case "message":
		entry, ok := scope.messages[in.ID]
		fromArchive := false
		var archived archivedMessage
		if !ok {
			scope.mu.Lock()
			archived, fromArchive = scope.archiveMessages[in.ID]
			scope.mu.Unlock()
			if !fromArchive {
				return "", errors.New("message is outside this attempt's committed context")
			}
			entry = scopedMessage{digest: archived.digest, version: archived.contentBytes, format: archived.format}
		}
		var message domconv.Message
		var content string
		var absolute, total int
		var hasMore bool
		var nextCursor string
		if err := e.Store.Read(ctx, func(tx *store.Tx) error {
			var err error
			message, err = tx.MessageMeta(in.ID)
			if err != nil {
				return err
			}
			format := message.Format()
			total = message.ContentBytes
			if fromArchive && entry.digest == "" {
				if entry.version > 0 && total != entry.version {
					return errors.New("message content changed after this attempt was dispatched")
				}
				if format != entry.format {
					return errors.New("message content changed after this attempt was dispatched")
				}
				digest, version, resolvedFormat, digestErr := messageDigest(tx, in.ID)
				if digestErr != nil {
					return digestErr
				}
				if version != total || resolvedFormat != format {
					return errors.New("message content changed after this attempt was dispatched")
				}
				entry.digest = digest
				entry.version = version
				entry.format = resolvedFormat
				scope.mu.Lock()
				if cur, exists := scope.archiveMessages[in.ID]; exists {
					cur.digest = digest
					cur.contentBytes = version
					cur.format = resolvedFormat
					scope.archiveMessages[in.ID] = cur
				}
				scope.mu.Unlock()
			} else if total != entry.version || format != entry.format {
				return errors.New("message content changed after this attempt was dispatched")
			}
			seq, offset := 1, 0
			if in.Cursor != "" {
				value, decodeErr := decodeMessageCursor(in.Cursor)
				if decodeErr != nil {
					return decodeErr
				}
				// The cursor carries the digest computed for this immutable
				// body, so later pages never re-hash the whole message.
				if value.ID != in.ID || value.Format != format || value.Version != total || value.Digest != entry.digest {
					return errors.New("cursor belongs to another message version")
				}
				seq, offset = value.Seq, value.Offset
			} else if !fromArchive {
				digest, _, _, digestErr := messageDigest(tx, in.ID)
				if digestErr != nil {
					return digestErr
				}
				if digest != entry.digest {
					return errors.New("message content changed after this attempt was dispatched")
				}
			}
			var err2 error
			content, seq, offset, absolute, hasMore, err2 = tx.MessageWindow(in.ID, seq, offset, maxBytes)
			if err2 != nil {
				return err2
			}
			if hasMore {
				raw, _ := json.Marshal(messageCursor{ID: in.ID, Format: format, Version: total, Digest: entry.digest, Seq: seq, Offset: offset})
				nextCursor = base64.RawURLEncoding.EncodeToString(raw)
			}
			return nil
		}); err != nil {
			return "", err
		}
		if message.ThreadID != run.ThreadID || message.Status != "completed" {
			return "", errors.New("message is no longer committed in this conversation")
		}
		if err := e.recordAttemptExposure(ctx, attemptID, "message:"+message.ID+":"+entry.digest); err != nil {
			return "", err
		}
		result := map[string]any{"kind": "message", "id": message.ID, "content": content, "offset": absolute, "total_bytes": total, "has_more": hasMore, "next_cursor": nextCursor, "committed": true, "content_format": message.Format(), "agent_id": message.AgentID, "step_id": message.StepID}
		return encodeWire(result)
	case "artifact":
		versions := scope.artifacts[in.ID]
		scope.mu.Lock()
		archVersions := slices.Clone(scope.archiveArtifacts[in.ID])
		scope.mu.Unlock()
		if len(versions) == 0 && len(archVersions) == 0 {
			return "", errors.New("artifact is outside this attempt's committed context")
		}
		version := in.Version
		if version <= 0 {
			unique := map[int]bool{}
			for _, v := range versions {
				unique[v.version] = true
			}
			for _, v := range archVersions {
				unique[v.version] = true
			}
			if len(unique) != 1 {
				return "", errors.New("artifact version is required: multiple selected versions exist for this ID")
			}
			for v := range unique {
				version = v
			}
		}
		var digest string
		foundHot := false
		foundArchive := false
		for _, candidate := range versions {
			if candidate.version == version {
				digest = candidate.digest
				foundHot = true
			}
		}
		if !foundHot {
			for _, candidate := range archVersions {
				if candidate.version == version {
					digest = candidate.digest
					foundArchive = true
				}
			}
		}
		if !foundHot && !foundArchive {
			return "", errors.New("artifact version is outside this attempt's committed context")
		}
		var artifact domconv.Artifact
		if err := e.Store.Read(ctx, func(tx *store.Tx) error {
			var err error
			artifact, err = tx.Artifact(in.ID, version)
			return err
		}); err != nil {
			return "", err
		}
		if artifact.ThreadID != run.ThreadID {
			return "", errors.New("artifact belongs to another conversation")
		}
		computed := artifactDigest(artifact)
		if foundArchive && digest == "" {
			digest = computed
			scope.mu.Lock()
			list := scope.archiveArtifacts[in.ID]
			for i := range list {
				if list[i].version == version {
					list[i].digest = computed
				}
			}
			scope.archiveArtifacts[in.ID] = list
			scope.mu.Unlock()
		} else if computed != digest {
			return "", errors.New("artifact content changed after this attempt was dispatched")
		}
		if field == "artifact_json" {
			// The whole deliverable (body, findings, source IDs, limitations)
			// canonicalized as one paginated JSON value. The cursor binds the
			// exact version digest, so every page belongs to this version.
			canonical := canonicalArtifact(artifact)
			page, err := domid.PageText(domid.TextRef{Kind: "artifact", ID: artifact.ID, Version: artifact.Version}, canonical, in.Cursor, maxBytes)
			if err != nil {
				return "", err
			}
			if err := e.recordAttemptExposure(ctx, attemptID, fmt.Sprintf("artifact:%s@%d:%s", artifact.ID, artifact.Version, digest)); err != nil {
				return "", err
			}
			return encodeWire(map[string]any{"kind": "artifact", "id": artifact.ID, "version": artifact.Version, "field": "artifact_json", "content_format": "json", "content": page.Content, "offset": page.Offset, "total_bytes": page.TotalBytes, "has_more": page.HasMore, "next_cursor": page.NextCursor, "committed": true, "content_sha256": digest})
		}
		page, err := domid.PageText(domid.TextRef{Kind: "artifact", ID: artifact.ID, Version: artifact.Version}, artifact.Body, in.Cursor, maxBytes)
		if err != nil {
			return "", err
		}
		if err := e.recordAttemptExposure(ctx, attemptID, fmt.Sprintf("artifact:%s@%d:%s", artifact.ID, artifact.Version, digest)); err != nil {
			return "", err
		}
		result := map[string]any{"kind": "artifact", "id": artifact.ID, "version": artifact.Version, "field": "body", "type": artifact.Type, "title": artifact.Title, "content": page.Content, "offset": page.Offset, "total_bytes": page.TotalBytes, "has_more": page.HasMore, "next_cursor": page.NextCursor, "committed": true, "content_sha256": digest, "source_ids": artifact.SourceIDs, "limitations": artifact.Limitations, "findings": artifact.Findings}
		encoded, err := encodeWire(result)
		if err != nil {
			// The body page stays retrievable; the full structured deliverable
			// is still available field=artifact_json rather than silently lost.
			delete(result, "findings")
			delete(result, "source_ids")
			delete(result, "limitations")
			result["structured_omitted"] = true
			result["structured_field"] = "artifact_json"
			return encodeWire(result)
		}
		return encoded, nil
	}
	return "", errors.New("unsupported read_context kind")
}

func encodeWire(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	if len(encoded) > domid.MaxTextPageWireBytes {
		return "", errors.New("read result exceeds the 64 KiB wire budget; request a smaller page")
	}
	return string(encoded), nil
}

type messageCursor struct {
	ID      string `json:"id"`
	Format  string `json:"format"`
	Version int    `json:"version"`
	Digest  string `json:"digest"`
	Seq     int    `json:"seq"`
	Offset  int    `json:"offset"`
}

// decodeMessageCursor accepts only one complete, bounded cursor object.
func decodeMessageCursor(token string) (messageCursor, error) {
	var value messageCursor
	if token == "" || len(token) > 512 {
		return value, errors.New("cursor belongs to another message version")
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return value, errors.New("cursor belongs to another message version")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return value, errors.New("cursor belongs to another message version")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return value, errors.New("cursor belongs to another message version")
	}
	if value.Seq < 1 || value.Offset < 0 || value.ID == "" || value.Digest == "" {
		return value, errors.New("cursor belongs to another message version")
	}
	return value, nil
}

// sourceListPage caps one list_sources page by item count; the encoded JSON
// size is checked separately so bounded fields can still exceed the wire limit.
const sourceListPage = 20

type sourceListCursor struct {
	Offset int    `json:"offset"`
	Scope  string `json:"scope"`
}

// evidenceStrength classifies a capture without reading it. Native web is a
// CLI-processed observation, not raw page text; native search is only a lead.
func evidenceStrength(kind string) string {
	switch kind {
	case "file", "web", "html", "native_file", "diff", "test",
		"csv", "tsv", "pdf", "docx", "xlsx", "pptx",
		"doc", "rtf", "odt", "wordml", "webarchive":
		return "original"
	case "native_web":
		return "observation"
	default:
		// Search leads and unknown future kinds never support a claim.
		return "lead"
	}
}

func sourceListScope(sources []domconv.Source) string {
	ids := make([]string, 0, len(sources))
	for _, source := range sources {
		ids = append(ids, source.ID)
	}
	return contentDigest(strings.Join(ids, "\n"))
}

func boundedField(value string, limit int) string {
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return value
}

func (e *Engine) listSources(ctx context.Context, run domexec.Run, sources []domconv.Source, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var in struct {
		Cursor string `json:"cursor"`
	}
	if err := tools.Decode(raw, &in); err != nil {
		return "", err
	}
	visible := make([]domconv.Source, 0, len(sources))
	for _, source := range sources {
		if source.ThreadID != "" && source.ThreadID != run.ThreadID {
			if e.Store == nil {
				continue
			}
			visibleSource := false
			err := e.Store.Read(ctx, func(tx *store.Tx) error {
				var err error
				visibleSource, err = sourceVisibleToRun(tx, run, source)
				return err
			})
			if err != nil || !visibleSource {
				continue
			}
		}
		visible = append(visible, source)
	}
	offset := 0
	scope := sourceListScope(visible)
	if in.Cursor != "" {
		if len(in.Cursor) > 512 {
			return "", errors.New("source cursor is invalid")
		}
		decoded, err := base64.RawURLEncoding.DecodeString(in.Cursor)
		if err != nil {
			return "", errors.New("source cursor is invalid")
		}
		var cursor sourceListCursor
		decoder := json.NewDecoder(bytes.NewReader(decoded))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&cursor) != nil || decoder.Decode(new(any)) != io.EOF {
			return "", errors.New("source cursor is invalid")
		}
		// The cursor carries the exact next offset chosen for the actual
		// encoded byte size, so it is not required to be a multiple of a
		// fixed item count.
		if cursor.Offset < 0 || cursor.Offset > len(visible) || cursor.Scope != scope {
			return "", errors.New("source cursor belongs to a different source list")
		}
		offset = cursor.Offset
	}
	// Only the next page's candidates need projection; the remaining sources
	// stay metadata-only until their own cursor request.
	capacity := min(sourceListPage, len(visible)-offset)
	items := make([]map[string]any, 0, capacity)
	for _, source := range visible[offset : offset+capacity] {
		strength := evidenceStrength(source.Kind)
		if strength == "original" && tools.IsSearchResultURL(source.URL) {
			strength = "lead"
		}
		item := map[string]any{
			"source_id":         source.ID,
			"kind":              source.Kind,
			"title":             boundedField(source.Title, 300),
			"url":               boundedField(source.URL, 500),
			"path":              boundedField(source.Path, 300),
			"captured_at":       source.CapturedAt,
			"truncated":         source.Truncated,
			"evidence_strength": strength,
		}
		if source.Kind == "test" {
			item["exit_code"] = source.ExitCode
			item["timed_out"] = source.TimedOut
		}
		items = append(items, item)
	}
	page := func(count int) (string, error) {
		end := offset + count
		result := map[string]any{"sources": items[:count], "has_more": end < len(visible), "next_cursor": ""}
		if end < len(visible) {
			cursor, err := json.Marshal(sourceListCursor{Offset: end, Scope: scope})
			if err != nil {
				return "", err
			}
			result["next_cursor"] = base64.RawURLEncoding.EncodeToString(cursor)
		}
		encoded, err := json.Marshal(result)
		if err != nil {
			return "", err
		}
		if len(encoded) > domid.MaxTextPageWireBytes {
			return "", errors.New("read result exceeds the 64 KiB wire budget; request a smaller page")
		}
		return string(encoded), nil
	}
	// Find the largest page (up to the item cap) whose exact JSON bytes fit.
	// A page that does not fit never drops the remaining entries: the cursor
	// resumes from the last included source.
	low, high, best := 1, min(sourceListPage, len(items)), ""
	if high == 0 {
		return page(0)
	}
	for low <= high {
		middle := (low + high) / 2
		encoded, err := page(middle)
		if err != nil {
			high = middle - 1
			continue
		}
		best = encoded
		low = middle + 1
	}
	if best == "" {
		return "", errors.New("single source metadata exceeds the 64 KiB wire budget")
	}
	return best, nil
}

// historyListCursor binds a list_history page to the frozen catalog and query.
type historyListCursor struct {
	Offset int    `json:"offset"`
	Query  string `json:"query,omitempty"`
	Scope  string `json:"scope"`
}

func historyCatalogScope(entries []historyCatalogEntry) string {
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.id)
	}
	return contentDigest(strings.Join(ids, "\n"))
}

// listHistory browses or searches older committed conversation messages and
// their delivered artifact references within this attempt's frozen readScope.
// Only matched entries for the requested page read message previews from SQLite.
func (e *Engine) listHistory(ctx context.Context, run domexec.Run, step domexec.Step, scope *readScope, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var in struct {
		Cursor string `json:"cursor"`
		Limit  int    `json:"limit"`
		Query  string `json:"query"`
	}
	if err := tools.Decode(raw, &in); err != nil {
		return "", err
	}
	if scope == nil {
		return "", errors.New("list_history has no frozen input scope")
	}
	limit := in.Limit
	if limit == 0 {
		limit = 20
	}
	if limit < 1 || limit > 50 {
		return "", errors.New("list_history limit must be between 1 and 50")
	}
	query := strings.TrimSpace(in.Query)
	if len([]rune(query)) > 200 {
		return "", errors.New("list_history query must be at most 200 characters")
	}
	var requestErr error
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		if err := e.validateMember(tx, run, step.AgentID); err != nil {
			requestErr = err
		}
		return nil
	}); err != nil {
		return "", err
	}
	if requestErr != nil {
		return "", requestErr
	}
	catalog := scope.historyCatalog
	scopeDigest := historyCatalogScope(catalog)
	offset := 0
	if in.Cursor != "" {
		if len(in.Cursor) > 512 {
			return "", errors.New("history cursor is invalid")
		}
		decoded, err := base64.RawURLEncoding.DecodeString(in.Cursor)
		if err != nil {
			return "", errors.New("history cursor is invalid")
		}
		var cursor historyListCursor
		decoder := json.NewDecoder(bytes.NewReader(decoded))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&cursor) != nil || decoder.Decode(new(any)) != io.EOF {
			return "", errors.New("history cursor is invalid")
		}
		if cursor.Offset < 0 || cursor.Offset > len(catalog) || cursor.Scope != scopeDigest || cursor.Query != query {
			return "", errors.New("history cursor belongs to a different history scope or query")
		}
		offset = cursor.Offset
	}
	lowerQuery := strings.ToLower(query)
	type projected struct {
		nextOffset int
		item       map[string]any
	}
	matches := make([]projected, 0, min(limit, len(catalog)-offset))
	hasMore := false
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		for idx := offset; idx < len(catalog); idx++ {
			entry := catalog[idx]
			previewLimit := 800
			if lowerQuery != "" {
				previewLimit = 2048
			}
			previewMsg, readErr := tx.MessagePreview(entry.id, previewLimit)
			if readErr != nil {
				continue
			}
			artifactRefs := []string{}
			if scope.deliveryMsgIDs[entry.id] {
				for _, ref := range scope.runArtifacts[entry.runID] {
					artifactRefs = append(artifactRefs, fmt.Sprintf("%s@%d", ref.ID, ref.Version))
				}
			}
			if lowerQuery != "" {
				haystack := strings.ToLower(entry.id + "\n" + entry.agentName + "\n" + entry.role + "\n" + previewMsg.Content + "\n" + strings.Join(artifactRefs, " "))
				if !strings.Contains(haystack, lowerQuery) {
					continue
				}
			}
			if len(matches) >= limit {
				hasMore = true
				break
			}
			item := map[string]any{
				"message_id": entry.id,
				"run_id":     entry.runID,
				"role":       entry.role,
				"agent_id":   entry.agentID,
				"agent_name": entry.agentName,
				"created_at": entry.createdAt,
				"preview":    boundedField(strings.Join(strings.Fields(previewMsg.Content), " "), 200),
			}
			if len(artifactRefs) > 0 {
				item["artifact_refs"] = artifactRefs
			}
			matches = append(matches, projected{nextOffset: idx + 1, item: item})
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	page := func(count int) (string, error) {
		items := make([]map[string]any, 0, count)
		nextOffset := offset
		for i := 0; i < count; i++ {
			items = append(items, matches[i].item)
			nextOffset = matches[i].nextOffset
		}
		more := hasMore || count < len(matches)
		result := map[string]any{
			"messages":       items,
			"total_messages": len(catalog),
			"has_more":       more,
			"next_cursor":    "",
		}
		if more {
			cursor, err := json.Marshal(historyListCursor{Offset: nextOffset, Query: query, Scope: scopeDigest})
			if err != nil {
				return "", err
			}
			result["next_cursor"] = base64.RawURLEncoding.EncodeToString(cursor)
		}
		return encodeWire(result)
	}
	if len(matches) == 0 {
		return page(0)
	}
	low, high, best := 1, len(matches), ""
	for low <= high {
		middle := (low + high) / 2
		encoded, encodeErr := page(middle)
		if encodeErr != nil {
			high = middle - 1
			continue
		}
		best = encoded
		low = middle + 1
	}
	if best == "" {
		return "", errors.New("single history entry exceeds the 64 KiB wire budget")
	}
	return best, nil
}

// readSource pages the exact captured version, never the current file or web
// page, and keeps capture metadata next to a legal JSON payload.
func (e *Engine) readSource(ctx context.Context, run domexec.Run, sources []domconv.Source, raw json.RawMessage) (string, error) {
	return e.readSourceForAttempt(ctx, run, sources, raw, "")
}

func (e *Engine) readSourceForAttempt(ctx context.Context, run domexec.Run, sources []domconv.Source, raw json.RawMessage, attemptID string) (string, error) {
	var in struct {
		SourceID string `json:"source_id"`
		Cursor   string `json:"cursor"`
		MaxBytes int    `json:"max_bytes"`
	}
	if err := tools.Decode(raw, &in); err != nil {
		return "", err
	}
	allowed := false
	for _, source := range sources {
		if source.ID == in.SourceID {
			allowed = true
		}
	}
	if !allowed {
		return "", errors.New("captured source is outside this step's input scope")
	}
	maxBytes := in.MaxBytes
	if maxBytes == 0 {
		maxBytes = domid.MaxTextPageBytes
	}
	if maxBytes < 1 || maxBytes > domid.MaxTextPageBytes {
		return "", fmt.Errorf("read_source max_bytes must be between 1 and %d", domid.MaxTextPageBytes)
	}
	var source domconv.Source
	visible := false
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		source, err = tx.Source(in.SourceID)
		if err != nil {
			return err
		}
		visible, err = sourceVisibleToRun(tx, run, source)
		return err
	}); err != nil {
		return "", err
	}
	if !visible {
		return "", errors.New("captured source belongs to another conversation or task chain")
	}
	page, err := e.readSourcePage(ctx, run, source, in.Cursor, maxBytes)
	if err != nil {
		return "", err
	}
	digest := source.ContentDigest
	if digest == "" {
		digest = contentDigest(source.Content)
	}
	if err := e.recordAttemptExposure(ctx, attemptID, "source_id:"+source.ID+":"+digest); err != nil {
		return "", err
	}
	result := map[string]any{"id": source.ID, "source_id": source.ID, "kind": source.Kind, "title": source.Title, "url": source.URL, "path": source.Path, "start_line": source.StartLine, "end_line": source.EndLine, "sha256": source.SHA256, "captured_at": source.CapturedAt, "source_truncated": source.Truncated, "content": page.Content, "offset": page.Offset, "total_bytes": page.TotalBytes, "preview_truncated": page.HasMore, "has_more": page.HasMore, "next_cursor": page.NextCursor, "media_type": source.MediaType, "parse_status": source.ParseStatus, "parse_error": source.ParseError, "parse_quality": source.ParseQuality, "parser_version": source.ParserVersion, "source_locator": source.SourceLocator}
	return encodeWire(result)
}

// InputPlanDigest covers canonical inputs only: role/instruction/task,
// exact references with content digests, and the actual model/connection/CLI.
// Attempt/session/time/cursor/timeout policy never enter it.
func inputPlanDigest(tx *store.Tx, step domexec.Step, run domexec.Run, modelName string, connection agent.ConnectionInfo, adapter agent.AdapterInfo, scope *readScope, toolNames []string, sources []domconv.Source) (string, error) {
	type plan struct {
		AgentID       string   `json:"agent_id"`
		AgentName     string   `json:"agent_name"`
		Handle        string   `json:"handle"`
		Role          string   `json:"role"`
		RoleProfile   string   `json:"role_profile"`
		Capabilities  []string `json:"capabilities"`
		Instruction   string   `json:"instruction"`
		OriginalTask  string   `json:"original_task"`
		ResearchScope string   `json:"research_scope"`
		SourceURLs    []string `json:"source_urls"`
		Executor      string   `json:"executor"`
		Model         string   `json:"model"`
		ContextSize   int      `json:"context_size,omitempty"`
		ThinkingLevel string   `json:"thinking_level,omitempty"`
		ResolvedModel string   `json:"resolved_model"`
		Connection    string   `json:"connection"`
		CLIIdentity   string   `json:"cli_identity"`
		CLIProgram    string   `json:"cli_program"`
		Adapter       string   `json:"adapter"`
		Tools         []string `json:"tools"`
		NativeTools   []string `json:"native_tools"`
		Skills        []string `json:"skills"`
		Roster        []string `json:"roster"`
		System        string   `json:"system_identity"`
		Refs          []string `json:"refs"`
	}
	member := domws.Agent{ID: step.AgentID}
	if index := slices.IndexFunc(run.Agents, func(a domws.Agent) bool { return a.ID == step.AgentID }); index >= 0 {
		member = run.Agents[index]
	}
	in := run.Input
	value := plan{AgentID: member.ID, AgentName: member.DisplayName, Handle: member.Handle, Role: step.Role, RoleProfile: member.RoleDescription, Capabilities: slices.Clone(member.Capabilities), Instruction: step.Instruction, OriginalTask: run.Input.Message, ResearchScope: in.ResearchScope, SourceURLs: slices.Clone(run.Input.SourceURLs), Executor: adapter.ID, Model: modelName, ContextSize: member.ContextSize, ThinkingLevel: member.ThinkingLevel, ResolvedModel: connection.ResolvedModel, Connection: connection.Identity, CLIIdentity: adapter.Identity, CLIProgram: adapter.Program, Adapter: adapter.Adapter, Tools: slices.Clone(toolNames), NativeTools: nativecli.NativeTools(adapter.ID, toolNames, in.ResearchScope), System: contentDigest(systemIdentity(run, step, member))}
	if run.ContextRef != "" {
		manifest, err := tx.ContextManifest(run.ContextRef)
		if err != nil {
			return "", err
		}
		if manifest.TaskID != run.TaskID || manifest.TaskRevision != run.TaskRevision {
			return "", domid.ErrConflict
		}
		value.Refs = append(value.Refs, "task:"+run.TaskID+":"+fmt.Sprint(run.TaskRevision)+":"+run.InputDigest, "context:"+manifest.ID+":"+manifest.ScopeDigest+":"+manifest.RenderedDigest)
	}
	for _, id := range enabledSkills(run) {
		value.Skills = append(value.Skills, id+"@"+run.SkillVersions[id])
	}
	roster := slices.Clone(run.Agents)
	slices.SortFunc(roster, func(a, b domws.Agent) int { return strings.Compare(a.ID, b.ID) })
	for _, a := range roster {
		current, err := tx.WorkspaceAgent(run.WorkspaceID, a.ID)
		enabled := err == nil && !current.Disabled
		effective := []string{}
		if enabled {
			// The roster advertises the runtime standard catalog; the legacy
			// member array is history and never narrows a new execution.
			effective = domperm.StandardToolCatalog()
		}
		slices.Sort(effective)
		value.Roster = append(value.Roster, fmt.Sprintf("%s:%s:%s:%t:%s", a.ID, a.Executor, a.Model, enabled, strings.Join(effective, ",")))
	}
	for id, entry := range scope.messages {
		value.Refs = append(value.Refs, "message:"+id+":"+entry.digest)
	}
	for id, versions := range scope.artifacts {
		for _, version := range versions {
			value.Refs = append(value.Refs, fmt.Sprintf("artifact:%s@%d:%s", id, version.version, version.digest))
		}
	}
	if len(scope.archiveMessages) > 0 || len(scope.archiveArtifacts) > 0 {
		archiveParts := make([]string, 0, len(scope.archiveMessages)+len(scope.archiveArtifacts))
		for id, entry := range scope.archiveMessages {
			archiveParts = append(archiveParts, fmt.Sprintf("m:%s:%d:%s", id, entry.contentBytes, entry.format))
		}
		for id, versions := range scope.archiveArtifacts {
			for _, version := range versions {
				archiveParts = append(archiveParts, fmt.Sprintf("a:%s@%d", id, version.version))
			}
		}
		sort.Strings(archiveParts)
		value.Refs = append(value.Refs, "archive_scope:"+contentDigest(strings.Join(archiveParts, "\n")))
	}
	for _, source := range sources {
		digest, err := sourceDigest(tx, source)
		if err != nil {
			return "", err
		}
		value.Refs = append(value.Refs, sourceRef(source, digest))
	}
	value.Refs = append(value.Refs, step.ContextRefs...)
	slices.Sort(value.Tools)
	slices.Sort(value.SourceURLs)
	slices.Sort(value.Skills)
	sort.Strings(value.Refs)
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return contentDigest(string(encoded)), nil
}

// planDigestFor re-derives the canonical input digest from the current
// persisted inputs and verified runtime identity. Timeouts, attempts, session
// IDs and clocks are deliberately absent.
func (e *Engine) planDigestFor(tx *store.Tx, run domexec.Run, step domexec.Step, adapter agent.AdapterInfo, connection agent.ConnectionInfo, sourceIDs []string) (string, error) {
	member := domws.Agent{ID: step.AgentID}
	if index := slices.IndexFunc(run.Agents, func(a domws.Agent) bool { return a.ID == step.AgentID }); index >= 0 {
		member = run.Agents[index]
	}
	previews, err := tx.MessagePreviews(run.ThreadID, e.historyPreviewBytes(run))
	if err != nil {
		return "", err
	}
	limits := e.historyLimitsFor(member)
	selected := recentHistory(previews, run.ID, limits.Messages, limits.Tokens)
	historyIDs := make([]string, 0, len(selected))
	for _, message := range selected {
		historyIDs = append(historyIDs, message.ID)
	}
	sources, err := sourcesByIDs(tx, run, sourceIDs)
	if err != nil {
		return "", err
	}
	scope, err := buildReadScope(tx, run, step, historyIDs, sources)
	if err != nil {
		return "", err
	}
	return inputPlanDigest(tx, step, run, member.Model, connection, adapter, scope, e.allowedTools(run, member, step), sources)
}

func sourceVisibleToRun(tx *store.Tx, run domexec.Run, source domconv.Source) (bool, error) {
	if source.ThreadID == run.ThreadID {
		return true, nil
	}
	if run.TaskID == "" || source.WorkspaceID != run.WorkspaceID {
		return false, nil
	}
	task, err := tx.Task(run.TaskID)
	if err != nil {
		return false, err
	}
	if task.CollaborationScopeID == "" {
		return false, nil
	}
	sourceRun, err := tx.Run(source.RunID)
	if err != nil {
		return false, err
	}
	if sourceRun.WorkspaceID != run.WorkspaceID || sourceRun.TaskID == "" {
		return false, nil
	}
	sourceTask, err := tx.Task(sourceRun.TaskID)
	if err != nil {
		return false, err
	}
	if task.Kind == "consultation" && run.ContextRef != "" {
		manifest, err := tx.ContextManifest(run.ContextRef)
		if err != nil {
			return false, err
		}
		for _, item := range manifest.Items {
			if item.Kind != "source" || item.Ref != source.ID {
				continue
			}
			requester, err := tx.Task(task.ParentID)
			if err != nil {
				return false, err
			}
			switch item.Visibility {
			case "project", "project-visible":
				return true, nil
			case "role":
				return requester.OwnerMemberID != "" && requester.OwnerMemberID == task.OwnerMemberID && task.OwnerMemberID == sourceTask.OwnerMemberID, nil
			default:
				return false, nil
			}
		}
	}
	if sourceTask.WorkspaceID != run.WorkspaceID || sourceTask.CollaborationScopeID != task.CollaborationScopeID || sourceTask.ThreadID != source.ThreadID {
		return false, nil
	}
	if sourceRun.TaskID == run.TaskID {
		return true, nil
	}
	thread, err := tx.ThreadAny(source.ThreadID)
	if err != nil {
		return false, err
	}
	return thread.Internal, nil
}

func taskChainSources(tx *store.Tx, run domexec.Run) ([]domconv.Source, error) {
	sources, err := tx.SourceMetadata(run.ThreadID)
	if err != nil || run.TaskID == "" {
		return sources, err
	}
	task, err := tx.Task(run.TaskID)
	if err != nil {
		return nil, err
	}
	tasks, err := tx.Tasks(run.WorkspaceID)
	if err != nil {
		return nil, err
	}
	for _, related := range tasks {
		if related.ThreadID == run.ThreadID || related.CollaborationScopeID == "" || related.CollaborationScopeID != task.CollaborationScopeID {
			continue
		}
		thread, err := tx.ThreadAny(related.ThreadID)
		if err != nil {
			return nil, err
		}
		if related.ID != task.ID && !thread.Internal {
			continue
		}
		relatedSources, err := tx.SourceMetadata(related.ThreadID)
		if err != nil {
			return nil, err
		}
		for _, source := range relatedSources {
			visible, err := sourceVisibleToRun(tx, run, source)
			if err != nil {
				return nil, err
			}
			if visible {
				sources = append(sources, source)
			}
		}
	}
	return sources, nil
}

// sourcesByIDs reconstructs exactly the capture metadata an attempt was
// dispatched with. Missing IDs fail closed rather than shrinking the plan.
func sourcesByIDs(tx *store.Tx, run domexec.Run, ids []string) ([]domconv.Source, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	available, err := taskChainSources(tx, run)
	if err != nil {
		return nil, err
	}
	byID := map[string]domconv.Source{}
	for _, source := range available {
		byID[source.ID] = source
	}
	out := make([]domconv.Source, 0, len(ids))
	for _, id := range ids {
		source, ok := byID[id]
		if !ok {
			return nil, errors.New("a source captured for this attempt is no longer available")
		}
		out = append(out, source)
	}
	return out, nil
}

// checkpointDigest hashes only persisted content: message bodies, exact
// source captures and committed or draft deliverables. It deduplicates the
// content set so a repeated capture under a new UUID is not new progress, and
// attributes captures to this logical step instead of every sibling step.
func checkpointDigest(tx *store.Tx, runID, threadID, stepID string, sourceIDs []string, draft *domconv.Artifact) (string, error) {
	messages, err := tx.MessagesMetadata(threadID)
	if err != nil {
		return "", err
	}
	lines := map[string]bool{}
	for _, message := range messages {
		if message.StepID != stepID {
			continue
		}
		digest, version, _, err := messageDigest(tx, message.ID)
		if err != nil {
			return "", err
		}
		if version == 0 {
			continue
		}
		lines["message:"+digest] = true
	}
	sources, err := tx.SourceMetadata(threadID)
	if err != nil {
		return "", err
	}
	for _, source := range sources {
		if source.RunID != runID {
			continue
		}
		if source.CaptureStepID != "" {
			if source.CaptureStepID != stepID {
				continue
			}
		} else if !slices.Contains(sourceIDs, source.ID) {
			// Legacy captures have no attribution; only those visible in this
			// attempt's frozen snapshot contribute.
			continue
		}
		digest, err := sourceDigest(tx, source)
		if err != nil {
			return "", err
		}
		lines[sourceRef(source, digest)] = true
	}
	artifacts, err := tx.ArtifactsMetadata(threadID)
	if err != nil {
		return "", err
	}
	for _, artifact := range artifacts {
		if artifact.StepID != stepID {
			continue
		}
		exact, err := tx.Artifact(artifact.ID, artifact.Version)
		if err != nil {
			return "", err
		}
		digest, err := checkpointArtifactDigest(tx, exact)
		if err != nil {
			return "", err
		}
		lines["artifact:"+digest] = true
	}
	// Drafts stay on their original attempts; omitting one from a resumed
	// attempt must not masquerade as new checkpoint content.
	attempts, err := tx.StepAttempts(stepID)
	if err != nil {
		return "", err
	}
	for _, attempt := range attempts {
		if attempt.DraftArtifact == nil {
			continue
		}
		digest, err := checkpointArtifactDigest(tx, *attempt.DraftArtifact)
		if err != nil {
			return "", err
		}
		lines["draft:"+digest] = true
	}
	if draft != nil {
		digest, err := checkpointArtifactDigest(tx, *draft)
		if err != nil {
			return "", err
		}
		lines["draft:"+digest] = true
	}
	sorted := make([]string, 0, len(lines))
	for line := range lines {
		sorted = append(sorted, line)
	}
	sort.Strings(sorted)
	return contentDigest(strings.Join(sorted, "\n")), nil
}

// sealHandoff adds exact refs and content digests without adding full bodies.
func sealHandoff(tx *store.Tx, handoff *Handoff) error {
	handoff.MessageRefs = []string{}
	handoff.ArtifactRefs = []domconv.ArtifactRef{}
	handoff.Digests = map[string]string{}
	for _, message := range handoff.Messages {
		digest, _, _, err := messageDigest(tx, message.ID)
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
		handoff.Digests[fmt.Sprintf("artifact:%s@%d", artifact.ID, artifact.Version)] = artifactDigest(exact)
	}
	for _, id := range handoff.SourceIDs {
		source, err := tx.Source(id)
		if err != nil {
			return err
		}
		handoff.Digests["source:"+id] = contentDigest(source.Content)
	}
	return nil
}
