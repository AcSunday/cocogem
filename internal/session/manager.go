// Package session manages ExecutionSession lifecycle, compact continuity
// fingerprints (including WorkRoot for Guardrail 3), session_delta/v1 payloads,
// auto-sealing and ContinuityCapsule recovery snapshots.
// It imports only L5 domain/storage packages and L3 internal/context.
package session

import (
	"slices"
	"strings"

	appctx "github.com/AcSunday/cocogem/internal/context"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// AdapterMeta is the non-secret CLI adapter identity frozen on an attempt.
type AdapterMeta struct {
	Adapter      string
	Program      string
	Identity     string
	Version      string
	Capabilities []string
}

// ConnectionMeta is the resolved model/upstream identity frozen on an attempt.
type ConnectionMeta struct {
	ResolvedModel string
	Identity      string
}

// PrepareInput carries all immutable inputs needed to prepare or reuse a
// managed native execution session.
type PrepareInput struct {
	Run           domexec.Run
	Step          domexec.Step
	Member        domws.Agent
	Adapter       AdapterMeta
	Connection    ConnectionMeta
	Attempt       domexec.Attempt
	Scope         *appctx.ReadScope
	Sources       []domconv.Source
	EnabledSkills []string
	// SkillSnapshot carries the modern Run's frozen SkillSnapshot hash (which
	// folds `_shared` digest even when only project/user skills are enabled).
	// Empty for legacy Runs (Run.SkillIDs == nil) to preserve historical
	// session fingerprints.
	SkillSnapshot string
	BundleDigest  string
	// MemoryContinuityDigest covers only stable workspace memory enablement and
	// required hard constraints, keeping volatile per-turn optional recall hits
	// out of the continuity fingerprint so prompt caches stay warm.
	MemoryContinuityDigest string
}

// Prepare computes the compact continuity fingerprint for one attempt and
// either reuses an acknowledged matching session under the same immutable
// ContinuityScopeID or opens a fresh session.
//
// Guardrail 3: WorkRoot (in.Run.ProjectRoot()) is part of BOTH the fingerprint
// and the reuse check, so promoting a plain chat (Workspace.Root) into an
// isolated candidate worktree (CandidateRoot) keeps the same ContinuityScopeID
// while cleanly rolling a fresh native session whose CLI cwd enters the worktree.
func Prepare(tx *store.Tx, in PrepareInput) (domexec.ExecutionSession, error) {
	if in.Run.TaskID == "" && in.Run.ThreadID == "" {
		return domexec.ExecutionSession{}, nil
	}
	scopeID := tx.ResolveContinuityScope(in.Run.ThreadID, in.Run.TaskID)
	visibilityEpoch := max(1, in.Run.PermissionEpoch)

	exposed := make([]string, 0, len(in.Sources))
	visibleSourceIDs := make(map[string]bool, len(in.Sources))
	for _, source := range in.Sources {
		if !source.VisibleToMember(in.Step.AgentID) {
			continue
		}
		visibleSourceIDs[source.ID] = true
		digest, err := appctx.SourceDigest(tx, source)
		if err != nil {
			return domexec.ExecutionSession{}, err
		}
		exposed = append(exposed, sourceExposureRef(source.ID, digest))
	}
	// Record ONLY committed thread messages genuinely visible to this step so
	// sealed blind or hidden private messages are never prematurely acknowledged;
	// after blind unsealing they will be delivered via session_delta/v1.
	retryAncestors, err := appctx.RetryAncestorRunIDs(tx, in.Run)
	if err != nil {
		return domexec.ExecutionSession{}, err
	}
	if msgs, err := tx.Messages(in.Run.ThreadID); err == nil && in.Attempt.Recovery != "memory_context_reset" {
		for _, msg := range msgs {
			if msg.Status != "completed" || strings.TrimSpace(msg.Content) == "" || msg.StepID == in.Step.ID {
				continue
			}
			if !messageVisibleForSession(in.Run, in.Step, msg, in.Scope, retryAncestors, true) {
				continue
			}
			exposed = append(exposed, "message:"+msg.ID)
		}
	}
	contextProtocol := "legacy-context/v1"
	if in.Run.ContextRef != "" {
		manifest, err := tx.ContextManifest(in.Run.ContextRef)
		if err != nil {
			return domexec.ExecutionSession{}, err
		}
		contextProtocol = "context/v2;fresh-full-input"
		exposed = append(exposed, "context:"+manifest.ID+":"+manifest.ScopeDigest)
		addContextItem := func(itemRef, itemKind, itemDigest string) {
			if itemKind == "source" && !sourceItemVisible(tx, in.Run, in.Step, itemRef, visibleSourceIDs) {
				return
			}
			exposed = append(exposed, itemRef+":"+itemDigest)
		}
		for _, item := range manifest.Items {
			addContextItem(item.Ref, item.Kind, item.Digest)
		}
		appended, err := tx.ContextScopeEntries(manifest.ID)
		if err != nil {
			return domexec.ExecutionSession{}, err
		}
		for _, item := range appended {
			addContextItem(item.Ref, item.Kind, item.Digest)
		}
	}
	slices.Sort(exposed)
	exposed = slices.Compact(exposed)

	skills := make([]string, 0, len(in.EnabledSkills))
	for _, id := range in.EnabledSkills {
		skills = append(skills, id+"@"+in.Run.SkillVersions[id])
	}
	slices.Sort(skills)
	skillSnapshot := in.SkillSnapshot
	if skillSnapshot == "" && in.Run.SkillIDs != nil {
		skillSnapshot = in.Run.SkillSnapshot
	}
	bundleDigest := in.BundleDigest
	if bundleDigest == "" && in.Run.SkillIDs != nil {
		bundleDigest = in.Run.SkillBundleDigest
	}

	grantActions := slices.Clone(in.Run.GrantActions)
	slices.Sort(grantActions)
	adapterCapabilities := slices.Clone(in.Adapter.Capabilities)
	slices.Sort(adapterCapabilities)

	managed := slices.Contains(in.Adapter.Capabilities, "session_resume_ack=supported")
	if managed {
		contextProtocol = "context/v2;delta-v1"
	}

	workRoot := in.Run.ProjectRoot()
	fingerprint := domid.ContentDigestJSON(struct {
		CLI                    string   `json:"cli"`
		Adapter                string   `json:"adapter"`
		CLIProgram             string   `json:"cli_program"`
		CLIIdentity            string   `json:"cli_identity"`
		CLIVersion             string   `json:"cli_version"`
		AdapterCapabilities    []string `json:"adapter_capabilities"`
		ResolvedModel          string   `json:"resolved_model"`
		ConnectionIdentity     string   `json:"connection_identity"`
		MemberID               string   `json:"member_id"`
		Role                   string   `json:"role"`
		Skills                 []string `json:"skills"`
		SkillSnapshot          string   `json:"skill_snapshot,omitempty"`
		BundleDigest           string   `json:"bundle_digest,omitempty"`
		MemoryContinuityDigest string   `json:"memory_continuity_digest,omitempty"`
		TaskID                 string   `json:"task_id"`
		RequestedMode          string   `json:"requested_execution_mode"`
		EffectiveMode          string   `json:"effective_execution_mode"`
		UnenforcedConstraints  []string `json:"unenforced_constraints"`
		ExecutionRef           string   `json:"execution_ref"`
		WorkRoot               string   `json:"work_root"`
		PermissionEpoch        int      `json:"permission_epoch"`
		GrantSnapshot          string   `json:"grant_snapshot"`
		GrantActions           []string `json:"grant_actions"`
		ContextProtocol        string   `json:"context_protocol"`
	}{
		CLI:                    in.Member.Executor,
		Adapter:                in.Adapter.Adapter,
		CLIProgram:             in.Adapter.Program,
		CLIIdentity:            in.Adapter.Identity,
		CLIVersion:             in.Adapter.Version,
		AdapterCapabilities:    adapterCapabilities,
		ResolvedModel:          in.Connection.ResolvedModel,
		ConnectionIdentity:     in.Connection.Identity,
		MemberID:               in.Member.ID,
		Role:                   in.Step.Role,
		Skills:                 skills,
		SkillSnapshot:          skillSnapshot,
		BundleDigest:           bundleDigest,
		MemoryContinuityDigest: in.MemoryContinuityDigest,
		TaskID:                 in.Run.TaskID,
		RequestedMode:          in.Run.RequestedExecutionMode,
		EffectiveMode:          in.Run.EffectiveExecutionMode,
		UnenforcedConstraints:  in.Run.UnenforcedConstraints,
		ExecutionRef:           in.Run.ExecutionRef,
		WorkRoot:               workRoot,
		PermissionEpoch:        in.Run.PermissionEpoch,
		GrantSnapshot:          in.Run.GrantSnapshot,
		GrantActions:           grantActions,
		ContextProtocol:        contextProtocol,
	})

	contextEpoch := 1
	existing, err := tx.Sessions(scopeID)
	if err != nil {
		return domexec.ExecutionSession{}, err
	}
	for _, sess := range existing {
		if sess.MemberID == in.Member.ID {
			contextEpoch = max(contextEpoch, sess.ContextEpoch+1)
		}
	}

	now := domid.Now()
	prepared := domexec.ExecutionSession{
		ID:                domid.NewID(),
		ThreadID:          in.Run.ThreadID,
		TaskID:            in.Run.TaskID,
		ContinuityScopeID: scopeID,
		MemberID:          in.Member.ID,
		Role:              in.Step.Role,
		WorkRoot:          workRoot,
		ExecutionBranch:   in.Run.ExecutionRef,
		Fingerprint:       fingerprint,
		ContextEpoch:      contextEpoch,
		VisibilityEpoch:   visibilityEpoch,
		ExposedRefs:       exposed,
		ExposureDigest:    domid.ContentDigestString(strings.Join(exposed, "\n")),
		Adapter:           in.Adapter.Adapter,
		Acknowledgement:   "resume_unsupported",
		Status:            "fresh_only",
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if managed {
		prepared.Status, prepared.Acknowledgement = "active", "awaiting_runner_ack"
	}

	for _, sess := range existing {
		if in.Attempt.Recovery == "memory_context_reset" || in.Step.Reassignment != nil || !managed || !ReuseEligible(sess, fingerprint, visibilityEpoch) ||
			sess.MemberID != in.Member.ID || sess.Role != in.Step.Role ||
			sess.ExecutionBranch != in.Run.ExecutionRef || sess.NativeSessionID == "" ||
			sess.WorkRoot != workRoot {
			continue
		}
		prepared.ID, prepared.NativeSessionID = sess.ID, sess.NativeSessionID
		prepared.CreatedAt = sess.CreatedAt
		prepared.AcknowledgedExposedRefs = slices.Clone(sess.AcknowledgedExposedRefs)
		if prepared.AcknowledgedExposedRefs == nil {
			prepared.AcknowledgedExposedRefs = slices.Clone(sess.ExposedRefs)
		}
		prepared.ExposedRefs = append(prepared.ExposedRefs, sess.ExposedRefs...)
		slices.Sort(prepared.ExposedRefs)
		prepared.ExposedRefs = slices.Compact(prepared.ExposedRefs)
		prepared.ExposureDigest = domid.ContentDigestString(strings.Join(prepared.ExposedRefs, "\n"))
		break
	}
	return prepared, nil
}

// ReuseEligible reports whether a persisted session row is active, runner-acked,
// and matches the exact fingerprint and visibility epoch.
func ReuseEligible(sess domexec.ExecutionSession, fingerprint string, visibilityEpoch int) bool {
	acknowledged := sess.Acknowledgement == "fresh_acknowledged" || sess.Acknowledgement == "resume_acknowledged"
	return sess.Status == "active" && acknowledged && sess.Fingerprint == fingerprint && sess.VisibilityEpoch == visibilityEpoch
}

// RecordAck persists the native CLI's session acknowledgement and promotes the
// current ExposedRefs into AcknowledgedExposedRefs for future delta calculation.
func RecordAck(tx *store.Tx, attempt domexec.Attempt, nativeSessionID string) error {
	if attempt.ExecutionSessionRef == "" {
		return nil
	}
	sess, err := tx.Session(attempt.ExecutionSessionRef)
	if err == store.ErrNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if attempt.SessionMode == "resume" {
		if sess.NativeSessionID == "" || nativeSessionID != sess.NativeSessionID {
			return &AckMismatchError{Expected: sess.NativeSessionID, Got: nativeSessionID}
		}
		sess.Acknowledgement = "resume_acknowledged"
	} else if sess.Status == "active" {
		sess.Acknowledgement = "fresh_acknowledged"
	} else {
		sess.Acknowledgement = "fresh_started_resume_unsupported"
	}
	sess.NativeSessionID = nativeSessionID
	if sess.Status == "active" {
		sess.AcknowledgedExposedRefs = slices.Clone(sess.ExposedRefs)
	}
	sess.UpdatedAt = domid.Now()
	return tx.SaveSession(sess)
}

func sourceExposureRef(id, digest string) string {
	return "source_id:" + id + ":" + digest
}

// AcknowledgeExposedRefs promotes mid-turn ExposedRefs into
// AcknowledgedExposedRefs on an active acknowledged session without mutating
// ExposedRefs or ExposureDigest.
func AcknowledgeExposedRefs(tx *store.Tx, sessionID string) error {
	if sessionID == "" {
		return nil
	}
	sess, err := tx.Session(sessionID)
	if err == store.ErrNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if sess.Status != "active" || (sess.Acknowledgement != "fresh_acknowledged" && sess.Acknowledgement != "resume_acknowledged") {
		return nil
	}
	if slices.Equal(sess.AcknowledgedExposedRefs, sess.ExposedRefs) {
		return nil
	}
	sess.AcknowledgedExposedRefs = slices.Clone(sess.ExposedRefs)
	sess.UpdatedAt = domid.Now()
	return tx.SaveSession(sess)
}

// AckMismatchError signals that a CLI resumed a different native session ID.
type AckMismatchError struct {
	Expected string
	Got      string
}

func (e *AckMismatchError) Error() string {
	return "native CLI resumed a different session identity"
}

// Seal retires one native session permanently while keeping its ledger row and
// exposure evidence readable.
func Seal(tx *store.Tx, sessionID string) error {
	if sessionID == "" {
		return nil
	}
	sess, err := tx.Session(sessionID)
	if err == store.ErrNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if sess.Status == "sealed" {
		return nil
	}
	sess.Status = "sealed"
	sess.Acknowledgement = "sealed"
	sess.UpdatedAt = domid.Now()
	return tx.SaveSession(sess)
}

// ShouldAutoSealError reports whether a failure on a resumed native session
// indicates overflow, signature corruption (e.g. truncated thinking after Stop)
// or invalid/missing native session identity so the host can seal the session
// and transparently restart fresh with a ContinuityCapsule.
func ShouldAutoSealError(failureKind string, err error) bool {
	if err == nil {
		return false
	}
	switch failureKind {
	case "context_overflow", "protocol", "host_input_limit":
		return true
	}
	lower := strings.ToLower(err.Error())
	for _, marker := range []string{
		"context_length_exceeded", "context window", "prompt is too long", "maximum context length",
		"thinking", "signature", "session not found", "no conversation found", "invalid session",
		"could not resume", "resume failed", "corrupt",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
