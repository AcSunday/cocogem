package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/httpapi/dto"
)

func (s *Server) memoryEnabled() bool {
	return s.engine != nil && s.engine.Memory != nil
}

func (s *Server) getWorkspaceLearningSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.engine.Memory.WorkspaceSettings(r.Context(), r.PathValue("id"))
	respond(w, r, dto.MemoryLearningSettings(settings), err)
}

func (s *Server) patchWorkspaceLearningSettings(w http.ResponseWriter, r *http.Request) {
	var in dto.MemoryLearningSettings
	if !decode(w, r, &in) {
		return
	}
	settings, err := s.engine.Memory.UpdateWorkspaceSettings(r.Context(), r.PathValue("id"), memory.LearningSettings(in))
	respond(w, r, dto.MemoryLearningSettings(settings), err)
}

func respondMemoryPage(w http.ResponseWriter, r *http.Request, page memory.Page, err error) {
	if page.Items == nil {
		page.Items = []memory.Entry{}
	}
	respond(w, r, dto.MemoryPage(page), err)
}

func (s *Server) listMemories(w http.ResponseWriter, r *http.Request) {
	limit, err := queryLimit(r, 30, 100)
	if err != nil {
		respond(w, r, nil, err)
		return
	}
	q := r.URL.Query()
	page, err := s.engine.Memory.List(r.Context(), r.PathValue("id"), memory.Query{
		Text: q.Get("q"), Kind: q.Get("kind"), Status: q.Get("status"),
		MemberID: q.Get("member_id"), SourceMessageID: q.Get("source_message_id"),
		Cursor: q.Get("cursor"), Limit: limit,
	})
	respondMemoryPage(w, r, page, err)
}

func (s *Server) proposeMemory(w http.ResponseWriter, r *http.Request) {
	var in dto.MemoryProposal
	if !decode(w, r, &in) {
		return
	}
	entry, err := s.engine.Memory.Propose(r.Context(), r.PathValue("id"), memory.Proposal(in))
	respond(w, r, dto.MemoryEntry(entry), err)
}

func (s *Server) memoryHistory(w http.ResponseWriter, r *http.Request) {
	page, err := s.engine.Memory.History(r.Context(), r.PathValue("id"))
	respondMemoryPage(w, r, page, err)
}

func (s *Server) decideMemory(w http.ResponseWriter, r *http.Request) {
	var in dto.MemoryDecision
	if !decode(w, r, &in) {
		return
	}
	generation, err := strconv.Atoi(r.Header.Get("If-Match"))
	if err != nil || generation < 1 || len(r.Header.Values("If-Match")) != 1 || revision(r, generation) != nil {
		respond(w, r, nil, errRevision)
		return
	}
	entry, err := s.engine.Memory.Decide(r.Context(), r.PathValue("id"), generation, memory.Decision(in))
	if errors.Is(err, memory.ErrGeneration) {
		err = errRevision
	}
	respond(w, r, dto.MemoryEntry(entry), err)
}

func (s *Server) runMemories(w http.ResponseWriter, r *http.Request) {
	uses, err := s.engine.Memory.Uses(r.Context(), r.PathValue("id"))
	if uses == nil {
		uses = []memory.Use{}
	}
	respond(w, r, dto.MemoryUses{Items: uses}, err)
}
