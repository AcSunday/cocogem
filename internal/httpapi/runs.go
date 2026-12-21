package httpapi

import (
	"net/http"

	"github.com/AcSunday/cocogem/internal/app/admission"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func (s *Server) submitOptions(executors []ExecutorInfo) admission.SubmitOptions {
	searchEnabled := s.config.SearchConfigured
	if s.engine != nil && s.engine.Web != nil {
		searchEnabled = s.engine.Web.SearchEnabled()
	}
	maxActive := admission.MaxActiveRuns
	var policy *domexec.ExecutionPolicy
	if s.engine != nil {
		maxActive = s.engine.MaxActiveRunsLimit()
		limits := s.engine.EffectiveLimits()
		policy = &domexec.ExecutionPolicy{
			RunTimeout:    limits.RunTimeout,
			StepTimeout:   limits.StepTimeout,
			FirstResponse: limits.FirstResponse,
			Stall:         limits.Stall,
			StallAction:   limits.StallAction,
		}
	}
	return admission.SubmitOptions{
		ModelAvailable:   s.modelConfigured(executors),
		SearchEnabled:    searchEnabled,
		MaxActiveRuns:    maxActive,
		ExecutionPolicy:  policy,
		AllowedModels:    s.config.Models,
		ValidateExecutor: s.validateExecutor,
		ValidateAvatar:   ValidateAvatar,
	}
}

func (s *Server) submit(rw http.ResponseWriter, r *http.Request) {
	var in domexec.RunInput
	if !decode(rw, r, &in) {
		return
	}
	executors := s.refreshExecutors(r.Context())
	run, err := s.admission.SubmitThreadRun(r.Context(), r.PathValue("id"), r.Header.Get("Idempotency-Key"), in, s.submitOptions(executors))
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	writeJSON(rw, 202, run)
}

// visibleRun keeps every child API from exposing a soft-deleted thread.
func visibleRun(tx *store.Tx, id string) (domexec.Run, error) {
	run, err := tx.Run(id)
	if err != nil {
		return run, err
	}
	if _, err := tx.Thread(run.ThreadID); err != nil {
		return domexec.Run{}, err
	}
	return run, nil
}

func (s *Server) run(rw http.ResponseWriter, r *http.Request) {
	var run domexec.Run
	var steps []domexec.Step
	var attempts []domexec.Attempt
	var cursor int64
	err := s.store.Read(r.Context(), func(tx *store.Tx) error {
		var err error
		run, err = visibleRun(tx, r.PathValue("id"))
		if err != nil {
			return err
		}
		steps, err = tx.Steps(run.ID)
		if err != nil {
			return err
		}
		attempts, err = tx.Attempts(run.ID)
		if err != nil {
			return err
		}
		cursor, err = tx.Cursor(run.ID)
		return err
	})
	respond(rw, r, RunView{Run: run, Steps: steps, Attempts: attempts, Cursor: cursor}, err)
}

func (s *Server) runTrajectory(rw http.ResponseWriter, r *http.Request) {
	view, err := s.usage.Trajectory(r.Context(), r.PathValue("id"))
	rw.Header().Set("Cache-Control", "no-store")
	respond(rw, r, view, err)
}

func (s *Server) cancel(rw http.ResponseWriter, r *http.Request) {
	if err := s.visibleRunRead(r, r.PathValue("id")); err != nil {
		respond(rw, r, nil, err)
		return
	}
	result, err := s.engine.Cancel(r.Context(), r.PathValue("id"))
	respond(rw, r, result, err)
}

func (s *Server) visibleRunRead(r *http.Request, id string) error {
	return s.store.Read(r.Context(), func(tx *store.Tx) error {
		_, err := visibleRun(tx, id)
		return err
	})
}

func (s *Server) resume(rw http.ResponseWriter, r *http.Request) {
	if err := s.visibleRunRead(r, r.PathValue("id")); err != nil {
		respond(rw, r, nil, err)
		return
	}
	result, err := s.engine.Resume(r.Context(), r.PathValue("id"))
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	writeJSON(rw, 202, result)
}

// RetryInput selects the exact failed, canceled, or unstarted root member step.
type RetryInput struct {
	StepID             string `json:"step_id"`
	ReplacementAgentID string `json:"replacement_agent_id,omitempty"`
}

// retry queues a linked execution; a member retry replaces that step's
// unfinished reply while the source run, steps and attempts stay terminal.
func (s *Server) retry(rw http.ResponseWriter, r *http.Request) {
	if err := s.visibleRunRead(r, r.PathValue("id")); err != nil {
		respond(rw, r, nil, err)
		return
	}
	var in RetryInput
	if !decode(rw, r, &in) {
		return
	}
	result, err := s.engine.RetryStepAs(r.Context(), r.PathValue("id"), in.StepID, r.Header.Get("Idempotency-Key"), in.ReplacementAgentID)
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	writeJSON(rw, 202, result)
}
