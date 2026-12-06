package httpapi

import (
	"context"
	"net/http"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
)

func (s *Server) startProjectTask(rw http.ResponseWriter, r *http.Request) {
	run, err := s.startTaskRun(r.Context(), r.PathValue("id"))
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	writeJSON(rw, http.StatusAccepted, run)
}

// Launch is once per task. Opening or retrying this endpoint returns the same
// execution, including a failed/uncertain one, instead of replaying its effects.
func (s *Server) startTaskRun(ctx context.Context, taskID string) (domexec.Run, error) {
	executors := s.refreshExecutors(ctx)
	return s.admission.StartTaskRun(ctx, taskID, s.submitOptions(executors))
}
