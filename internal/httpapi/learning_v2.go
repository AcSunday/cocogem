package httpapi

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"runtime"

	"github.com/AcSunday/cocogem/internal/app/learningsvc"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	"github.com/AcSunday/cocogem/internal/httpapi/dto"
	"github.com/AcSunday/cocogem/internal/storage/learningdb"
)

func (s *Server) learningEnabled() bool {
	return s.learning != nil
}

func (s *Server) learningOverview(rw http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ov, err := s.learning.Overview(r.Context(), q.Get("workspace_id"), q.Get("q"))
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	respond(rw, r, dto.LearningOverview{
		Status:     ov.Status,
		Recent:     convertSlice(ov.Recent, func(e domlearn.Entry) dto.LearningEntry { return dto.LearningEntry(e) }),
		Habits:     convertSlice(ov.Habits, func(e domlearn.Entry) dto.LearningEntry { return dto.LearningEntry(e) }),
		Facts:      convertSlice(ov.Facts, func(e domlearn.Entry) dto.LearningEntry { return dto.LearningEntry(e) }),
		Superseded: convertSlice(ov.Superseded, func(e domlearn.Entry) dto.LearningEntry { return dto.LearningEntry(e) }),
	}, nil)
}

func (s *Server) createLearningEntry(rw http.ResponseWriter, r *http.Request) {
	var in dto.CreateLearningEntryInput
	if !decode(rw, r, &in) {
		return
	}
	entry, err := s.learning.CreateEntry(r.Context(), learningsvc.CreateEntryInput{
		Type:        domlearn.EntryType(in.Type),
		Scope:       domlearn.Scope(in.Scope),
		WorkspaceID: in.WorkspaceID,
		SkillID:     in.SkillID,
		Title:       in.Title,
		Body:        in.Body,
		Pinned:      in.Pinned,
		Hints:       in.Hints,
	})
	respond(rw, r, dto.LearningEntry(entry), err)
}

func (s *Server) updateLearningEntry(rw http.ResponseWriter, r *http.Request) {
	var in dto.UpdateLearningEntryInput
	if !decode(rw, r, &in) {
		return
	}
	patch := learningsvc.UpdateEntryPatch{
		Title:       in.Title,
		Body:        in.Body,
		WorkspaceID: in.WorkspaceID,
		SkillID:     in.SkillID,
		Pinned:      in.Pinned,
		Reactivate:  in.Reactivate,
		ClearReview: in.ClearReview,
	}
	if in.Scope != nil {
		sc := domlearn.Scope(*in.Scope)
		patch.Scope = &sc
	}
	entry, err := s.learning.UpdateEntry(r.Context(), r.PathValue("id"), patch)
	if errors.Is(err, learningdb.ErrNotFound) {
		writeError(rw, r, 404, "not_found", "未找到该习惯或记忆")
		return
	}
	respond(rw, r, dto.LearningEntry(entry), err)
}

func (s *Server) revokeLearningEntry(rw http.ResponseWriter, r *http.Request) {
	var in dto.RevokeLearningEntryInput
	if r.Body != nil && r.ContentLength != 0 {
		if !decode(rw, r, &in) {
			return
		}
	}
	entry, err := s.learning.RevokeEntry(r.Context(), r.PathValue("id"), domlearn.DormantReason(in.Reason))
	if errors.Is(err, learningdb.ErrNotFound) {
		writeError(rw, r, 404, "not_found", "未找到该习惯或记忆")
		return
	}
	respond(rw, r, dto.LearningEntry(entry), err)
}

func (s *Server) restoreLearningEntry(rw http.ResponseWriter, r *http.Request) {
	entry, err := s.learning.RestoreEntry(r.Context(), r.PathValue("id"))
	if errors.Is(err, learningdb.ErrNotFound) {
		writeError(rw, r, 404, "not_found", "未找到该习惯或记忆")
		return
	}
	respond(rw, r, dto.LearningEntry(entry), err)
}

func (s *Server) getLearningSettings(rw http.ResponseWriter, r *http.Request) {
	settings, err := s.learning.Settings()
	respond(rw, r, dto.LearningSettings(settings), err)
}

func (s *Server) patchLearningSettings(rw http.ResponseWriter, r *http.Request) {
	var in dto.LearningSettingsPatch
	if !decode(rw, r, &in) {
		return
	}
	patch := learningsvc.SettingsPatch{
		LearnerAgentID:        in.LearnerAgentID,
		CustomDailyTokenLimit: in.CustomDailyTokenLimit,
	}
	if in.Intensity != nil {
		iv := domlearn.Intensity(*in.Intensity)
		patch.Intensity = &iv
	}
	if in.Embedding != nil {
		patch.Embedding = &learningsvc.EmbeddingConfigPatch{
			Enabled:     in.Embedding.Enabled,
			Endpoint:    in.Embedding.Endpoint,
			Model:       in.Embedding.Model,
			APIKey:      in.Embedding.APIKey,
			ClearAPIKey: in.Embedding.ClearAPIKey,
		}
	}
	settings, err := s.learning.UpdateSettings(r.Context(), patch)
	respond(rw, r, dto.LearningSettings(settings), err)
}

func (s *Server) testLearningEmbedding(rw http.ResponseWriter, r *http.Request) {
	var in dto.EmbeddingTestInput
	if !decode(rw, r, &in) {
		return
	}
	res := s.learning.TestEmbedding(r.Context(), domlearn.EmbeddingConfig{
		Enabled:  true,
		Endpoint: in.Endpoint,
		Model:    in.Model,
		APIKey:   in.APIKey,
	})
	respond(rw, r, dto.EmbeddingTestReply{
		OK:        res.OK,
		Dim:       res.Dim,
		LatencyMS: res.LatencyMS,
		Error:     res.Error,
	}, nil)
}

func (s *Server) rebuildLearningIndex(rw http.ResponseWriter, r *http.Request) {
	diags, err := s.learning.Rebuild(r.Context())
	respond(rw, r, dto.LearningRebuildReply{
		ParseErrors: convertSlice(diags, func(d domlearn.FileDiagnostic) dto.LearningFileDiagnostic { return dto.LearningFileDiagnostic(d) }),
	}, err)
}

func (s *Server) threadLearning(rw http.ResponseWriter, r *http.Request) {
	view, err := s.learning.ThreadLearning(r.Context(), r.PathValue("id"))
	if errors.Is(err, learningdb.ErrNotFound) {
		writeError(rw, r, 404, "not_found", "会话不存在")
		return
	}
	respond(rw, r, dto.ThreadLearningView{
		Receipts:  nonNilSlice(view.Receipts),
		Citations: nonNilSlice(view.Citations),
	}, err)
}

func (s *Server) getGlobalSkills(rw http.ResponseWriter, r *http.Request) {
	ov, err := s.learning.GetGlobalSkills(r.Context())
	respond(rw, r, dto.GlobalSkillsOverview(ov), err)
}

func (s *Server) saveGlobalSkill(rw http.ResponseWriter, r *http.Request) {
	var in dto.SaveGlobalSkillInput
	if !decodeLimit(rw, r, &in, 256<<10) {
		return
	}
	ov, err := s.learning.SaveGlobalSkill(r.Context(), r.PathValue("id"), in.Content)
	respond(rw, r, dto.GlobalSkillsOverview(ov), err)
}

func (s *Server) deleteCustomGlobalSkill(rw http.ResponseWriter, r *http.Request) {
	ov, err := s.learning.DeleteCustomGlobalSkill(r.Context(), r.PathValue("id"))
	respond(rw, r, dto.GlobalSkillsOverview(ov), err)
}

func (s *Server) applyOfficialGlobalSkill(rw http.ResponseWriter, r *http.Request) {
	ov, err := s.learning.ApplyOfficialGlobalSkill(r.Context(), r.PathValue("id"))
	respond(rw, r, dto.GlobalSkillsOverview(ov), err)
}

func (s *Server) ignoreOfficialGlobalSkillUpdate(rw http.ResponseWriter, r *http.Request) {
	ov, err := s.learning.IgnoreOfficialGlobalSkillUpdate(r.Context(), r.PathValue("id"))
	respond(rw, r, dto.GlobalSkillsOverview(ov), err)
}

func (s *Server) restoreGlobalSkillBackup(rw http.ResponseWriter, r *http.Request) {
	ov, err := s.learning.RestoreGlobalSkillBackup(r.Context(), r.PathValue("id"))
	respond(rw, r, dto.GlobalSkillsOverview(ov), err)
}

func (s *Server) openGlobalSkillsDir(rw http.ResponseWriter, r *http.Request) {
	dir := s.learning.GlobalSkillsDir()
	if dir == "" {
		writeError(rw, r, 400, "invalid_request", "全局技能目录未启用")
		return
	}
	if s.config.OpenDir != nil {
		if err := s.config.OpenDir(dir); err != nil {
			respond(rw, r, nil, err)
			return
		}
		respond(rw, r, dto.OpenDirReply{Opened: true}, nil)
		return
	}
	if os.Getenv("COCOGEM_E2E") == "1" {
		respond(rw, r, dto.OpenDirReply{Opened: true}, nil)
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", dir)
	case "windows":
		cmd = exec.Command("explorer", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	if err := cmd.Start(); err != nil {
		respond(rw, r, nil, err)
		return
	}
	_ = cmd.Process.Release()
	respond(rw, r, dto.OpenDirReply{Opened: true}, nil)
}

func nonNilSlice[T any](in []T) []T {
	if in == nil {
		return []T{}
	}
	return in
}

func convertSlice[In, Out any](in []In, fn func(In) Out) []Out {
	out := make([]Out, len(in))
	for i, item := range in {
		out[i] = fn(item)
	}
	return out
}
