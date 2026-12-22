package httpapi

import (
	"net/http"

	"github.com/AcSunday/cocogem/internal/app/evalsvc"
	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	"github.com/AcSunday/cocogem/internal/domain/eval"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/httpapi/dto"
)

func (s *Server) listReflections(w http.ResponseWriter, r *http.Request) {
	limit, err := queryLimit(r, 30, 100)
	if err != nil {
		respond(w, r, nil, err)
		return
	}
	items, err := s.engine.Memory.ListReflectionJobs(r.Context(), r.PathValue("id"), limit)
	if items == nil {
		items = []memory.ReflectionJob{}
	}
	respond(w, r, dto.ReflectionJobList{Items: items}, err)
}

func (s *Server) enqueueReflection(w http.ResponseWriter, r *http.Request) {
	var in dto.ManualReflectionInput
	if !decode(w, r, &in) {
		return
	}
	job, inserted, err := s.engine.Memory.EnqueueManualReflection(r.Context(), r.PathValue("id"), memorysvc.ManualReflectionInput(in))
	respond(w, r, dto.ReflectionEnqueueReply{Job: job, Inserted: inserted}, err)
}

func (s *Server) listEvalSuites(w http.ResponseWriter, r *http.Request) {
	items, err := s.config.Eval.ListSuites(r.Context(), r.PathValue("id"))
	if items == nil {
		items = []eval.Suite{}
	}
	respond(w, r, dto.EvalSuiteList{Items: items}, err)
}

func (s *Server) createEvalSuite(w http.ResponseWriter, r *http.Request) {
	var in dto.EvalCreateSuiteInput
	if !decode(w, r, &in) {
		return
	}
	suite, err := s.config.Eval.CreateSuite(r.Context(), r.PathValue("id"), evalsvc.CreateSuiteInput(in))
	respond(w, r, dto.EvalSuite(suite), err)
}

func (s *Server) addEvalCase(w http.ResponseWriter, r *http.Request) {
	var in dto.EvalAddCaseInput
	if !decode(w, r, &in) {
		return
	}
	suiteID := r.PathValue("id")
	var suite eval.Suite
	var err error
	if in.OriginTaskID != "" {
		suite, err = s.config.Eval.PromoteTask(r.Context(), suiteID, evalsvc.PromoteTaskInput{
			TaskID:       in.OriginTaskID,
			Title:        in.Title,
			FixturePaths: in.FixturePaths,
			Grader:       in.Grader,
		})
	} else {
		suite, err = s.config.Eval.AddCase(r.Context(), suiteID, evalsvc.AddCaseInput{
			Title:  in.Title,
			Goal:   in.Goal,
			Files:  in.Files,
			Grader: in.Grader,
		})
	}
	respond(w, r, dto.EvalSuite(suite), err)
}

func (s *Server) listEvalBatches(w http.ResponseWriter, r *http.Request) {
	items, err := s.config.Eval.ListBatches(r.Context(), r.PathValue("id"))
	if items == nil {
		items = []eval.Batch{}
	}
	respond(w, r, dto.EvalBatchList{Items: items}, err)
}

func (s *Server) startEvalBatch(w http.ResponseWriter, r *http.Request) {
	var in dto.EvalStartBatchInput
	if !decode(w, r, &in) {
		return
	}
	batch, err := s.config.Eval.StartBatch(r.Context(), r.PathValue("id"), evalsvc.StartBatchInput(in))
	respond(w, r, dto.EvalBatch(batch), err)
}

func (s *Server) getEvalBatch(w http.ResponseWriter, r *http.Request) {
	batch, err := s.config.Eval.GetBatch(r.Context(), r.PathValue("id"))
	respond(w, r, dto.EvalBatch(batch), err)
}

func (s *Server) cancelEvalBatch(w http.ResponseWriter, r *http.Request) {
	batch, err := s.config.Eval.CancelBatch(r.Context(), r.PathValue("id"))
	respond(w, r, dto.EvalBatch(batch), err)
}

func (s *Server) compareEvalBatches(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	baseline := q.Get("baseline")
	candidate := q.Get("candidate")
	if baseline == "" || candidate == "" {
		writeError(w, r, 400, "invalid_request", "请指定 baseline 和 candidate 批次编号")
		return
	}
	cmp, err := s.config.Eval.Compare(r.Context(), baseline, candidate)
	respond(w, r, dto.EvalBatchComparison(cmp), err)
}
