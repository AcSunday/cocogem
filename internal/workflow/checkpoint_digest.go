package workflow

import (
	"context"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/session"
)

func (e *Engine) buildCheckpointDigest(ctx context.Context, run domexec.Run, step domexec.Step, previous *domexec.Attempt, previousDraft string) (string, error) {
	return session.BuildContinuityCapsule(ctx, e.Store, run, step, session.CapsuleOptions{
		Previous:       previous,
		PreviousDraft:  previousDraft,
		SanitizeReason: diagnosticText,
	})
}
