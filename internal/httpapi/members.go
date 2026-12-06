package httpapi

import (
	"context"
	"net/http"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func (s *Server) executorOptions() []tasksvc.ExecutorOption {
	raw := s.executorSnapshot()
	out := make([]tasksvc.ExecutorOption, 0, len(raw))
	for _, item := range raw {
		out = append(out, tasksvc.ExecutorOption{ID: item.ID, Installed: item.Installed, Supported: item.Supported})
	}
	return out
}

func (s *Server) globalAgents(rw http.ResponseWriter, r *http.Request) {
	var agents []domws.Agent
	err := s.store.Read(r.Context(), func(tx *store.Tx) error {
		var err error
		agents, err = tx.GlobalAgents()
		return err
	})
	respond(rw, r, map[string]any{"items": agents}, err)
}

func (s *Server) agents(rw http.ResponseWriter, r *http.Request) {
	var agents []domws.Agent
	err := s.store.Read(r.Context(), func(tx *store.Tx) error {
		if _, err := tx.Workspace(r.PathValue("id")); err != nil {
			return err
		}
		var err error
		agents, err = tx.Agents(r.PathValue("id"))
		return err
	})
	respond(rw, r, map[string]any{"items": agents}, err)
}

func (s *Server) createGlobalAgent(rw http.ResponseWriter, r *http.Request) {
	var agent domws.Agent
	if !decodeLimit(rw, r, &agent, 1<<20) {
		return
	}
	if err := ValidateNewAvatar(agent.Avatar); err != nil {
		respond(rw, r, nil, err)
		return
	}
	if err := s.validateExecutor(agent.Executor); err != nil {
		respond(rw, r, nil, err)
		return
	}
	created, err := s.tasks.CreateGlobalAgent(r.Context(), agent, s.config.Models)
	respond(rw, r, created, err)
}

func (s *Server) updateAgent(rw http.ResponseWriter, r *http.Request) {
	var agent domws.Agent
	if !decodeLimit(rw, r, &agent, 1<<20) {
		return
	}
	updated, revoked, err := s.tasks.UpdateGlobalAgent(r.Context(), r.PathValue("id"), r.Header.Get("If-Match"), agent, s.config.Models, func(newAvatar, oldAvatar string) error {
		if newAvatar != oldAvatar {
			if err := ValidateNewAvatar(newAvatar); err != nil {
				return err
			}
		} else if err := ValidateAvatar(newAvatar); err != nil {
			return err
		}
		return s.validateExecutor(agent.Executor)
	})
	if err == nil && revoked && s.engine != nil {
		err = s.engine.CancelMember(r.Context(), "", updated.ID)
	}
	respond(rw, r, updated, err)
}

func (s *Server) deleteAgent(rw http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("id")
	err := s.tasks.DeleteGlobalAgent(r.Context(), agentID, r.Header.Get("If-Match"))
	if err == nil && s.engine != nil {
		err = s.engine.CancelMember(context.WithoutCancel(r.Context()), "", agentID)
	}
	respond(rw, r, DeleteReply{ID: agentID}, err)
}

func (s *Server) linkMember(rw http.ResponseWriter, r *http.Request) {
	s.saveMember(rw, r, false)
}

func (s *Server) updateMember(rw http.ResponseWriter, r *http.Request) {
	s.saveMember(rw, r, true)
}

func (s *Server) saveMember(rw http.ResponseWriter, r *http.Request, update bool) {
	var member domws.WorkspaceMember
	if !decode(rw, r, &member) {
		return
	}
	member.WorkspaceID, member.AgentID = r.PathValue("id"), r.PathValue("agentID")
	agent, revoked, err := s.tasks.SaveWorkspaceMember(r.Context(), member, update, r.Header.Get("If-Match"))
	if err == nil && revoked && s.engine != nil {
		err = s.engine.CancelMember(r.Context(), member.WorkspaceID, member.AgentID)
	}
	respond(rw, r, agent, err)
}

func (s *Server) unlinkMember(rw http.ResponseWriter, r *http.Request) {
	err := s.tasks.UnlinkWorkspaceMember(r.Context(), r.PathValue("id"), r.PathValue("agentID"), r.Header.Get("If-Match"))
	if err == nil && s.engine != nil {
		err = s.engine.CancelMember(r.Context(), r.PathValue("id"), r.PathValue("agentID"))
	}
	respond(rw, r, DeleteReply{ID: r.PathValue("agentID")}, err)
}
