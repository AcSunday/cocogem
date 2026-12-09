package engine

import (
	"context"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"

	"github.com/AcSunday/cocogem/internal/session"
)

func (e *Engine) sessionDeltaRequest(ctx context.Context, run domexec.Run, step domexec.Step, attempt domexec.Attempt, scope *readScope) ([]contract.Message, int, error) {
	text, epoch, err := session.BuildDelta(ctx, e.Store, run, step, attempt, scope)
	if err != nil {
		return nil, 0, err
	}
	return []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: text}}}}, epoch, nil
}
