package engine

import (
	"github.com/AcSunday/cocogem/internal/adapter/contract"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/session"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type sessionInput struct {
	run                    domexec.Run
	step                   domexec.Step
	member                 domws.Agent
	adapter                contract.AdapterInfo
	connection             contract.ConnectionInfo
	attempt                domexec.Attempt
	scope                  *readScope
	sources                []domconv.Source
	skills                 *skill.Registry
	skillView              *stepSkillView
	memoryContinuityDigest string
}

func prepareExecutionSession(tx *store.Tx, in sessionInput) (domexec.ExecutionSession, error) {
	view := in.skillView
	if view == nil {
		view = newStepSkillView(in.skills, in.run)
	}
	return session.Prepare(tx, session.PrepareInput{
		Run:    in.run,
		Step:   in.step,
		Member: in.member,
		Adapter: session.AdapterMeta{
			Adapter:      in.adapter.Adapter,
			Program:      in.adapter.Program,
			Identity:     in.adapter.Identity,
			Version:      in.adapter.Version,
			Capabilities: in.adapter.Capabilities,
		},
		Connection: session.ConnectionMeta{
			ResolvedModel: in.connection.ResolvedModel,
			Identity:      in.connection.Identity,
		},
		Attempt:                in.attempt,
		Scope:                  in.scope,
		Sources:                in.sources,
		EnabledSkills:          view.enabledIDs(),
		SkillSnapshot:          modernSkillSnapshot(in.run),
		BundleDigest:           in.run.SkillBundleDigest,
		MemoryContinuityDigest: in.memoryContinuityDigest,
	})
}

func sessionReuseEligible(sess domexec.ExecutionSession, fingerprint string, visibilityEpoch int) bool {
	return session.ReuseEligible(sess, fingerprint, visibilityEpoch)
}

func updateNativeSession(tx *store.Tx, attempt domexec.Attempt, nativeSessionID string) error {
	return session.RecordAck(tx, attempt, nativeSessionID)
}

func acknowledgeExecutionSessionExposure(tx *store.Tx, sessionID string) error {
	return session.AcknowledgeExposedRefs(tx, sessionID)
}

func sealExecutionSession(tx *store.Tx, sessionID string) error {
	return session.Seal(tx, sessionID)
}
