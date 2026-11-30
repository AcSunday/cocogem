package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/AcSunday/cocogem/internal/store"
	"github.com/AcSunday/cocogem/internal/tools"
	w "github.com/AcSunday/cocogem/internal/workspace"
)

type defaultMemberSpec struct {
	displayName string
	handle      string
	avatar      string
	executor    string
	role        string
}

// defaultMembers defines the 5-member out-of-the-box roster. Orange remains at
// index 2 so thread defaults keep selecting it as the fallback coordinator.
var defaultMembers = []defaultMemberSpec{
	{
		displayName: "布偶猫",
		handle:      "ragdoll",
		avatar:      "cat:ragdoll",
		executor:    "claude",
		role:        "负责深度调研、架构设计与高难度方案规划，理清约束、证据与取舍；局部明确的小改动不必介入。",
	},
	{
		displayName: "缅因猫",
		handle:      "maine",
		avatar:      "cat:maine",
		executor:    "codex",
		role:        "负责对抗审查与独立质疑：工程任务中做白盒审查，紧盯 diff、代码逻辑、架构一致性、并发/安全/边界缺陷及单测缺口，必要时写反例探针验证；研究与方案任务中核查原始依据、挑出论证漏洞、遗漏与反例；不负责黑盒体验与视觉验收。",
	},
	{
		displayName: "橘猫",
		handle:      "orange",
		avatar:      "cat:orange",
		executor:    "agy",
		role:        "负责任务拆解、按需编排成员与控制协作车道，跟踪推进并在最终交付时汇总证据、结论与未决分歧；简单问题直接作答，不无故增加交接。",
	},
	{
		displayName: "奶牛猫",
		handle:      "tuxedo",
		avatar:      "cat:tuxedo",
		executor:    "opencode",
		role:        "专职软件工程开发：按规划编写与修改代码、排查修复缺陷、补充自动化测试并完成本地构建与基础自测。",
	},
	{
		displayName: "三花猫",
		handle:      "calico",
		avatar:      "cat:calico",
		executor:    "agy",
		role:        "负责黑盒功能与视觉证据验收：从真实用户入口端到端验证主流程与异常/空状态边界，页面或 UI 改动须做页面预览并核对视觉证据；纯后端或算法改动豁免截图，且不直接修改正式代码。",
	},
}

func (s *Server) initializeMembers(tx *store.Tx, workspaceID string) error {
	agents, err := tx.GlobalAgents()
	if err != nil {
		return err
	}
	if len(agents) == 0 {
		available := []string{}
		executors := s.executorSnapshot()
		for _, executor := range executors {
			if executor.Installed && executor.Supported {
				available = append(available, executor.ID)
			}
		}
		for i, spec := range defaultMembers {
			agent := w.Agent{
				ID:              w.NewID(),
				DisplayName:     spec.displayName,
				Handle:          spec.handle,
				Avatar:          spec.avatar,
				Aliases:         []string{},
				RoleDescription: spec.role,
				Model:           "default",
				Revision:        1,
			}
			if len(s.config.Models) > 0 {
				agent.Model = s.config.Models[0]
			}
			if slices.Contains(available, spec.executor) {
				agent.Executor, agent.Model = spec.executor, "default"
			} else if len(available) > 0 {
				agent.Executor, agent.Model = available[i%len(available)], "default"
			} else if len(executors) > 0 {
				if slices.ContainsFunc(executors, func(e ExecutorInfo) bool { return e.ID == spec.executor }) {
					agent.Executor, agent.Model = spec.executor, "default"
				} else {
					agent.Executor, agent.Model = executors[i%len(executors)].ID, "default"
				}
			}
			if err := tx.SaveAgent(agent); err != nil {
				return err
			}
			agents = append(agents, agent)
		}
	}
	selected := []w.Agent{}
	for _, agent := range agents {
		if agent.Disabled || len(selected) == len(defaultMembers) {
			continue
		}
		// Existing workspaces may contain different identities with the same handle.
		if err := w.ValidateAgent(agent, selected, []string{agent.Model}, nil); err != nil {
			continue
		}
		member := w.WorkspaceMember{WorkspaceID: workspaceID, AgentID: agent.ID, Enabled: true, Revision: 1}
		if err := tx.SaveMember(member); err != nil {
			return err
		}
		selected = append(selected, agent)
	}
	return nil
}

func (s *Server) globalAgents(rw http.ResponseWriter, r *http.Request) {
	var agents []w.Agent
	err := s.store.Read(r.Context(), func(tx *store.Tx) error {
		var err error
		agents, err = tx.GlobalAgents()
		return err
	})
	respond(rw, r, map[string]any{"items": agents}, err)
}

func (s *Server) agents(rw http.ResponseWriter, r *http.Request) {
	var agents []w.Agent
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
	s.createMemberProfile(rw, r, "")
}

func (s *Server) createAgent(rw http.ResponseWriter, r *http.Request) {
	s.createMemberProfile(rw, r, r.PathValue("id"))
}

func validateUniqueCatAvatar(tx *store.Tx, avatar, excludeAgentID string) error {
	if !w.IsCatAvatar(avatar) {
		return nil
	}
	existing, err := tx.GlobalAgents()
	if err != nil {
		return err
	}
	for _, other := range existing {
		if other.ID == excludeAgentID {
			continue
		}
		if other.Avatar == avatar {
			return &RequestError{
				Status:  http.StatusConflict,
				Code:    "avatar_in_use",
				Message: "this cat avatar is already used by another member",
			}
		}
	}
	return nil
}

func (s *Server) createMemberProfile(rw http.ResponseWriter, r *http.Request, workspaceID string) {
	var agent w.Agent
	if !decodeLimit(rw, r, &agent, 1<<20) {
		return
	}
	// Member tool configuration is retired input: drop it and store no grant.
	agent.Tools = nil
	agent.ID, agent.WorkspaceID, agent.Membership, agent.Revision = w.NewID(), workspaceID, nil, 1
	err := s.store.Write(r.Context(), func(tx *store.Tx) error {
		if err := w.ValidateNewAvatar(agent.Avatar); err != nil {
			return err
		}
		if err := validateUniqueCatAvatar(tx, agent.Avatar, ""); err != nil {
			return err
		}
		if err := s.validateExecutor(agent.Executor); err != nil {
			return err
		}
		if err := w.ValidateAgent(agent, nil, s.config.Models, tools.AllNames); err != nil {
			return err
		}
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		var err error
		if workspaceID == "" {
			agent, err = tx.Agent(agent.ID)
		} else {
			agent, err = tx.WorkspaceAgent(workspaceID, agent.ID)
		}
		return err
	})
	respond(rw, r, agent, err)
}

// revokedTools is intentionally gone: removing a member tool array entry is not a
// revocation. The legacy arrays are history, so only disabling a profile or
// unlinking membership stops execution.

func (s *Server) updateAgent(rw http.ResponseWriter, r *http.Request) {
	var agent w.Agent
	if !decodeLimit(rw, r, &agent, 1<<20) {
		return
	}
	revoked := false
	err := s.store.Write(r.Context(), func(tx *store.Tx) error {
		old, err := tx.Agent(r.PathValue("id"))
		if err != nil {
			return err
		}
		if err := revision(r, old.Revision); err != nil {
			return err
		}
		// A legacy emoji may survive unrelated edits, but it cannot be newly
		// selected or replaced with another emoji. The editor clears it.
		if agent.Avatar != old.Avatar {
			if err := w.ValidateNewAvatar(agent.Avatar); err != nil {
				return err
			}
		}
		if err := validateUniqueCatAvatar(tx, agent.Avatar, old.ID); err != nil {
			return err
		}
		// Keep the historical array untouched; a save cannot reintroduce a
		// member-level tool grant.
		agent.Tools = old.Tools
		agent.ID, agent.WorkspaceID, agent.Membership, agent.Revision = old.ID, "", nil, old.Revision+1
		if err := s.validateExecutor(agent.Executor); err != nil {
			return err
		}
		if err := w.ValidateAgent(agent, nil, s.config.Models, tools.AllNames); err != nil {
			return err
		}
		revoked = agent.Disabled && !old.Disabled
		return tx.SaveAgent(agent)
	})
	if err == nil && revoked && s.engine != nil {
		// A profile-wide revocation affects every workspace using this member.
		err = s.engine.CancelMember(r.Context(), "", agent.ID)
	}
	respond(rw, r, agent, err)
}

func (s *Server) deleteAgent(rw http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("id")
	err := s.store.Write(r.Context(), func(tx *store.Tx) error {
		agent, err := tx.Agent(agentID)
		if err != nil {
			return err
		}
		if err := revision(r, agent.Revision); err != nil {
			return err
		}
		return tx.DeleteAgentProfile(agentID)
	})
	if err == nil && s.engine != nil {
		// Stop a running native process owned by the deleted member. The
		// profile write is already committed and must not depend on the client.
		err = s.engine.CancelMember(context.WithoutCancel(r.Context()), "", agentID)
	}
	respond(rw, r, DeleteReply{ID: agentID}, err)
}

// validateMemberTools is retired: membership no longer carries tool grants.
func validateMemberTools(w.WorkspaceMember) error { return nil }

func (s *Server) linkMember(rw http.ResponseWriter, r *http.Request) {
	s.saveMember(rw, r, false)
}

func (s *Server) updateMember(rw http.ResponseWriter, r *http.Request) {
	s.saveMember(rw, r, true)
}

func (s *Server) saveMember(rw http.ResponseWriter, r *http.Request, update bool) {
	var member w.WorkspaceMember
	if !decode(rw, r, &member) {
		return
	}
	member.WorkspaceID, member.AgentID = r.PathValue("id"), r.PathValue("agentID")
	var agent w.Agent
	revoked := false
	err := s.store.Write(r.Context(), func(tx *store.Tx) error {
		old, err := tx.Member(member.WorkspaceID, member.AgentID)
		if update {
			if err != nil {
				return err
			}
			if err := revision(r, old.Revision); err != nil {
				return err
			}
			member.Revision = old.Revision + 1
			// The legacy tool array is no longer editable or authoritative; only
			// enablement changes revoke execution.
			member.Tools = old.Tools
			revoked = old.Enabled && !member.Enabled
		} else {
			if err == nil {
				return w.ErrConflict
			}
			if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			member.Revision = 1
		}
		if err := validateMemberTools(member); err != nil {
			return err
		}
		if err := tx.SaveMember(member); err != nil {
			return err
		}
		agent, err = tx.WorkspaceAgent(member.WorkspaceID, member.AgentID)
		return err
	})
	if err == nil && revoked && s.engine != nil {
		err = s.engine.CancelMember(r.Context(), member.WorkspaceID, member.AgentID)
	}
	respond(rw, r, agent, err)
}

func (s *Server) unlinkMember(rw http.ResponseWriter, r *http.Request) {
	err := s.store.Write(r.Context(), func(tx *store.Tx) error {
		member, err := tx.Member(r.PathValue("id"), r.PathValue("agentID"))
		if err != nil {
			return err
		}
		if err := revision(r, member.Revision); err != nil {
			return err
		}
		return tx.DeleteMember(member.WorkspaceID, member.AgentID)
	})
	if err == nil && s.engine != nil {
		err = s.engine.CancelMember(r.Context(), r.PathValue("id"), r.PathValue("agentID"))
	}
	respond(rw, r, DeleteReply{ID: r.PathValue("agentID")}, err)
}
