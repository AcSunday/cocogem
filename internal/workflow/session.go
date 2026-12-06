package workflow

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/agent"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type sessionInput struct {
	run        domexec.Run
	step       domexec.Step
	member     domws.Agent
	adapter    agent.AdapterInfo
	connection agent.ConnectionInfo
	attempt    domexec.Attempt
	sources    []domconv.Source
}

func prepareExecutionSession(tx *store.Tx, in sessionInput) (domexec.ExecutionSession, error) {
	if in.run.TaskID == "" && in.run.ThreadID == "" {
		return domexec.ExecutionSession{}, nil
	}
	// Visibility is bound to the global permission epoch frozen on this Run.
	// Retired workspace grants are history: their epoch must not keep an old
	// session alive after a full_access -> workspace_autonomous -> full_access round trip.
	visibilityEpoch := max(1, in.run.PermissionEpoch)
	exposed := make([]string, 0, len(in.sources))
	for _, source := range in.sources {
		digest, err := sourceDigest(tx, source)
		if err != nil {
			return domexec.ExecutionSession{}, err
		}
		exposed = append(exposed, "source_id:"+source.ID+":"+digest)
	}
	// Record committed thread messages already visible at this boundary so
	// subsequent resumed turns send only truly new messages (true delta).
	if msgs, err := tx.Messages(in.run.ThreadID); err == nil {
		for _, msg := range msgs {
			if msg.Status == "completed" && strings.TrimSpace(msg.Content) != "" && msg.StepID != in.step.ID {
				exposed = append(exposed, "message:"+msg.ID)
			}
		}
	}
	contextProtocol := "legacy-context/v1"
	if in.run.ContextRef != "" {
		manifest, err := tx.ContextManifest(in.run.ContextRef)
		if err != nil {
			return domexec.ExecutionSession{}, err
		}
		contextProtocol = "contextplan/v1;fresh-full-input"
		exposed = append(exposed, "context:"+manifest.ID+":"+manifest.ScopeDigest)
		for _, item := range manifest.Items {
			exposed = append(exposed, item.Ref+":"+item.Digest)
		}
		appended, err := tx.ContextScopeEntries(manifest.ID)
		if err != nil {
			return domexec.ExecutionSession{}, err
		}
		for _, item := range appended {
			exposed = append(exposed, item.Ref+":"+item.Digest)
		}
	}
	slices.Sort(exposed)
	exposed = slices.Compact(exposed)
	skills := []string{}
	for _, id := range enabledSkills(in.run) {
		skills = append(skills, id+"@"+in.run.SkillVersions[id])
	}
	slices.Sort(skills)
	grantActions := slices.Clone(in.run.GrantActions)
	slices.Sort(grantActions)
	adapterCapabilities := slices.Clone(in.adapter.Capabilities)
	slices.Sort(adapterCapabilities)
	// Both tiers now share the managed-session protocol: the adapter must prove
	// resume support, and the run's mode no longer decides whether continuity
	// exists at all.
	managed := slices.Contains(in.adapter.Capabilities, "session_resume_ack=supported")
	if managed {
		contextProtocol = "contextplan/v1;delta-v1"
	}
	fingerprintInput := struct {
		CLI                   string   `json:"cli"`
		Adapter               string   `json:"adapter"`
		CLIProgram            string   `json:"cli_program"`
		CLIIdentity           string   `json:"cli_identity"`
		CLIVersion            string   `json:"cli_version"`
		AdapterCapabilities   []string `json:"adapter_capabilities"`
		ResolvedModel         string   `json:"resolved_model"`
		ConnectionIdentity    string   `json:"connection_identity"`
		MemberID              string   `json:"member_id"`
		Role                  string   `json:"role"`
		Skills                []string `json:"skills"`
		TaskID                string   `json:"task_id"`
		RequestedMode         string   `json:"requested_execution_mode"`
		EffectiveMode         string   `json:"effective_execution_mode"`
		UnenforcedConstraints []string `json:"unenforced_constraints"`
		ExecutionRef          string   `json:"execution_ref"`
		ExecutionRoot         string   `json:"execution_root"`
		PermissionEpoch       int      `json:"permission_epoch"`
		GrantSnapshot         string   `json:"grant_snapshot"`
		GrantActions          []string `json:"grant_actions"`
		ContextProtocol       string   `json:"context_protocol"`
	}{
		CLI: in.member.Executor, Adapter: in.adapter.Adapter, CLIProgram: in.adapter.Program,
		CLIIdentity: in.adapter.Identity, CLIVersion: in.adapter.Version, AdapterCapabilities: adapterCapabilities,
		ResolvedModel: in.connection.ResolvedModel, ConnectionIdentity: in.connection.Identity,
		MemberID: in.member.ID, Role: in.step.Role, Skills: skills, TaskID: in.run.TaskID,
		RequestedMode: in.run.RequestedExecutionMode, EffectiveMode: in.run.EffectiveExecutionMode,
		UnenforcedConstraints: in.run.UnenforcedConstraints,
		ExecutionRef:          in.run.ExecutionRef, ExecutionRoot: in.run.ProjectRoot(),
		PermissionEpoch: in.run.PermissionEpoch,
		GrantSnapshot:   in.run.GrantSnapshot, GrantActions: grantActions, ContextProtocol: contextProtocol,
	}
	encoded, err := json.Marshal(fingerprintInput)
	if err != nil {
		return domexec.ExecutionSession{}, err
	}
	fingerprint := contentDigest(string(encoded))
	contextEpoch := 1
	existing, err := tx.Sessions(sessionScope(in.run))
	if err != nil {
		return domexec.ExecutionSession{}, err
	}
	for _, session := range existing {
		if session.MemberID == in.member.ID {
			contextEpoch = max(contextEpoch, session.ContextEpoch+1)
		}
	}
	now := domid.Now()
	prepared := domexec.ExecutionSession{
		ID: domid.NewID(), ThreadID: in.run.ThreadID, TaskID: in.run.TaskID, MemberID: in.member.ID, Role: in.step.Role,
		WorkRoot:        in.run.ProjectRoot(),
		ExecutionBranch: in.run.ExecutionRef, Fingerprint: fingerprint,
		ContextEpoch: contextEpoch, VisibilityEpoch: visibilityEpoch,
		ExposedRefs: exposed, ExposureDigest: contentDigest(strings.Join(exposed, "\n")),
		Adapter: in.adapter.Adapter, Acknowledgement: "resume_unsupported", Status: "fresh_only",
		CreatedAt: now, UpdatedAt: now,
	}
	if managed && !isIndependentReview(in.step) {
		prepared.Status, prepared.Acknowledgement = "active", "awaiting_runner_ack"
	} else if isIndependentReview(in.step) {
		// Disposable reviewer/critic steps MUST always start a fresh ephemeral
		// session so round-2 reviews never try to resume a destroyed verify_dir.
		managed = false
		prepared.Status, prepared.Acknowledgement = "fresh_only", "ephemeral_review"
	}
	for _, session := range existing {
		// A different working root (an applied or discarded candidate) has no
		// continuous context, so it rolls a new native session.
		if !managed || !sessionReuseEligible(session, fingerprint, visibilityEpoch) ||
			session.MemberID != in.member.ID || session.Role != in.step.Role ||
			session.ExecutionBranch != in.run.ExecutionRef || session.NativeSessionID == "" ||
			session.WorkRoot != in.run.ProjectRoot() {
			continue
		}
		prepared.ID, prepared.NativeSessionID = session.ID, session.NativeSessionID
		prepared.CreatedAt = session.CreatedAt
		prepared.AcknowledgedExposedRefs = slices.Clone(session.AcknowledgedExposedRefs)
		if prepared.AcknowledgedExposedRefs == nil {
			// Sessions written before the separate receipt ledger already proved
			// their initial input. Keep that compatibility without losing new deltas.
			prepared.AcknowledgedExposedRefs = slices.Clone(session.ExposedRefs)
		}
		prepared.ExposedRefs = append(prepared.ExposedRefs, session.ExposedRefs...)
		slices.Sort(prepared.ExposedRefs)
		prepared.ExposedRefs = slices.Compact(prepared.ExposedRefs)
		prepared.ExposureDigest = contentDigest(strings.Join(prepared.ExposedRefs, "\n"))
		break
	}
	return prepared, nil
}

func sessionReuseEligible(session domexec.ExecutionSession, fingerprint string, visibilityEpoch int) bool {
	acknowledged := session.Acknowledgement == "fresh_acknowledged" || session.Acknowledgement == "resume_acknowledged"
	return session.Status == "active" && acknowledged && session.Fingerprint == fingerprint && session.VisibilityEpoch == visibilityEpoch
}

func updateNativeSession(tx *store.Tx, attempt domexec.Attempt, nativeSessionID string) error {
	if attempt.ExecutionSessionRef == "" {
		return nil
	}
	session, err := tx.Session(attempt.ExecutionSessionRef)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if attempt.SessionMode == "resume" {
		if session.NativeSessionID == "" || nativeSessionID != session.NativeSessionID {
			return errors.New("native CLI resumed a different session identity")
		}
		session.Acknowledgement = "resume_acknowledged"
	} else if session.Status == "active" {
		session.Acknowledgement = "fresh_acknowledged"
	} else {
		session.Acknowledgement = "fresh_started_resume_unsupported"
	}
	session.NativeSessionID = nativeSessionID
	if session.Status == "active" {
		session.AcknowledgedExposedRefs = slices.Clone(session.ExposedRefs)
	}
	session.UpdatedAt = domid.Now()
	return tx.SaveSession(session)
}

// sessionScope is the owning scope of a managed native session: the durable task
// when present, else the conversation.
func sessionScope(run domexec.Run) string {
	if run.TaskID != "" {
		return run.TaskID
	}
	return run.ThreadID
}

// sealExecutionSession retires one native session for good. Sealing keeps the
// ledger row (and its exposure evidence) readable while making it unusable for
// reuse, so an overflowing or corrupt native context can never be resumed and
// is replaced by a fresh session with a continuity capsule.
func sealExecutionSession(tx *store.Tx, sessionID string) error {
	if sessionID == "" {
		return nil
	}
	session, err := tx.Session(sessionID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if session.Status == "sealed" {
		return nil
	}
	session.Status = "sealed"
	session.Acknowledgement = "sealed"
	session.UpdatedAt = domid.Now()
	return tx.SaveSession(session)
}
