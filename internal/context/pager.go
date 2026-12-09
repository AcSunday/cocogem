package context

import (
	"bytes"
	stdctx "context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// ReadManifestPage checks both membership and raw-bytes content digest before
// returning one bounded page and its audit receipt.
func ReadManifestPage(manifest domtask.ContextManifest, ref, content, contentDigest, cursor string, maxBytes int) (domid.TextPage, domtask.ReadReceipt, error) {
	var item *domtask.ContextItem
	for index := range manifest.Items {
		if manifest.Items[index].Ref == ref {
			item = &manifest.Items[index]
			break
		}
	}
	if item == nil || item.Digest != contentDigest || domid.ContentDigestString(content) != contentDigest || (item.Kind != "source" && item.Kind != "artifact") {
		return domid.TextPage{}, domtask.ReadReceipt{}, errorf("disclosure_denied", "requested content is outside the manifest, not pageable or changed version")
	}
	page, err := domid.PageText(domid.TextRef{Kind: item.Kind, ID: ref}, content, cursor, maxBytes)
	if err != nil {
		return domid.TextPage{}, domtask.ReadReceipt{}, err
	}
	receipt := domtask.ReadReceipt{
		ManifestID: manifest.ID,
		Ref:        ref,
		Digest:     contentDigest,
		Offset:     page.Offset,
		Bytes:      len([]byte(page.Content)),
		Complete:   !page.HasMore,
	}
	return page, receipt, nil
}

// ReadSourcePage keeps per-step scope checks and binds manifest-backed reads
// to an exact manifest item and durable read receipt.
func ReadSourcePage(ctx stdctx.Context, db *store.Store, run domexec.Run, source domconv.Source, cursor string, maxBytes int) (domid.TextPage, error) {
	if run.ContextRef == "" {
		return domid.PageText(domid.TextRef{Kind: "source", ID: source.ID}, source.Content, cursor, maxBytes)
	}
	var page domid.TextPage
	err := db.Write(ctx, func(tx *store.Tx) error {
		manifest, err := tx.ContextManifest(run.ContextRef)
		if err != nil {
			return err
		}
		if manifest.TaskID != run.TaskID || manifest.TaskRevision != run.TaskRevision {
			return domid.ErrConflict
		}
		appended, err := tx.ContextScopeEntries(manifest.ID)
		if err != nil {
			return err
		}
		manifest.Items = append(manifest.Items, appended...)
		var receipt domtask.ReadReceipt
		page, receipt, err = ReadManifestPage(manifest, source.ID, source.Content, domid.ContentDigestString(source.Content), cursor, maxBytes)
		if err != nil {
			return err
		}
		receipt.ID = domid.NewID()
		receipt.CreatedAt = domid.Now()
		return tx.SaveReadReceipt(receipt)
	})
	return page, err
}

// ReadScope freezes exactly what one attempt may retrieve via read_context and
// list_history. Hot items carry eager digests; older committed history stays in
// a lightweight metadata-only archive hashed lazily on first read.
type ReadScope struct {
	mu               sync.Mutex
	MemberID         string
	Messages         map[string]ScopedMessage
	Artifacts        map[string][]ScopedArtifact
	Sources          map[string]ScopedSource
	History          []string
	ArchiveMessages  map[string]ArchivedMessage
	ArchiveArtifacts map[string][]ArchivedArtifact
	HistoryCatalog   []HistoryCatalogEntry
	RunArtifacts     map[string][]domconv.ArtifactRef
	DeliveryMsgIDs   map[string]bool
}

type ScopedSource struct {
	Digest string
	Ref    string
}

type ScopedMessage struct {
	Digest  string
	Version int
	Format  string
}

type ScopedArtifact struct {
	Version int
	Digest  string
	Type    string
	Title   string
}

type ArchivedMessage struct {
	ContentBytes int
	Format       string
	Digest       string
}

type ArchivedArtifact struct {
	Version int
	Digest  string
	Type    string
	Title   string
}

type HistoryCatalogEntry struct {
	ID        string
	RunID     string
	Role      string
	AgentID   string
	AgentName string
	CreatedAt string
}

// Empty reports whether no committed messages or artifacts are readable.
func (s *ReadScope) Empty() bool {
	return s == nil || (len(s.Messages) == 0 && len(s.Artifacts) == 0 && len(s.ArchiveMessages) == 0 && len(s.ArchiveArtifacts) == 0)
}

// HasHistory reports whether the frozen archive catalog has prior history entries.
func (s *ReadScope) HasHistory() bool {
	return s != nil && len(s.HistoryCatalog) > 0
}

// HasMessage reports whether messageID is in the hot inline scope.
func (s *ReadScope) HasMessage(messageID string) bool {
	if s == nil {
		return false
	}
	_, ok := s.Messages[messageID]
	return ok
}

// AllowsMessage reports whether messageID is readable in either the hot inline
// scope or the archived history scope for this attempt.
func (s *ReadScope) AllowsMessage(messageID string) bool {
	if s == nil {
		return false
	}
	if _, ok := s.Messages[messageID]; ok {
		return true
	}
	s.mu.Lock()
	_, archived := s.ArchiveMessages[messageID]
	s.mu.Unlock()
	return archived
}

// BuildReadScope freezes committed upstream messages/artifacts, explicit refs,
// the selected inline window and a lightweight archive of earlier committed
// history. In-flight siblings, retry ancestors, promotion directives and any
// records outside step.AgentID's audience visibility remain excluded.
func BuildReadScope(tx *store.Tx, run domexec.Run, step domexec.Step, historyIDs []string, sources []domconv.Source) (*ReadScope, error) {
	scope := &ReadScope{
		MemberID:         step.AgentID,
		Messages:         map[string]ScopedMessage{},
		Artifacts:        map[string][]ScopedArtifact{},
		Sources:          map[string]ScopedSource{},
		History:          slices.Clone(historyIDs),
		ArchiveMessages:  map[string]ArchivedMessage{},
		ArchiveArtifacts: map[string][]ArchivedArtifact{},
		RunArtifacts:     map[string][]domconv.ArtifactRef{},
		DeliveryMsgIDs:   map[string]bool{},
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
	retryAncestors, err := RetryAncestorRunIDs(tx, run)
	if err != nil {
		return nil, err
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
		id, version := SplitArtifactRef(ref)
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
	planningRoot := run.TaskPromotionStepID
	dependencies := map[string]bool{}
	for _, id := range step.DependsOn {
		dependencies[id] = true
	}
	visibleMsgIDs := map[string]bool{}
	for _, message := range messages {
		if message.ThreadID != run.ThreadID || message.Status != "completed" || message.StepID == step.ID {
			continue
		}
		if !message.VisibleToMember(step.AgentID) {
			continue
		}
		visibleMsgIDs[message.ID] = true
		allowed := message.StepID != planningRoot && message.StepID != run.TaskPromotionStepID && (dependencies[message.StepID] || explicitMessage[message.ID] || selectedHistory[message.ID])
		if retryAncestors[message.RunID] && !explicitMessage[message.ID] {
			allowed = false
		}
		priorHistory := message.RunID != run.ID && !retryAncestors[message.RunID] && !promotionSteps[message.StepID]
		if priorHistory {
			scope.HistoryCatalog = append(scope.HistoryCatalog, HistoryCatalogEntry{
				ID:        message.ID,
				RunID:     message.RunID,
				Role:      message.Role,
				AgentID:   message.AgentID,
				AgentName: message.AgentName,
				CreatedAt: message.CreatedAt,
			})
		}
		if allowed {
			digest, version, format, err := tx.MessageDigest(message.ID)
			if err != nil {
				return nil, err
			}
			scope.Messages[message.ID] = ScopedMessage{Digest: digest, Version: version, Format: format}
			continue
		}
		if priorHistory {
			scope.ArchiveMessages[message.ID] = ArchivedMessage{
				ContentBytes: message.ContentBytes,
				Format:       message.Format(),
			}
		}
	}
	slices.Reverse(scope.HistoryCatalog)
	deliveredRuns := map[string]domexec.Run{}
	archivedDeliveredRuns := map[string]domexec.Run{}
	selectedRunIDs := map[string]bool{}
	for _, message := range messages {
		if message.Status == "completed" && visibleMsgIDs[message.ID] && selectedHistory[message.ID] && message.RunID != run.ID {
			selectedRunIDs[message.RunID] = true
		}
	}
	for _, prior := range runs {
		if prior.ID == run.ID || prior.Status != "succeeded" || prior.Delivery == nil || retryAncestors[prior.ID] {
			continue
		}
		for _, id := range prior.Delivery.MessageIDs {
			if visibleMsgIDs[id] {
				scope.DeliveryMsgIDs[id] = true
			}
		}
		archivedDeliveredRuns[prior.ID] = prior
		if selectedRunIDs[prior.ID] {
			for _, message := range messages {
				if message.RunID == prior.ID && visibleMsgIDs[message.ID] && selectedHistory[message.ID] && slices.Contains(prior.Delivery.MessageIDs, message.ID) {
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
		if artifact.ThreadID != run.ThreadID || !artifact.VisibleToMember(step.AgentID) {
			continue
		}
		if prior, ok := archivedDeliveredRuns[artifact.RunID]; ok && !promotionSteps[artifact.StepID] && domexec.IsDeliveredArtifact(prior, artifact) {
			scope.RunArtifacts[prior.ID] = append(scope.RunArtifacts[prior.ID], domconv.ArtifactRef{ID: artifact.ID, Version: artifact.Version})
		}
		allowed := artifact.StepID != planningRoot && (dependencies[artifact.StepID] || explicitArtifact[artifact.ID][artifact.Version])
		if retryAncestors[artifact.RunID] && !explicitArtifact[artifact.ID][artifact.Version] {
			allowed = false
		}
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
			scope.Artifacts[artifact.ID] = append(scope.Artifacts[artifact.ID], ScopedArtifact{
				Version: artifact.Version,
				Digest:  ArtifactDigest(exact),
				Type:    artifact.Type,
				Title:   artifact.Title,
			})
			continue
		}
		if prior, ok := archivedDeliveredRuns[artifact.RunID]; ok && !promotionSteps[artifact.StepID] && domexec.IsDeliveredArtifact(prior, artifact) {
			scope.ArchiveArtifacts[artifact.ID] = append(scope.ArchiveArtifacts[artifact.ID], ArchivedArtifact{
				Version: artifact.Version,
				Type:    artifact.Type,
				Title:   artifact.Title,
			})
		}
	}
	for id := range scope.Artifacts {
		slices.SortFunc(scope.Artifacts[id], func(a, b ScopedArtifact) int { return a.Version - b.Version })
	}
	for id := range scope.ArchiveArtifacts {
		slices.SortFunc(scope.ArchiveArtifacts[id], func(a, b ArchivedArtifact) int { return a.Version - b.Version })
	}
	for _, source := range sources {
		visible, err := sourceVisibleToStep(tx, run, step, source, retryAncestors)
		if err != nil {
			return nil, err
		}
		if !visible {
			continue
		}
		digest, err := SourceDigest(tx, source)
		if err != nil {
			return nil, err
		}
		scope.Sources[source.ID] = ScopedSource{Digest: digest, Ref: SourceRef(source, digest)}
	}
	return scope, nil
}

// ArtifactScopeIndex lists exact artifact versions frozen for an attempt.
func ArtifactScopeIndex(scope *ReadScope) string {
	if scope == nil || len(scope.Artifacts) == 0 {
		return ""
	}
	type entry struct {
		id      string
		version int
		typ     string
		title   string
	}
	entries := []entry{}
	for id, versions := range scope.Artifacts {
		for _, version := range versions {
			entries = append(entries, entry{id: id, version: version.Version, typ: version.Type, title: version.Title})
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
		line := fmt.Sprintf("- %s@%d type=%s title=%q\n", entry.id, entry.version, BoundedField(entry.typ, 40), BoundedField(entry.title, 200))
		if text.Len()+len(line) > budget {
			fmt.Fprintf(&text, "- … %d more frozen artifact versions omitted from this index; their exact refs remain in the upstream handoff or get_task\n", len(entries)-i)
			break
		}
		text.WriteString(line)
	}
	return text.String()
}

// SourceRef binds a capture's immutable coordinates and content digest.
func SourceRef(source domconv.Source, digest string) string {
	return fmt.Sprintf("source:%s:%d-%d:%s:%s:%s:%s", source.Kind, source.StartLine, source.EndLine, source.URL, source.Path, source.SHA256, digest)
}

// SourceDigest returns the capture-time digest when present, otherwise hashes exact stored bytes.
func SourceDigest(tx *store.Tx, source domconv.Source) (string, error) {
	if source.ContentDigest != "" {
		return source.ContentDigest, nil
	}
	exact, err := tx.Source(source.ID)
	if err != nil {
		return "", err
	}
	return domid.ContentDigestString(exact.Content), nil
}

// SourceVisibleToRun reports whether a captured source is visible to run.
func SourceVisibleToRun(tx *store.Tx, run domexec.Run, source domconv.Source) (bool, error) {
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

// TaskChainSources collects all capture metadata visible to run across its thread and task chain.
func TaskChainSources(tx *store.Tx, run domexec.Run) ([]domconv.Source, error) {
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
			visible, err := SourceVisibleToRun(tx, run, source)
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

// SourcesByIDs reconstructs exactly the capture metadata an attempt was dispatched with.
func SourcesByIDs(tx *store.Tx, run domexec.Run, ids []string) ([]domconv.Source, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	available, err := TaskChainSources(tx, run)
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

// ReadContextInput is the parsed request for paging a frozen message or artifact.
type ReadContextInput struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Version  int    `json:"version"`
	Field    string `json:"field"`
	Cursor   string `json:"cursor"`
	MaxBytes int    `json:"max_bytes"`
}

// ReadContext pages one committed message or artifact within scope and returns
// the bounded wire JSON plus the canonical exposure reference to record.
func ReadContext(ctx stdctx.Context, db *store.Store, run domexec.Run, scope *ReadScope, in ReadContextInput) (string, string, error) {
	if in.Kind != "message" && in.Kind != "artifact" {
		return "", "", errors.New("read_context kind must be message or artifact")
	}
	field := in.Field
	if field == "" {
		field = "body"
	}
	if field != "body" && field != "artifact_json" {
		return "", "", errors.New("read_context field must be body or artifact_json")
	}
	if in.Kind == "message" && field != "body" {
		return "", "", errors.New("read_context field=artifact_json applies only to artifacts")
	}
	if in.Version < 0 {
		return "", "", errors.New("read_context version must be a positive integer when provided")
	}
	maxBytes := in.MaxBytes
	if maxBytes == 0 {
		maxBytes = domid.MaxTextPageBytes
	}
	if maxBytes < 1 || maxBytes > domid.MaxTextPageBytes {
		return "", "", fmt.Errorf("read_context max_bytes must be between 1 and %d", domid.MaxTextPageBytes)
	}
	if scope == nil {
		return "", "", errors.New("read_context has no frozen input scope")
	}
	switch in.Kind {
	case "message":
		entry, ok := scope.Messages[in.ID]
		fromArchive := false
		var archived ArchivedMessage
		if !ok {
			scope.mu.Lock()
			archived, fromArchive = scope.ArchiveMessages[in.ID]
			scope.mu.Unlock()
			if !fromArchive {
				return "", "", errors.New("message is outside this attempt's committed context")
			}
			entry = ScopedMessage{Digest: archived.Digest, Version: archived.ContentBytes, Format: archived.Format}
		}
		var message domconv.Message
		var content string
		var absolute, total int
		var hasMore bool
		var nextCursor string
		if err := db.Read(ctx, func(tx *store.Tx) error {
			var err error
			message, err = tx.MessageMeta(in.ID)
			if err != nil {
				return err
			}
			format := message.Format()
			total = message.ContentBytes
			if fromArchive && entry.Digest == "" {
				if entry.Version > 0 && total != entry.Version {
					return errors.New("message content changed after this attempt was dispatched")
				}
				if format != entry.Format {
					return errors.New("message content changed after this attempt was dispatched")
				}
				digest, version, resolvedFormat, digestErr := tx.MessageDigest(in.ID)
				if digestErr != nil {
					return digestErr
				}
				if version != total || resolvedFormat != format {
					return errors.New("message content changed after this attempt was dispatched")
				}
				entry.Digest = digest
				entry.Version = version
				entry.Format = resolvedFormat
				scope.mu.Lock()
				if cur, exists := scope.ArchiveMessages[in.ID]; exists {
					cur.Digest = digest
					cur.ContentBytes = version
					cur.Format = resolvedFormat
					scope.ArchiveMessages[in.ID] = cur
				}
				scope.mu.Unlock()
			} else if total != entry.Version || format != entry.Format {
				return errors.New("message content changed after this attempt was dispatched")
			}
			seq, offset := 1, 0
			if in.Cursor != "" {
				value, decodeErr := decodeMessageCursor(in.Cursor)
				if decodeErr != nil {
					return decodeErr
				}
				if value.ID != in.ID || value.Format != format || value.Version != total || value.Digest != entry.Digest {
					return errors.New("cursor belongs to another message version")
				}
				seq, offset = value.Seq, value.Offset
			} else if !fromArchive {
				digest, _, _, digestErr := tx.MessageDigest(in.ID)
				if digestErr != nil {
					return digestErr
				}
				if digest != entry.Digest {
					return errors.New("message content changed after this attempt was dispatched")
				}
			}
			var err2 error
			content, seq, offset, absolute, hasMore, err2 = tx.MessageWindow(in.ID, seq, offset, maxBytes)
			if err2 != nil {
				return err2
			}
			if hasMore {
				raw, _ := json.Marshal(MessageCursor{ID: in.ID, Format: format, Version: total, Digest: entry.Digest, Seq: seq, Offset: offset})
				nextCursor = base64.RawURLEncoding.EncodeToString(raw)
			}
			return nil
		}); err != nil {
			return "", "", err
		}
		if message.ThreadID != run.ThreadID || message.Status != "completed" {
			return "", "", errors.New("message is no longer committed in this conversation")
		}
		if scope.MemberID != "" && !message.VisibleToMember(scope.MemberID) {
			return "", "", errors.New("message is outside this member's visibility scope")
		}
		result := map[string]any{
			"kind": "message", "id": message.ID, "content": content, "offset": absolute,
			"total_bytes": total, "has_more": hasMore, "next_cursor": nextCursor,
			"committed": true, "content_format": message.Format(),
			"agent_id": message.AgentID, "step_id": message.StepID,
		}
		wire, err := EncodeWire(result)
		return wire, "message:" + message.ID + ":" + entry.Digest, err
	case "artifact":
		versions := scope.Artifacts[in.ID]
		scope.mu.Lock()
		archVersions := slices.Clone(scope.ArchiveArtifacts[in.ID])
		scope.mu.Unlock()
		if len(versions) == 0 && len(archVersions) == 0 {
			return "", "", errors.New("artifact is outside this attempt's committed context")
		}
		version := in.Version
		if version <= 0 {
			unique := map[int]bool{}
			for _, v := range versions {
				unique[v.Version] = true
			}
			for _, v := range archVersions {
				unique[v.Version] = true
			}
			if len(unique) != 1 {
				return "", "", errors.New("artifact version is required: multiple selected versions exist for this ID")
			}
			for v := range unique {
				version = v
			}
		}
		var digest string
		foundHot := false
		foundArchive := false
		for _, candidate := range versions {
			if candidate.Version == version {
				digest = candidate.Digest
				foundHot = true
			}
		}
		if !foundHot {
			for _, candidate := range archVersions {
				if candidate.Version == version {
					digest = candidate.Digest
					foundArchive = true
				}
			}
		}
		if !foundHot && !foundArchive {
			return "", "", errors.New("artifact version is outside this attempt's committed context")
		}
		var artifact domconv.Artifact
		if err := db.Read(ctx, func(tx *store.Tx) error {
			var err error
			artifact, err = tx.Artifact(in.ID, version)
			return err
		}); err != nil {
			return "", "", err
		}
		if artifact.ThreadID != run.ThreadID {
			return "", "", errors.New("artifact belongs to another conversation")
		}
		if scope.MemberID != "" && !artifact.VisibleToMember(scope.MemberID) {
			return "", "", errors.New("artifact is outside this member's visibility scope")
		}
		computed := ArtifactDigest(artifact)
		if foundArchive && digest == "" {
			digest = computed
			scope.mu.Lock()
			list := scope.ArchiveArtifacts[in.ID]
			for i := range list {
				if list[i].Version == version {
					list[i].Digest = computed
				}
			}
			scope.ArchiveArtifacts[in.ID] = list
			scope.mu.Unlock()
		} else if computed != digest {
			return "", "", errors.New("artifact content changed after this attempt was dispatched")
		}
		exposureRef := fmt.Sprintf("artifact:%s@%d:%s", artifact.ID, artifact.Version, digest)
		if field == "artifact_json" {
			canonical := CanonicalArtifact(artifact)
			page, err := domid.PageText(domid.TextRef{Kind: "artifact", ID: artifact.ID, Version: artifact.Version}, canonical, in.Cursor, maxBytes)
			if err != nil {
				return "", "", err
			}
			wire, err := EncodeWire(map[string]any{
				"kind": "artifact", "id": artifact.ID, "version": artifact.Version,
				"field": "artifact_json", "content_format": "json", "content": page.Content,
				"offset": page.Offset, "total_bytes": page.TotalBytes, "has_more": page.HasMore,
				"next_cursor": page.NextCursor, "committed": true, "content_sha256": digest,
			})
			return wire, exposureRef, err
		}
		page, err := domid.PageText(domid.TextRef{Kind: "artifact", ID: artifact.ID, Version: artifact.Version}, artifact.Body, in.Cursor, maxBytes)
		if err != nil {
			return "", "", err
		}
		result := map[string]any{
			"kind": "artifact", "id": artifact.ID, "version": artifact.Version, "field": "body",
			"type": artifact.Type, "title": artifact.Title, "content": page.Content,
			"offset": page.Offset, "total_bytes": page.TotalBytes, "has_more": page.HasMore,
			"next_cursor": page.NextCursor, "committed": true, "content_sha256": digest,
			"source_ids": artifact.SourceIDs, "limitations": artifact.Limitations, "findings": artifact.Findings,
		}
		encoded, err := EncodeWire(result)
		if err != nil {
			delete(result, "findings")
			delete(result, "source_ids")
			delete(result, "limitations")
			result["structured_omitted"] = true
			result["structured_field"] = "artifact_json"
			encoded, err = EncodeWire(result)
		}
		return encoded, exposureRef, err
	}
	return "", "", errors.New("unsupported read_context kind")
}

// ListHistoryInput is the parsed request for browsing or searching archived history.
type ListHistoryInput struct {
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
	Query  string `json:"query"`
}

// ListHistory browses or searches older committed conversation messages and their
// delivered artifact references within scope.
func ListHistory(ctx stdctx.Context, db *store.Store, scope *ReadScope, in ListHistoryInput) (string, error) {
	if err := ctx.Err(); err != nil {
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
	catalog := scope.HistoryCatalog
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
	err := db.Read(ctx, func(tx *store.Tx) error {
		for idx := offset; idx < len(catalog); idx++ {
			entry := catalog[idx]
			previewLimit := 800
			if lowerQuery != "" {
				previewLimit = 2048
			}
			previewMsg, readErr := tx.MessagePreview(entry.ID, previewLimit)
			if readErr != nil {
				continue
			}
			artifactRefs := []string{}
			if scope.DeliveryMsgIDs[entry.ID] {
				for _, ref := range scope.RunArtifacts[entry.RunID] {
					artifactRefs = append(artifactRefs, fmt.Sprintf("%s@%d", ref.ID, ref.Version))
				}
			}
			if lowerQuery != "" {
				haystack := strings.ToLower(entry.ID + "\n" + entry.AgentName + "\n" + entry.Role + "\n" + previewMsg.Content + "\n" + strings.Join(artifactRefs, " "))
				if !strings.Contains(haystack, lowerQuery) {
					continue
				}
			}
			if len(matches) >= limit {
				hasMore = true
				break
			}
			item := map[string]any{
				"message_id": entry.ID,
				"run_id":     entry.RunID,
				"role":       entry.Role,
				"agent_id":   entry.AgentID,
				"agent_name": entry.AgentName,
				"created_at": entry.CreatedAt,
				"preview":    BoundedField(strings.Join(strings.Fields(previewMsg.Content), " "), 200),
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
		return EncodeWire(result)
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

// ReadSourceInput is the parsed request for paging one captured source.
type ReadSourceInput struct {
	SourceID string `json:"source_id"`
	Cursor   string `json:"cursor"`
	MaxBytes int    `json:"max_bytes"`
}

// ReadSource pages one exact captured source within this step's input scope and
// returns the wire JSON plus the canonical exposure reference.
func ReadSource(ctx stdctx.Context, db *store.Store, run domexec.Run, step domexec.Step, sources []domconv.Source, in ReadSourceInput) (string, string, error) {
	allowed := false
	for _, source := range sources {
		if source.ID == in.SourceID && source.VisibleToMember(step.AgentID) {
			allowed = true
		}
	}
	if !allowed {
		return "", "", errors.New("captured source is outside this step's input scope")
	}
	maxBytes := in.MaxBytes
	if maxBytes == 0 {
		maxBytes = domid.MaxTextPageBytes
	}
	if maxBytes < 1 || maxBytes > domid.MaxTextPageBytes {
		return "", "", fmt.Errorf("read_source max_bytes must be between 1 and %d", domid.MaxTextPageBytes)
	}
	var source domconv.Source
	visible := false
	if err := db.Read(ctx, func(tx *store.Tx) error {
		var err error
		source, err = tx.Source(in.SourceID)
		if err != nil {
			return err
		}
		visible, err = SourceVisibleToStep(tx, run, step, source)
		return err
	}); err != nil {
		return "", "", err
	}
	if !visible {
		return "", "", errors.New("captured source belongs to another conversation, member visibility scope or task chain")
	}
	page, err := ReadSourcePage(ctx, db, run, source, in.Cursor, maxBytes)
	if err != nil {
		return "", "", err
	}
	digest := source.ContentDigest
	if digest == "" {
		digest = domid.ContentDigestString(source.Content)
	}
	result := map[string]any{
		"id": source.ID, "source_id": source.ID, "kind": source.Kind, "title": source.Title,
		"url": source.URL, "path": source.Path, "start_line": source.StartLine, "end_line": source.EndLine,
		"sha256": source.SHA256, "captured_at": source.CapturedAt, "source_truncated": source.Truncated,
		"content": page.Content, "offset": page.Offset, "total_bytes": page.TotalBytes,
		"preview_truncated": page.HasMore, "has_more": page.HasMore, "next_cursor": page.NextCursor,
		"media_type": source.MediaType, "parse_status": source.ParseStatus, "parse_error": source.ParseError,
		"parse_quality": source.ParseQuality, "parser_version": source.ParserVersion, "source_locator": source.SourceLocator,
	}
	wire, err := EncodeWire(result)
	return wire, "source_id:" + source.ID + ":" + digest, err
}

// SourceListPage caps one list_sources page by item count.
const SourceListPage = 20

// ListSources pages metadata for captured sources visible to step.
func ListSources(ctx stdctx.Context, db *store.Store, run domexec.Run, step domexec.Step, sources []domconv.Source, cursorToken string, isSearchURL func(string) bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var visible []domconv.Source
	if db != nil {
		if err := db.Read(ctx, func(tx *store.Tx) error {
			var err error
			visible, err = FilterSourcesForStep(tx, run, step, sources)
			return err
		}); err != nil {
			return "", err
		}
	} else {
		visible = make([]domconv.Source, 0, len(sources))
		for _, source := range sources {
			if !source.VisibleToMember(step.AgentID) {
				continue
			}
			if source.ThreadID != "" && source.ThreadID != run.ThreadID {
				continue
			}
			visible = append(visible, source)
		}
	}
	offset := 0
	scope := sourceListScope(visible)
	if cursorToken != "" {
		if len(cursorToken) > 512 {
			return "", errors.New("source cursor is invalid")
		}
		decoded, err := base64.RawURLEncoding.DecodeString(cursorToken)
		if err != nil {
			return "", errors.New("source cursor is invalid")
		}
		var cursor sourceListCursor
		decoder := json.NewDecoder(bytes.NewReader(decoded))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&cursor) != nil || decoder.Decode(new(any)) != io.EOF {
			return "", errors.New("source cursor is invalid")
		}
		if cursor.Offset < 0 || cursor.Offset > len(visible) || cursor.Scope != scope {
			return "", errors.New("source cursor belongs to a different source list")
		}
		offset = cursor.Offset
	}
	capacity := min(SourceListPage, len(visible)-offset)
	items := make([]map[string]any, 0, capacity)
	for _, source := range visible[offset : offset+capacity] {
		strength := EvidenceStrength(source.Kind)
		if strength == "original" && isSearchURL != nil && isSearchURL(source.URL) {
			strength = "lead"
		}
		item := map[string]any{
			"source_id":         source.ID,
			"kind":              source.Kind,
			"title":             BoundedField(source.Title, 300),
			"url":               BoundedField(source.URL, 500),
			"path":              BoundedField(source.Path, 300),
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
		return EncodeWire(result)
	}
	low, high, best := 1, min(SourceListPage, len(items)), ""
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

// ArchiveScopeDigest returns a deterministic summary digest for archived scope items.
func ArchiveScopeDigest(scope *ReadScope) string {
	if scope == nil || (len(scope.ArchiveMessages) == 0 && len(scope.ArchiveArtifacts) == 0) {
		return ""
	}
	archiveParts := make([]string, 0, len(scope.ArchiveMessages)+len(scope.ArchiveArtifacts))
	for id, entry := range scope.ArchiveMessages {
		archiveParts = append(archiveParts, fmt.Sprintf("m:%s:%d:%s", id, entry.ContentBytes, entry.Format))
	}
	for id, versions := range scope.ArchiveArtifacts {
		for _, version := range versions {
			archiveParts = append(archiveParts, fmt.Sprintf("a:%s@%d", id, version.Version))
		}
	}
	sort.Strings(archiveParts)
	return domid.ContentDigestString(strings.Join(archiveParts, "\n"))
}

// EncodeWire marshals a bounded JSON payload respecting MaxTextPageWireBytes.
func EncodeWire(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	if len(encoded) > domid.MaxTextPageWireBytes {
		return "", errors.New("read result exceeds the 64 KiB wire budget; request a smaller page")
	}
	return string(encoded), nil
}

// BoundedField truncates text to limit runes with a trailing ellipsis.
func BoundedField(value string, limit int) string {
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return value
}

// MessageCursor binds a read_context message page cursor to an exact version and digest.
type MessageCursor struct {
	ID      string `json:"id"`
	Format  string `json:"format"`
	Version int    `json:"version"`
	Digest  string `json:"digest"`
	Seq     int    `json:"seq"`
	Offset  int    `json:"offset"`
}

func decodeMessageCursor(token string) (MessageCursor, error) {
	var value MessageCursor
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

type sourceListCursor struct {
	Offset int    `json:"offset"`
	Scope  string `json:"scope"`
}

type historyListCursor struct {
	Offset int    `json:"offset"`
	Query  string `json:"query,omitempty"`
	Scope  string `json:"scope"`
}

// EvidenceStrength classifies a capture without reading it.
func EvidenceStrength(kind string) string {
	switch kind {
	case "file", "web", "html", "native_file", "diff", "test",
		"csv", "tsv", "pdf", "docx", "xlsx", "pptx",
		"doc", "rtf", "odt", "wordml", "webarchive":
		return "original"
	case "native_web":
		return "observation"
	default:
		return "lead"
	}
}

func sourceListScope(sources []domconv.Source) string {
	ids := make([]string, 0, len(sources))
	for _, source := range sources {
		ids = append(ids, source.ID)
	}
	return domid.ContentDigestString(strings.Join(ids, "\n"))
}

func historyCatalogScope(entries []HistoryCatalogEntry) string {
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	return domid.ContentDigestString(strings.Join(ids, "\n"))
}
