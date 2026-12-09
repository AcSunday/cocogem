package engine

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func handoffDigest(in handoffInput) string {
	if in.Mode == "" || in.Mode == "delegate" {
		in.Mode = ""
	}
	in.ContextRefs = append([]string{}, in.ContextRefs...)
	slices.Sort(in.ContextRefs)
	in.VisibleTo = domconv.NormalizeVisibleTo(in.VisibleTo...)
	b, _ := json.Marshal(in)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func resolveHandoffAudience(run domexec.Run, steps []domexec.Step, sender domexec.Step, target domws.Agent, relayMode bool, in handoffInput) (domconv.AudienceMeta, error) {
	if !domconv.ValidAudience(in.Audience) {
		return domconv.AudienceMeta{}, errors.New("invalid handoff audience")
	}
	senderMeta := sender.AudienceMeta()
	senderSealedBlind := senderMeta.NormalizedAudience() == domconv.AudienceBlind && !senderMeta.IsUnsealed()
	effectiveAudience := in.Audience
	if effectiveAudience == "" {
		switch {
		case senderMeta.NormalizedAudience() == domconv.AudiencePrivate:
			effectiveAudience = domconv.AudiencePrivate
		case senderSealedBlind:
			effectiveAudience = domconv.AudienceBlind
		case !relayMode:
			effectiveAudience = domconv.AudienceBlind
		default:
			effectiveAudience = domconv.AudiencePublic
		}
	}
	if senderMeta.IsRestricted() && effectiveAudience == domconv.AudiencePublic {
		return domconv.AudienceMeta{}, errors.New("restricted steps cannot widen visibility to public")
	}
	if senderMeta.NormalizedAudience() == domconv.AudiencePrivate && effectiveAudience != domconv.AudiencePrivate {
		return domconv.AudienceMeta{}, errors.New("private steps can only hand off to private audience")
	}
	if senderSealedBlind {
		if effectiveAudience != domconv.AudienceBlind {
			return domconv.AudienceMeta{}, errors.New("sealed blind steps cannot switch audience to private or public")
		}
		for _, s := range steps {
			if s.BlindBatchID != "" && s.BlindBatchID == senderMeta.BlindBatchID && s.AgentID == target.ID {
				return domconv.AudienceMeta{}, errors.New("sealed blind step cannot hand off to a sibling in the same blind batch")
			}
		}
	}
	switch effectiveAudience {
	case domconv.AudiencePrivate:
		raw := in.VisibleTo
		if len(raw) == 0 && senderMeta.NormalizedAudience() == domconv.AudiencePrivate {
			raw = senderMeta.VisibleTo
		}
		for _, id := range raw {
			if !slices.ContainsFunc(run.Agents, func(a domws.Agent) bool { return a.ID == id && !a.Disabled }) {
				return domconv.AudienceMeta{}, fmt.Errorf("visible_to member %s is outside this run roster", id)
			}
		}
		childMeta := domconv.AudienceMeta{
			Audience:  domconv.AudiencePrivate,
			VisibleTo: domconv.NormalizeVisibleTo(append(slices.Clone(raw), sender.AgentID, target.ID)...),
		}
		if senderMeta.NormalizedAudience() == domconv.AudiencePrivate && sender.AgentID != run.CoordinatorID && !senderMeta.CanFlowTo(childMeta) {
			return domconv.AudienceMeta{}, errors.New("private non-coordinator step cannot widen visible_to beyond its own audience")
		}
		return childMeta, nil
	case domconv.AudienceBlind:
		batchID := "blind:" + run.ID + ":" + sender.ID
		if senderSealedBlind && senderMeta.BlindBatchID != "" {
			batchID = senderMeta.BlindBatchID
		}
		return domconv.AudienceMeta{
			Audience:     domconv.AudienceBlind,
			VisibleTo:    domconv.NormalizeVisibleTo(target.ID, sender.AgentID),
			BlindBatchID: batchID,
		}, nil
	default:
		return domconv.AudienceMeta{}, nil
	}
}

func handoffReplayMatches(existing domexec.Step, in handoffInput, childMeta domconv.AudienceMeta) bool {
	normalizedIn := in
	normalizedIn.Audience = childMeta.Audience
	if childMeta.Audience == domconv.AudiencePrivate {
		normalizedIn.VisibleTo = childMeta.VisibleTo
	} else {
		normalizedIn.VisibleTo = nil
	}
	oldMode := ""
	if existing.Kind == "relay" {
		oldMode = "relay"
	}
	oldAudience := existing.Audience
	if oldAudience == "" && in.Audience == "" {
		normalizedIn.Audience = ""
		normalizedIn.VisibleTo = nil
	}
	oldVisible := existing.VisibleTo
	if oldAudience != domconv.AudiencePrivate {
		oldVisible = nil
	}
	old := handoffInput{
		RequestID:     existing.RequestID,
		TargetAgentID: existing.AgentID,
		Task:          existing.Instruction,
		Role:          existing.Role,
		Mode:          oldMode,
		Audience:      oldAudience,
		VisibleTo:     oldVisible,
		ContextRefs:   existing.ContextRefs,
	}
	return handoffDigest(old) == handoffDigest(normalizedIn)
}

func sanitizeTaskStepForMember(step domexec.Step, visibleSteps, visibleRefs map[string]bool) domexec.Step {
	if len(step.DependsOn) > 0 {
		filtered := make([]string, 0, len(step.DependsOn))
		for _, dep := range step.DependsOn {
			if visibleSteps[dep] {
				filtered = append(filtered, dep)
			}
		}
		step.DependsOn = filtered
	}
	if step.FromStepID != "" && !visibleSteps[step.FromStepID] {
		step.FromStepID = ""
	}
	if step.ContinuationID != "" && !visibleSteps[step.ContinuationID] {
		step.ContinuationID = ""
	}
	if len(step.ContextRefs) > 0 {
		filtered := make([]string, 0, len(step.ContextRefs))
		for _, ref := range step.ContextRefs {
			if visibleRefs[ref] {
				filtered = append(filtered, ref)
			}
		}
		step.ContextRefs = filtered
	}
	return step
}
