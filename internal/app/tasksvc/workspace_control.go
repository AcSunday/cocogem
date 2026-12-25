package tasksvc

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// ExecutorOption carries the minimal installed/supported metadata needed when
// seeding default workspace members.
type ExecutorOption struct {
	ID        string
	Installed bool
	Supported bool
}

// ErrPreconditionFailed is returned when an HTTP If-Match revision header does
// not match the stored entity revision (HTTP 412).
var ErrPreconditionFailed = errors.New("配置已更新，请刷新后重新编辑")

func checkIfMatch(ifMatch string, current int) error {
	if ifMatch != strconv.Itoa(current) {
		return ErrPreconditionFailed
	}
	return nil
}

// ExecutionCleanup holds disk/git cleanup targets captured before deleting rows.
type ExecutionCleanup struct {
	ThreadID   string
	Candidates []domexec.WorkspaceExecution
	IOScopes   []string
	Roots      []string
}

type defaultMemberSpec struct {
	displayName string
	handle      string
	avatar      string
	aliases     []string
	executor    string
	role        string
}

// defaultMembers defines the 5-member out-of-the-box roster. Orange remains at
// index 2 so thread defaults keep selecting it as the fallback coordinator.
var defaultMembers = []defaultMemberSpec{
	{
		displayName: "煤球",
		handle:      "ragdoll",
		avatar:      "cat:ragdoll",
		aliases:     []string{"布偶猫"},
		executor:    "claude",
		role:        "负责深度调研、架构设计与高难度方案规划，理清约束、证据与取舍；局部明确的小改动不必介入。",
	},
	{
		displayName: "缅因猫",
		handle:      "maine",
		avatar:      "cat:maine",
		executor:    "codex",
		role:        "负责白盒审查、白盒测试与独立质疑：工程任务中紧盯 diff、代码逻辑、架构一致性、并发/安全/边界缺陷及单测缺口，可直接编写补充单元测试、反例探针并运行验证；研究与方案任务中核查原始依据、挑出论证漏洞、遗漏与反例；不负责黑盒体验与视觉验收。",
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
		role:        "负责黑盒功能测试、端到端测试与视觉证据验收：从真实用户入口验证主流程与异常/空状态边界，可直接编写自动化或端到端测试脚本并运行验证；页面或 UI 改动须做页面预览并核对视觉证据，纯后端或算法改动豁免截图。",
	},
}

// EnsureDefaultGlobalAgentsInTx seeds the 5 out-of-the-box global cat profiles
// once on an unseeded database. Once seeded (or if custom profiles were already
// created/deleted), the marker prevents resurrecting deleted members.
func EnsureDefaultGlobalAgentsInTx(tx *store.Tx, executors []ExecutorOption, models []string) ([]domws.Agent, error) {
	agents, err := tx.GlobalAgents()
	if err != nil {
		return nil, err
	}
	if len(agents) > 0 {
		if err := tx.MarkDefaultRosterSeeded(); err != nil {
			return nil, err
		}
		return agents, nil
	}
	seeded, err := tx.DefaultRosterSeeded()
	if err != nil || seeded {
		return agents, err
	}
	available := []string{}
	for _, executor := range executors {
		if executor.Installed && executor.Supported {
			available = append(available, executor.ID)
		}
	}
	for i, spec := range defaultMembers {
		aliases := []string{}
		if len(spec.aliases) > 0 {
			aliases = slices.Clone(spec.aliases)
		}
		agent := domws.Agent{
			ID:              domid.NewID(),
			DisplayName:     spec.displayName,
			Handle:          spec.handle,
			Avatar:          spec.avatar,
			Aliases:         aliases,
			RoleDescription: spec.role,
			Model:           "default",
			Revision:        1,
		}
		if len(models) > 0 {
			agent.Model = models[0]
		}
		if slices.Contains(available, spec.executor) {
			agent.Executor, agent.Model = spec.executor, "default"
		} else if len(available) > 0 {
			agent.Executor, agent.Model = available[i%len(available)], "default"
		} else if len(executors) > 0 {
			if slices.ContainsFunc(executors, func(e ExecutorOption) bool { return e.ID == spec.executor }) {
				agent.Executor, agent.Model = spec.executor, "default"
			} else {
				agent.Executor, agent.Model = executors[i%len(executors)].ID, "default"
			}
		}
		if err := tx.SaveAgent(agent); err != nil {
			return nil, err
		}
		agents = append(agents, agent)
	}
	if err := tx.MarkDefaultRosterSeeded(); err != nil {
		return nil, err
	}
	return agents, nil
}

// ListOrInitGlobalAgents returns global member profiles, seeding the 5 default
// cat profiles once on a fresh database before any workspace is created.
// On an upgraded database that already has workspaces and zero global profiles,
// it records the roster marker without resurrecting intentionally deleted profiles.
func (s *Service) ListOrInitGlobalAgents(ctx context.Context, executors []ExecutorOption, models []string) ([]domws.Agent, error) {
	var agents []domws.Agent
	needSeed := false
	markExistingEmpty := false
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		agents, err = tx.GlobalAgents()
		if err != nil || len(agents) > 0 {
			return err
		}
		seeded, err := tx.DefaultRosterSeeded()
		if err != nil || seeded {
			return err
		}
		workspaces, err := tx.Workspaces()
		if err != nil {
			return err
		}
		if len(workspaces) > 0 {
			markExistingEmpty = true
			return nil
		}
		needSeed = true
		return nil
	})
	if err != nil {
		return agents, err
	}
	if markExistingEmpty {
		_ = s.store.Write(ctx, func(tx *store.Tx) error {
			return tx.MarkDefaultRosterSeeded()
		})
		return agents, nil
	}
	if !needSeed {
		return agents, nil
	}
	err = s.store.Write(ctx, func(tx *store.Tx) error {
		var err error
		workspaces, err := tx.Workspaces()
		if err != nil {
			return err
		}
		if len(workspaces) > 0 {
			return tx.MarkDefaultRosterSeeded()
		}
		agents, err = EnsureDefaultGlobalAgentsInTx(tx, executors, models)
		return err
	})
	return agents, err
}

// InitializeMembersInTx seeds default global profiles on a fresh database and
// links up to 5 enabled profiles into workspaceID.
func InitializeMembersInTx(tx *store.Tx, workspaceID string, executors []ExecutorOption, models []string) error {
	agents, err := EnsureDefaultGlobalAgentsInTx(tx, executors, models)
	if err != nil {
		return err
	}
	selected := []domws.Agent{}
	for _, agent := range agents {
		if agent.Disabled || len(selected) == len(defaultMembers) {
			continue
		}
		if err := domws.ValidateAgent(agent, selected, []string{agent.Model}); err != nil {
			continue
		}
		member := domws.WorkspaceMember{WorkspaceID: workspaceID, AgentID: agent.ID, Enabled: true, Revision: 1}
		if err := tx.SaveMember(member); err != nil {
			return err
		}
		selected = append(selected, agent)
	}
	return nil
}

// CreateWorkspace persists a new workspace and links initial members atomically.
func (s *Service) CreateWorkspace(ctx context.Context, ws domws.Workspace, executors []ExecutorOption, models []string) (domws.Workspace, error) {
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		return InitializeMembersInTx(tx, ws.ID, executors, models)
	})
	return ws, err
}

// UpdateWorkspaceInput carries already-validated workspace fields for CAS update.
type UpdateWorkspaceInput struct {
	Name               string
	Description        string
	Root               string
	RepoURL            string
	BaseBranch         string
	PRProvider         string
	PRCustomCommand    string
	PRDeliveryOverride *domws.PRDeliveryPolicyOverride
}

// UpdateWorkspace updates a workspace under CAS and seals native sessions if
// the bound project root changed.
func (s *Service) UpdateWorkspace(ctx context.Context, id, ifMatch string, in UpdateWorkspaceInput) (domws.Workspace, error) {
	var ws domws.Workspace
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		var err error
		ws, err = tx.Workspace(id)
		if err != nil {
			return err
		}
		if err := checkIfMatch(ifMatch, ws.Revision); err != nil {
			return err
		}
		var sealedThreads []string
		if ws.Root != in.Root {
			active, err := tx.Active()
			if err != nil {
				return err
			}
			if slices.ContainsFunc(active, func(run domexec.Run) bool { return run.WorkspaceID == ws.ID }) {
				return domid.ErrConflict
			}
			allCandidates, err := tx.Executions(ws.ID)
			if err != nil {
				return err
			}
			for _, candidate := range allCandidates {
				if candidate.Kind == "verify_dir" {
					continue
				}
				if candidate.Status == "active" || candidate.Status == "completed" || candidate.Status == "uncertain" {
					return errorf("candidate_pending", "该工作空间仍有未应用或未丢弃的候选变更，请先在对应会话中选择应用或丢弃后再更换项目目录")
				}
			}
			list, err := tx.ThreadsAny(ws.ID)
			if err != nil {
				return err
			}
			for _, thread := range list {
				sealedThreads = append(sealedThreads, thread.ID)
			}
		}
		ws.Name = in.Name
		ws.Description = in.Description
		ws.Root = in.Root
		ws.RepoURL = in.RepoURL
		ws.BaseBranch = in.BaseBranch
		ws.PRProvider = in.PRProvider
		ws.PRCustomCommand = in.PRCustomCommand
		ws.PRDeliveryOverride = in.PRDeliveryOverride
		ws.Revision++
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		for _, threadID := range sealedThreads {
			if err := tx.SealThreadSessions(threadID); err != nil {
				return err
			}
		}
		return nil
	})
	return ws, err
}

// DeleteWorkspace removes a workspace and returns captured disk/git cleanup targets.
func (s *Service) DeleteWorkspace(ctx context.Context, id string) (ExecutionCleanup, error) {
	var out ExecutionCleanup
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		ws, err := tx.Workspace(id)
		if err != nil {
			return err
		}
		active, err := tx.Active()
		if err != nil {
			return err
		}
		if slices.ContainsFunc(active, func(run domexec.Run) bool { return run.WorkspaceID == id }) {
			return errorf("run_active", "有协作正在进行，请先停止再删除")
		}
		out.Candidates, err = tx.Executions(id)
		if err != nil {
			return err
		}
		seenRoot := map[string]bool{}
		addRoot := func(root string) {
			if root != "" && !seenRoot[root] {
				seenRoot[root] = true
				out.Roots = append(out.Roots, root)
			}
		}
		addRoot(ws.Root)
		for _, item := range out.Candidates {
			addRoot(item.CanonicalRoot)
		}
		seenScope := map[string]bool{}
		addScope := func(scope string) {
			if scope != "" && !seenScope[scope] {
				seenScope[scope] = true
				out.IOScopes = append(out.IOScopes, scope)
			}
		}
		list, err := tx.ThreadsAny(id)
		if err != nil {
			return err
		}
		for _, th := range list {
			addScope(th.ID)
			addScope(th.TaskID)
		}
		tasks, err := tx.Tasks(id)
		if err != nil {
			return err
		}
		for _, task := range tasks {
			addScope(task.ID)
		}
		return tx.DeleteWorkspace(id)
	})
	if err == nil && s.OnWorkspaceDeleted != nil {
		s.OnWorkspaceDeleted(context.WithoutCancel(ctx), id)
	}
	return out, err
}

// BootstrapResult holds the atomically bootstrapped workspace, thread and members.
type BootstrapResult struct {
	Workspace domws.Workspace
	Thread    domconv.Thread
	Agents    []domws.Agent
}

// Bootstrap creates or reuses a workspace, initializes members, and creates the
// first conversation idempotently under one transaction.
func (s *Service) Bootstrap(ctx context.Context, key, reqDigest, workspaceID, title string, executors []ExecutorOption, models []string) (BootstrapResult, error) {
	var out BootstrapResult
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		previous, previousDigest, err := tx.BootstrapReceipt(key)
		if err == nil {
			if previousDigest != reqDigest {
				return errorf("conflict", "相同首次启动键不能用于不同请求")
			}
			out.Workspace, err = tx.Workspace(previous.WorkspaceID)
			if err != nil {
				return err
			}
			out.Thread, err = tx.Thread(previous.ThreadID)
			if err != nil {
				return err
			}
			out.Agents, err = tx.Agents(out.Workspace.ID)
			return err
		}
		if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		wsID := strings.TrimSpace(workspaceID)
		if wsID == "" {
			out.Workspace = domws.Workspace{ID: domid.NewID(), Name: "未命名项目", Root: "", Revision: 1, CreatedAt: domid.Now()}
			if err := tx.SaveWorkspace(out.Workspace); err != nil {
				return err
			}
		} else {
			out.Workspace, err = tx.Workspace(wsID)
			if err != nil {
				return err
			}
		}
		if err := InitializeMembersInTx(tx, out.Workspace.ID, executors, models); err != nil {
			return err
		}
		out.Agents, err = tx.Agents(out.Workspace.ID)
		if err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		out.Thread = domconv.Thread{ID: domid.NewID(), WorkspaceID: out.Workspace.ID, ContinuityScopeID: domid.NewID(), Title: strings.TrimSpace(title), Revision: 1, UpdatedAt: domid.Now()}
		ApplyThreadDefaults(&out.Thread, out.Agents, settings)
		if err := ValidateThread(out.Thread, out.Agents); err != nil {
			return err
		}
		if err := tx.SaveThread(out.Thread); err != nil {
			return err
		}
		return tx.SaveBootstrapReceipt(key, reqDigest, out.Workspace.ID, out.Thread.ID)
	})
	return out, err
}

func validateUniqueCatAvatar(tx *store.Tx, avatar, excludeAgentID string) error {
	if !domws.IsCatAvatar(avatar) {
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
			return errorf("avatar_in_use", "this cat avatar is already used by another member")
		}
	}
	return nil
}

// CreateGlobalAgent validates cat-avatar uniqueness and persists a new profile.
func (s *Service) CreateGlobalAgent(ctx context.Context, agent domws.Agent, models []string) (domws.Agent, error) {
	agent.ID, agent.WorkspaceID, agent.Membership, agent.Revision = domid.NewID(), "", nil, 1
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		if err := validateUniqueCatAvatar(tx, agent.Avatar, ""); err != nil {
			return err
		}
		if err := domws.ValidateAgent(agent, nil, models); err != nil {
			return err
		}
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		if err := tx.MarkDefaultRosterSeeded(); err != nil {
			return err
		}
		var err error
		agent, err = tx.Agent(agent.ID)
		return err
	})
	return agent, err
}

// UpdateGlobalAgent updates a global profile under CAS and reports whether the
// profile transitioned from enabled to disabled (requiring active run cancellation).
func (s *Service) UpdateGlobalAgent(ctx context.Context, id, ifMatch string, agent domws.Agent, models []string, validateAvatar func(newAvatar, oldAvatar string) error) (domws.Agent, bool, error) {
	revoked := false
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		old, err := tx.Agent(id)
		if err != nil {
			return err
		}
		if err := checkIfMatch(ifMatch, old.Revision); err != nil {
			return err
		}
		if validateAvatar != nil {
			if err := validateAvatar(agent.Avatar, old.Avatar); err != nil {
				return err
			}
		}
		if err := validateUniqueCatAvatar(tx, agent.Avatar, old.ID); err != nil {
			return err
		}
		agent.ID, agent.WorkspaceID, agent.Membership, agent.Revision = old.ID, "", nil, old.Revision+1
		if err := domws.ValidateAgent(agent, nil, models); err != nil {
			return err
		}
		revoked = agent.Disabled && !old.Disabled
		return tx.SaveAgent(agent)
	})
	return agent, revoked, err
}

// DeleteGlobalAgent deletes a reusable agent profile under CAS.
func (s *Service) DeleteGlobalAgent(ctx context.Context, id, ifMatch string) error {
	return s.store.Write(ctx, func(tx *store.Tx) error {
		agent, err := tx.Agent(id)
		if err != nil {
			return err
		}
		if err := checkIfMatch(ifMatch, agent.Revision); err != nil {
			return err
		}
		if err := tx.MarkDefaultRosterSeeded(); err != nil {
			return err
		}
		return tx.DeleteAgentProfile(id)
	})
}

// SaveWorkspaceMember links or updates a workspace member under CAS and reports
// whether membership was disabled.
func (s *Service) SaveWorkspaceMember(ctx context.Context, member domws.WorkspaceMember, update bool, ifMatch string) (domws.Agent, bool, error) {
	var agent domws.Agent
	revoked := false
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		old, err := tx.Member(member.WorkspaceID, member.AgentID)
		if update {
			if err != nil {
				return err
			}
			if err := checkIfMatch(ifMatch, old.Revision); err != nil {
				return err
			}
			member.Revision = old.Revision + 1
			revoked = old.Enabled && !member.Enabled
		} else {
			if err == nil {
				return domid.ErrConflict
			}
			if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			member.Revision = 1
		}
		if err := tx.SaveMember(member); err != nil {
			return err
		}
		agent, err = tx.WorkspaceAgent(member.WorkspaceID, member.AgentID)
		return err
	})
	return agent, revoked, err
}

// UnlinkWorkspaceMember removes a member link from a workspace under CAS.
func (s *Service) UnlinkWorkspaceMember(ctx context.Context, workspaceID, agentID, ifMatch string) error {
	return s.store.Write(ctx, func(tx *store.Tx) error {
		member, err := tx.Member(workspaceID, agentID)
		if err != nil {
			return err
		}
		if err := checkIfMatch(ifMatch, member.Revision); err != nil {
			return err
		}
		return tx.DeleteMember(member.WorkspaceID, member.AgentID)
	})
}
