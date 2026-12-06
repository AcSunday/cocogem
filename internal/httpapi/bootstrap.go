package httpapi

import (
	"net/http"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

// BootstrapInput creates only the project and conversation needed by the first
// accepted input. A blank WorkspaceID starts an unnamed, directory-free project.
type BootstrapInput struct {
	WorkspaceID string `json:"workspace_id,omitempty"`
	Title       string `json:"title"`
}

// BootstrapReply is reconstructed from durable identities on replay.
type BootstrapReply struct {
	Workspace domws.Workspace `json:"workspace"`
	Thread    domconv.Thread  `json:"thread"`
	Agents    []domws.Agent   `json:"agents"`
}

func (s *Server) bootstrap(rw http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 16 || len(key) > 100 {
		respond(rw, r, nil, &RequestError{Status: http.StatusBadRequest, Code: "invalid_request", Message: "首次启动需要 16–100 字符的幂等键"})
		return
	}
	var in BootstrapInput
	if !decode(rw, r, &in) {
		return
	}
	if err := tasksvc.ValidateThreadTitle(in.Title); err != nil {
		respond(rw, r, nil, err)
		return
	}
	res, err := s.tasks.Bootstrap(r.Context(), key, tasksvc.Digest(in), in.WorkspaceID, in.Title, s.executorOptions(), s.config.Models)
	respond(rw, r, BootstrapReply{Workspace: res.Workspace, Thread: res.Thread, Agents: res.Agents}, err)
}
