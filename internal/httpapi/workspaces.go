package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"
)

func (s *Server) workspaces(rw http.ResponseWriter, r *http.Request) {
	var values []domws.Workspace
	err := s.store.Read(r.Context(), func(tx *store.Tx) error { var err error; values, err = tx.Workspaces(); return err })
	respond(rw, r, map[string]any{"items": values}, err)
}

func (s *Server) validateRoot(root string) (string, error) {
	return toolfs.ResolveSourceRoot(root, s.config.Roots)
}

func (s *Server) createWorkspace(rw http.ResponseWriter, r *http.Request) {
	var in WorkspaceInput
	if !decode(rw, r, &in) {
		return
	}
	if strings.TrimSpace(in.Name) == "" || len([]rune(in.Name)) > 100 || len(in.Description) > 4000 {
		respond(rw, r, nil, errors.New("工作空间名称或说明无效"))
		return
	}
	root, err := s.validateRoot(in.Root)
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	if _, err := s.skills.CatalogueFor(in.Root, in.SkillIDs); err != nil {
		respond(rw, r, nil, err)
		return
	}
	repoURL := strings.TrimSpace(in.RepoURL)
	baseBranch := strings.TrimSpace(in.BaseBranch)
	prProvider := strings.TrimSpace(in.PRProvider)
	prCustomCmd := strings.TrimSpace(in.PRCustomCommand)
	if err := domws.ValidateWorkspacePRConfig(repoURL, baseBranch, prProvider, prCustomCmd, in.PRDeliveryOverride); err != nil {
		respond(rw, r, nil, err)
		return
	}
	if repoURL != "" && prProvider == "" {
		prProvider = domws.PRProviderAuto
	}
	ws := domws.Workspace{
		ID: domid.NewID(), Name: in.Name, Description: in.Description, Root: root,
		RepoURL: repoURL, BaseBranch: baseBranch, PRProvider: prProvider,
		PRCustomCommand: prCustomCmd, PRDeliveryOverride: in.PRDeliveryOverride,
		SkillIDs: in.SkillIDs, Revision: 1, CreatedAt: domid.Now(),
	}
	created, err := s.tasks.CreateWorkspace(r.Context(), ws, s.executorOptions(), s.config.Models)
	respond(rw, r, created, err)
}

func (s *Server) updateWorkspace(rw http.ResponseWriter, r *http.Request) {
	var in WorkspaceInput
	if !decode(rw, r, &in) {
		return
	}
	id := r.PathValue("id")
	var current domws.Workspace
	if err := s.store.Read(r.Context(), func(tx *store.Tx) error {
		var err error
		current, err = tx.Workspace(id)
		return err
	}); err != nil {
		respond(rw, r, nil, err)
		return
	}
	if err := revision(r, current.Revision); err != nil {
		respond(rw, r, nil, err)
		return
	}
	if strings.TrimSpace(in.Name) == "" || len([]rune(in.Name)) > 100 || len(in.Description) > 4000 {
		respond(rw, r, nil, errors.New("工作空间名称或说明无效"))
		return
	}
	root, err := s.validateRoot(in.Root)
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	repoURL := strings.TrimSpace(in.RepoURL)
	baseBranch := strings.TrimSpace(in.BaseBranch)
	prProvider := strings.TrimSpace(in.PRProvider)
	prCustomCmd := strings.TrimSpace(in.PRCustomCommand)
	if err := domws.ValidateWorkspacePRConfig(repoURL, baseBranch, prProvider, prCustomCmd, in.PRDeliveryOverride); err != nil {
		respond(rw, r, nil, err)
		return
	}
	if repoURL != "" && prProvider == "" {
		prProvider = domws.PRProviderAuto
	}
	if _, err := s.skills.CatalogueFor(in.Root, in.SkillIDs); err != nil {
		respond(rw, r, nil, err)
		return
	}
	updated, err := s.tasks.UpdateWorkspace(r.Context(), id, r.Header.Get("If-Match"), tasksvc.UpdateWorkspaceInput{
		Name: in.Name, Description: in.Description, Root: root,
		RepoURL: repoURL, BaseBranch: baseBranch, PRProvider: prProvider,
		PRCustomCommand: prCustomCmd, PRDeliveryOverride: in.PRDeliveryOverride,
		SkillIDs: in.SkillIDs,
	})
	respond(rw, r, updated, err)
}

func (s *Server) deleteWorkspace(rw http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.engine != nil {
		var list []domconv.Thread
		if err := s.store.Read(r.Context(), func(tx *store.Tx) error {
			var err error
			list, err = tx.ThreadsAny(id)
			return err
		}); err != nil {
			respond(rw, r, nil, err)
			return
		}
		for _, thread := range list {
			if live, liveErr := s.ownedProcessAlive(r, thread.ID); liveErr != nil {
				respond(rw, r, nil, liveErr)
				return
			} else if live {
				respond(rw, r, nil, errOwnedProcess)
				return
			}
		}
	}
	cleanup, err := s.tasks.DeleteWorkspace(r.Context(), id)
	if err == nil && s.engine != nil {
		if releaseErr := s.engine.ReleaseDeletedTaskExecutions(context.WithoutCancel(r.Context()), cleanup.Candidates, cleanup.IOScopes, cleanup.Roots); releaseErr != nil {
			slog.Error("release workspace executions failed", "workspace", id, "error", releaseErr)
		}
	}
	respond(rw, r, DeleteReply{ID: id}, err)
}
