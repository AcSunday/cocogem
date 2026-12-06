package workflow

import (
	"context"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/model"
	"github.com/AcSunday/cocogem/internal/session"
)

func (e *Engine) sessionDeltaRequest(ctx context.Context, run domexec.Run, step domexec.Step, attempt domexec.Attempt) ([]model.Message, int, error) {
	text, epoch, err := session.BuildDelta(ctx, e.Store, run, step, attempt)
	if err != nil {
		return nil, 0, err
	}
	return []model.Message{{Role: "user", Content: []model.Block{{Type: "text", Text: text}}}}, epoch, nil
}
