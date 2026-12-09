package engine

import (
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"slices"

	// prepareStepHandoff freezes the exact upstream inputs a dependent step may
	// read. The planning root remains a scheduling dependency only.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
)

func prepareStepHandoff(
	tx *store.Tx,
	run domexec.Run,
	step domexec.Step,
	agentID string,
	all []domconv.Message,
	sourceSnapshot []domconv.Source,
) (Handoff, error) {
	if len(step.DependsOn) == 0 && len(step.ContextRefs) == 0 {
		return Handoff{}, nil
	}
	artifacts, err := tx.ArtifactsMetadata(run.ThreadID)
	if err != nil {
		return Handoff{}, err
	}
	// The task-promotion step is a scheduling dependency only. Its message and
	// artifacts are withheld from the handoff.
	planningRoot := run.TaskPromotionStepID
	dependentArtifacts := []domconv.Artifact{}
	for _, artifact := range artifacts {
		if artifact.RunID != run.ID || artifact.StepID == planningRoot || artifact.StepID == run.TaskPromotionStepID || !slices.Contains(step.DependsOn, artifact.StepID) {
			continue
		}
		preview, err := tx.ArtifactPreview(artifact.ID, artifact.Version, 6000)
		if err != nil {
			return Handoff{}, err
		}
		dependentArtifacts = append(dependentArtifacts, preview)
	}
	messages := all
	if planningRoot != "" {
		messages = slices.DeleteFunc(slices.Clone(all), func(m domconv.Message) bool { return m.StepID == planningRoot || m.StepID == run.TaskPromotionStepID })
	}
	originalTask := ""
	if run.Input.UserAudienceMeta().VisibleToMember(step.AgentID) {
		originalTask = run.Input.Message
	}
	handoff := prepareHandoff(step, originalTask, messages, dependentArtifacts, sourceSnapshot)
	if err := addReferencedInputs(tx, step, run.ThreadID, &handoff); err != nil {
		return Handoff{}, err
	}
	if err := sealHandoff(tx, &handoff); err != nil {
		return Handoff{}, err
	}
	if err := tx.AppendEvent(run.ID, step.ID, agentID, "handoff_prepared", handoff); err != nil {
		return Handoff{}, err
	}
	return handoff, nil
}
