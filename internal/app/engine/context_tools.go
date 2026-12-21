package engine

import (
	"context"
	"encoding/json"
	"fmt"
	cliadapter "github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"slices"
	"sort"
	"strings"

	appctx "github.com/AcSunday/cocogem/internal/context"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"

	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/tool/registry"
	toolweb "github.com/AcSunday/cocogem/internal/tool/web"
)

type (
	readScope      = appctx.ReadScope
	scopedSource   = appctx.ScopedSource
	scopedMessage  = appctx.ScopedMessage
	scopedArtifact = appctx.ScopedArtifact
	messageCursor  = appctx.MessageCursor
)

func buildReadScope(tx *store.Tx, run domexec.Run, step domexec.Step, historyIDs []string, sources []domconv.Source) (*readScope, error) {
	return appctx.BuildReadScope(tx, run, step, historyIDs, sources)
}

func artifactScopeIndex(scope *readScope) string { return appctx.ArtifactScopeIndex(scope) }

func sourceRef(source domconv.Source, digest string) string { return appctx.SourceRef(source, digest) }

func splitArtifactRef(ref string) (string, int) { return appctx.SplitArtifactRef(ref) }

func contentDigest(value string) string { return domid.ContentDigestString(value) }

func canonicalArtifact(a domconv.Artifact) string { return appctx.CanonicalArtifact(a) }

func artifactDigest(a domconv.Artifact) string { return appctx.ArtifactDigest(a) }

func sourceDigest(tx *store.Tx, source domconv.Source) (string, error) {
	return appctx.SourceDigest(tx, source)
}

func messageDigest(tx *store.Tx, id string) (string, int, string, error) {
	return tx.MessageDigest(id)
}

func sourceVisibleToRun(tx *store.Tx, run domexec.Run, source domconv.Source) (bool, error) {
	return appctx.SourceVisibleToRun(tx, run, source)
}

func taskChainSources(tx *store.Tx, run domexec.Run) ([]domconv.Source, error) {
	return appctx.TaskChainSources(tx, run)
}

func sourcesByIDs(tx *store.Tx, run domexec.Run, ids []string) ([]domconv.Source, error) {
	return appctx.SourcesByIDs(tx, run, ids)
}

const sourceListPage = appctx.SourceListPage

func sealHandoff(tx *store.Tx, handoff *Handoff) error {
	return appctx.SealHandoff(tx, handoff)
}

func boundedField(value string, limit int) string { return appctx.BoundedField(value, limit) }

func evidenceStrength(kind string) string { return appctx.EvidenceStrength(kind) }

// checkpointArtifactDigest hashes deliverable content while normalizing every
// source UUID to its canonical capture reference.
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
	return domid.ContentDigest(encoded), nil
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
			digest = domid.ContentDigestString(source.Content)
		}
		refs = append(refs, appctx.SourceRef(source, digest))
	}
	sort.Strings(refs)
	return slices.Compact(refs), nil
}

func (e *Engine) readContext(ctx context.Context, run domexec.Run, step domexec.Step, scope *readScope, raw json.RawMessage) (string, error) {
	return e.readContextForAttempt(ctx, run, step, scope, raw, "")
}

func (e *Engine) readContextForAttempt(ctx context.Context, run domexec.Run, step domexec.Step, scope *readScope, raw json.RawMessage, attemptID string) (string, error) {
	var in appctx.ReadContextInput
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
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
	wire, exposureRef, err := appctx.ReadContext(ctx, e.Store, run, scope, in)
	if err != nil {
		return "", err
	}
	if exposureRef != "" {
		if err := e.recordAttemptExposure(ctx, attemptID, exposureRef); err != nil {
			return "", err
		}
	}
	return wire, nil
}

func (e *Engine) listHistory(ctx context.Context, run domexec.Run, step domexec.Step, scope *readScope, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var in appctx.ListHistoryInput
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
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
	return appctx.ListHistory(ctx, e.Store, scope, in)
}

func (e *Engine) listSources(ctx context.Context, run domexec.Run, step domexec.Step, sources []domconv.Source, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var in struct {
		Cursor string `json:"cursor"`
	}
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
	}
	return appctx.ListSources(ctx, e.Store, run, step, sources, in.Cursor, toolweb.IsSearchResultURL)
}

func (e *Engine) readSource(ctx context.Context, run domexec.Run, sources []domconv.Source, raw json.RawMessage) (string, error) {
	return e.readSourceForAttempt(ctx, run, domexec.Step{}, sources, raw, "")
}

func (e *Engine) readSourceForAttempt(ctx context.Context, run domexec.Run, step domexec.Step, sources []domconv.Source, raw json.RawMessage, attemptID string) (string, error) {
	var in appctx.ReadSourceInput
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
	}
	wire, exposureRef, err := appctx.ReadSource(ctx, e.Store, run, step, sources, in)
	if err != nil {
		return "", err
	}
	if exposureRef != "" {
		if err := e.recordAttemptExposure(ctx, attemptID, exposureRef); err != nil {
			return "", err
		}
	}
	return wire, nil
}

// inputPlanDigest covers canonical inputs only: role/instruction/task, exact
// references with content digests, and actual model/connection/CLI.
func inputPlanDigest(tx *store.Tx, step domexec.Step, run domexec.Run, modelName string, connection contract.ConnectionInfo, adapter contract.AdapterInfo, scope *readScope, toolNames []string, sources []domconv.Source) (string, error) {
	return inputPlanDigestWithSkills(defaultSkillRegistry(), tx, step, run, modelName, connection, adapter, scope, toolNames, sources)
}

func inputPlanDigestWithSkills(reg *skill.Registry, tx *store.Tx, step domexec.Step, run domexec.Run, modelName string, connection contract.ConnectionInfo, adapter contract.AdapterInfo, scope *readScope, toolNames []string, sources []domconv.Source) (string, error) {
	return inputPlanDigestWithView(newStepSkillView(reg, run), tx, step, run, modelName, connection, adapter, scope, toolNames, sources)
}

func inputPlanDigestWithView(view *stepSkillView, tx *store.Tx, step domexec.Step, run domexec.Run, modelName string, connection contract.ConnectionInfo, adapter contract.AdapterInfo, scope *readScope, toolNames []string, sources []domconv.Source) (string, error) {
	if view == nil {
		view = newStepSkillView(defaultSkillRegistry(), run)
	}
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
		SkillSnapshot string   `json:"skill_snapshot,omitempty"`
		BundleDigest  string   `json:"bundle_digest,omitempty"`
		Roster        []string `json:"roster"`
		System        string   `json:"system_identity"`
		Audience      string   `json:"audience,omitempty"`
		VisibleTo     []string `json:"visible_to,omitempty"`
		BlindBatchID  string   `json:"blind_batch_id,omitempty"`
		UnsealedAt    string   `json:"unsealed_at,omitempty"`
		Refs          []string `json:"refs"`
	}
	member := domws.Agent{ID: step.AgentID}
	if index := slices.IndexFunc(run.Agents, func(a domws.Agent) bool { return a.ID == step.AgentID }); index >= 0 {
		member = run.Agents[index]
	}
	in := run.Input
	value := plan{
		AgentID: member.ID, AgentName: member.DisplayName, Handle: member.Handle,
		Role: step.Role, RoleProfile: member.RoleDescription, Capabilities: slices.Clone(member.Capabilities),
		Instruction: step.Instruction, OriginalTask: run.Input.Message, ResearchScope: in.ResearchScope,
		SourceURLs: slices.Clone(run.Input.SourceURLs), Executor: adapter.ID, Model: modelName,
		ContextSize: member.ContextSize, ThinkingLevel: member.ThinkingLevel,
		ResolvedModel: connection.ResolvedModel, Connection: connection.Identity,
		CLIIdentity: adapter.Identity, CLIProgram: adapter.Program, Adapter: adapter.Adapter,
		Tools: slices.Clone(toolNames), NativeTools: cliadapter.NativeTools(adapter.ID, toolNames, in.ResearchScope),
		System:       domid.ContentDigestString(systemIdentity(run, step, member)),
		Audience:     step.Audience,
		VisibleTo:    slices.Clone(step.VisibleTo),
		BlindBatchID: step.BlindBatchID,
		UnsealedAt:   step.UnsealedAt,
	}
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
	for _, id := range view.enabledIDs() {
		value.Skills = append(value.Skills, id+"@"+run.SkillVersions[id])
	}
	value.SkillSnapshot = modernSkillSnapshot(run)
	if run.SkillIDs != nil {
		value.BundleDigest = run.SkillBundleDigest
	}
	roster := slices.Clone(run.Agents)
	slices.SortFunc(roster, func(a, b domws.Agent) int { return strings.Compare(a.ID, b.ID) })
	for _, a := range roster {
		current, err := tx.WorkspaceAgent(run.WorkspaceID, a.ID)
		enabled := err == nil && !current.Disabled
		effective := []string{}
		if enabled {
			effective = domperm.StandardToolCatalog()
		}
		slices.Sort(effective)
		value.Roster = append(value.Roster, fmt.Sprintf("%s:%s:%s:%t:%s", a.ID, a.Executor, a.Model, enabled, strings.Join(effective, ",")))
	}
	for id, entry := range scope.Messages {
		value.Refs = append(value.Refs, "message:"+id+":"+entry.Digest)
	}
	for id, versions := range scope.Artifacts {
		for _, version := range versions {
			value.Refs = append(value.Refs, fmt.Sprintf("artifact:%s@%d:%s", id, version.Version, version.Digest))
		}
	}
	if archiveDigest := appctx.ArchiveScopeDigest(scope); archiveDigest != "" {
		value.Refs = append(value.Refs, "archive_scope:"+archiveDigest)
	}
	for _, source := range sources {
		digest, err := appctx.SourceDigest(tx, source)
		if err != nil {
			return "", err
		}
		value.Refs = append(value.Refs, appctx.SourceRef(source, digest))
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
	return domid.ContentDigest(encoded), nil
}

func (e *Engine) planDigestFor(tx *store.Tx, run domexec.Run, step domexec.Step, adapter contract.AdapterInfo, connection contract.ConnectionInfo, sourceIDs []string) (string, error) {
	return e.planDigestWithView(nil, tx, run, step, adapter, connection, sourceIDs)
}

func (e *Engine) planDigestWithView(view *stepSkillView, tx *store.Tx, run domexec.Run, step domexec.Step, adapter contract.AdapterInfo, connection contract.ConnectionInfo, sourceIDs []string) (string, error) {
	member := domws.Agent{ID: step.AgentID}
	if index := slices.IndexFunc(run.Agents, func(a domws.Agent) bool { return a.ID == step.AgentID }); index >= 0 {
		member = run.Agents[index]
	}
	previews, err := tx.MessagePreviews(run.ThreadID, e.historyPreviewBytes(run))
	if err != nil {
		return "", err
	}
	previews = appctx.FilterMessagesForMember(previews, step.AgentID)
	limits := e.historyLimitsFor(member)
	selected := recentHistory(previews, run.ID, limits.Messages, limits.Tokens)
	historyIDs := make([]string, 0, len(selected))
	for _, message := range selected {
		historyIDs = append(historyIDs, message.ID)
	}
	rawSources, err := sourcesByIDs(tx, run, sourceIDs)
	if err != nil {
		return "", err
	}
	sources, err := appctx.FilterSourcesForStep(tx, run, step, rawSources)
	if err != nil {
		return "", err
	}
	scope, err := buildReadScope(tx, run, step, historyIDs, sources)
	if err != nil {
		return "", err
	}
	if view == nil {
		view = newStepSkillView(e.SkillRegistry(), run)
	}
	return inputPlanDigestWithView(view, tx, step, run, member.Model, connection, adapter, scope, e.allowedTools(run, member, step), sources)
}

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
		digest, version, _, err := tx.MessageDigest(message.ID)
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
			continue
		}
		digest, err := appctx.SourceDigest(tx, source)
		if err != nil {
			return "", err
		}
		lines[appctx.SourceRef(source, digest)] = true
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
	return domid.ContentDigestString(strings.Join(sorted, "\n")), nil
}
