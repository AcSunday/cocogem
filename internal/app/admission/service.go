// Package admission owns the single Run admission and creation factory,
// deterministic recipient routing, initial step planning, and pre-transaction
// skill snapshotting so filesystem I/O never runs inside SQLite write locks.
package admission

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domskill "github.com/AcSunday/cocogem/internal/domain/skill"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolweb "github.com/AcSunday/cocogem/internal/tool/web"
)

// MaxActiveRuns is the baseline queue capacity ceiling; Engine scales it
// upward when cross-conversation concurrency increases.
const MaxActiveRuns = 200

// ErrQueueFull keeps queue exhaustion distinct from other admission failures.
var ErrQueueFull = errors.New("执行队列已满")

// Error re-exports the shared coded application error type.
type Error = permissionsvc.Error

func errorf(code, format string, args ...any) error {
	return permissionsvc.Errorf(code, format, args...)
}

// SkillStamp holds the pre-computed skill versions and deterministic snapshot
// hash captured from disk BEFORE opening a SQLite write transaction.
type SkillStamp struct {
	Root      string
	Selection []string
	Versions  map[string]string
	Hash      string
	Bundle    domskill.ResolvedBundle
	HasBundle bool
}

// SnapshotSkills reads built-in/user/project skills from disk once outside any
// SQLite write lock and returns the frozen built-in selection, versions, and
// snapshot hash. Unknown/removed IDs in selection are tolerated on read paths.
func SnapshotSkills(reg *skill.Registry, root string, selection []string) (SkillStamp, error) {
	stamp := SkillStamp{
		Root:      root,
		Selection: slices.Clone(selection),
		Versions:  map[string]string{},
	}
	if reg == nil {
		return stamp, nil
	}
	resolved := reg.ResolveTolerant(selection)
	stamp.Selection = resolved
	snap := reg.Snapshot(root)
	enabled, err := snap.Enabled(resolved)
	if err != nil {
		return stamp, err
	}
	for _, info := range enabled {
		stamp.Versions[info.ID] = info.Version
	}
	hash, err := snap.SnapshotHash(resolved)
	if err != nil {
		return stamp, err
	}
	stamp.Hash = hash
	bundle, err := snap.BuildBundle(resolved)
	if err != nil {
		return stamp, err
	}
	stamp.Bundle = bundle
	stamp.HasBundle = true
	return stamp, nil
}

// SnapshotLegacySkills snapshots a historical Run (Run.SkillIDs == nil) using
// pre-global-settings allowlist semantics so retrying an older Run never
// expands its selection to include previously unselected project skills.
func SnapshotLegacySkills(reg *skill.Registry, root string, selection []string) SkillStamp {
	stamp := SkillStamp{
		Root:      root,
		Selection: slices.Clone(selection),
		Versions:  map[string]string{},
	}
	if reg == nil {
		return stamp
	}
	snap := reg.Snapshot(root)
	for _, info := range snap.LegacyEnabled(selection) {
		stamp.Versions[info.ID] = info.Version
	}
	stamp.Hash = snap.LegacySnapshotHash(selection)
	return stamp
}

// Matches reports whether this pre-computed stamp still matches the root and
// resolved built-in selection observed inside the write transaction.
func (s SkillStamp) Matches(root string, selection []string) bool {
	if s.Root != root {
		return false
	}
	if (s.Selection == nil) != (selection == nil) {
		return false
	}
	return slices.Equal(s.Selection, selection)
}

// Service validates and persists queued runs atomically via a single factory.
type Service struct {
	store  *store.Store
	perms  *permissionsvc.Service
	tasks  *tasksvc.Service
	skills *skill.Registry
}

// New constructs the Run admission service.
func New(db *store.Store, perms *permissionsvc.Service, tasks *tasksvc.Service, skills *skill.Registry) *Service {
	if perms == nil {
		perms = permissionsvc.New(db)
	}
	if tasks == nil {
		tasks = tasksvc.New(db, perms)
	}
	return &Service{store: db, perms: perms, tasks: tasks, skills: skills}
}

// SubmitOptions carries caller-supplied runtime capability checks and limits
// evaluated during Run admission.
type SubmitOptions struct {
	ModelAvailable   bool
	SearchEnabled    bool
	MaxActiveRuns    int
	ExecutionPolicy  *domexec.ExecutionPolicy
	AllowedModels    []string
	ValidateExecutor func(executor string) error
	ValidateAvatar   func(avatar string) error
}

func digestInput(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func validateSourceSelection(ids []string) error {
	if len(ids) > 5 {
		return fmt.Errorf("每次任务最多选择 5 份上传资料")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			return fmt.Errorf("上传资料引用不能为空或重复")
		}
		seen[id] = true
	}
	return nil
}

// SubmitThreadRun validates and freezes one user message submission into a
// queued Run, snapshotting skills from disk before entering the write lock.
func (s *Service) SubmitThreadRun(ctx context.Context, threadID, key string, in domexec.RunInput, opts SubmitOptions) (domexec.Run, error) {
	if len(key) < 16 || len(key) > 100 {
		return domexec.Run{}, errors.New("有效的 Idempotency-Key 是必需的")
	}
	if strings.TrimSpace(in.Message) == "" || len([]rune(in.Message)) > 16000 {
		return domexec.Run{}, errors.New("问题必须为 1–16000 个字符")
	}
	// Pre-read workspace root and global settings to snapshot skills outside the SQLite write lock.
	var preWS domws.Workspace
	var preSettings domws.Settings
	var havePreWS bool
	_ = s.store.Read(ctx, func(tx *store.Tx) error {
		th, err := tx.Thread(threadID)
		if err != nil {
			return err
		}
		ws, err := tx.Workspace(th.WorkspaceID)
		if err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		preWS, preSettings, havePreWS = ws, settings, true
		return nil
	})
	var preStamp SkillStamp
	var preStampOK bool
	if havePreWS && s.skills != nil {
		if stamp, err := SnapshotSkills(s.skills, preWS.Root, preSettings.SkillIDs); err == nil {
			preStamp, preStampOK = stamp, true
		}
	}

	hash := digestInput(in)
	var run domexec.Run
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		previous, oldHash, err := tx.Idempotent(threadID, key)
		if err == nil {
			if oldHash != hash {
				return domid.ErrConflict
			}
			run = previous
			return nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		th, err := tx.Thread(threadID)
		if err != nil {
			return err
		}
		agents, err := tx.Agents(th.WorkspaceID)
		if err != nil {
			return err
		}
		if !opts.ModelAvailable {
			return errorf("model_unavailable", "没有可用的本机 CLI，请检查 CLI 安装和现有连接配置")
		}
		route, err := ResolveRouting(in, th, agents)
		if err != nil {
			return err
		}
		if route.Decision == "clarify" {
			return errorf("routing_clarification", "%s", route.Clarification)
		}
		run, err = s.queueRunInTx(tx, th, in, route, key, hash, opts, preStamp, preStampOK)
		return err
	})
	return run, err
}

// StartTaskRun launches a durable Task once (idempotently returning any
// existing latest Run for that Task). Skills are snapshotted before the write lock.
func (s *Service) StartTaskRun(ctx context.Context, taskID string, opts SubmitOptions) (domexec.Run, error) {
	var preWS domws.Workspace
	var preSettings domws.Settings
	var havePreWS bool
	var hasParentTask bool
	_ = s.store.Read(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		hasParentTask = task.ParentID != ""
		ws, err := tx.Workspace(task.WorkspaceID)
		if err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		preWS, preSettings, havePreWS = ws, settings, true
		return nil
	})
	var preStamp SkillStamp
	var preStampOK bool
	if havePreWS && !hasParentTask && s.skills != nil {
		if stamp, err := SnapshotSkills(s.skills, preWS.Root, preSettings.SkillIDs); err == nil {
			preStamp, preStampOK = stamp, true
		}
	}

	var run domexec.Run
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		if previous, err := tx.LatestTaskRun(task.ID); err == nil {
			run = previous
			return nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if task.Status != "ready" && task.Status != "draft" {
			return errorf("task_not_ready", "请先恢复任务，再开始执行")
		}
		if !opts.ModelAvailable {
			return errorf("model_unavailable", "没有可用的本机 CLI，请检查现有连接配置")
		}
		agents, err := tx.Agents(task.WorkspaceID)
		if err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		var th domconv.Thread
		if task.ThreadID == "" {
			revision, err := tx.TaskRevision(task.ID, task.CurrentRevision)
			if err != nil {
				return err
			}
			title := task.Title
			if title == "" {
				title = strings.SplitN(revision.Goal, "\n", 2)[0]
				title = string([]rune(title)[:min(100, len([]rune(title)))])
			}
			th = domconv.Thread{
				ID: domid.NewID(), WorkspaceID: task.WorkspaceID, TaskID: task.ID,
				ContinuityScopeID: task.ContinuityScopeID, Title: title,
				CoordinatorID: task.OwnerMemberID, Revision: 1, UpdatedAt: domid.Now(),
				Internal: task.ParentID != "",
			}
			tasksvc.ApplyThreadDefaults(&th, agents, settings)
			if !slices.Contains(th.AgentIDs, th.CoordinatorID) {
				th.AgentIDs = append([]string{th.CoordinatorID}, th.AgentIDs...)
			}
			if err := tasksvc.ValidateThread(th, agents); err != nil {
				return err
			}
			if err := tx.SaveThread(th); err != nil {
				return err
			}
			task.ThreadID, task.UpdatedAt = th.ID, domid.Now()
			if task.Status == "draft" {
				task.Status = "ready"
			}
			if err := tx.SaveTask(task, task.CurrentRevision); err != nil {
				return err
			}
		} else {
			th, err = tx.Thread(task.ThreadID)
			if err != nil {
				return err
			}
			if th.TaskID != task.ID {
				return domid.ErrConflict
			}
		}
		revision, err := tx.TaskRevision(task.ID, task.CurrentRevision)
		if err != nil {
			return err
		}
		in := domexec.RunInput{Message: revision.Goal, Targets: []string{th.CoordinatorID}, ResearchScope: "auto"}
		route := domexec.Routing{Decision: "discuss", Targets: []string{th.CoordinatorID}, Explanation: "交给任务负责人推进"}
		run, err = s.queueRunInTx(tx, th, in, route, "task-launch-"+task.ID, digestInput(in), opts, preStamp, preStampOK)
		return err
	})
	return run, err
}

// queueRunInTx is the single atomic Run persistence factory for thread messages
// and task launches.
func (s *Service) queueRunInTx(tx *store.Tx, th domconv.Thread, in domexec.RunInput, route domexec.Routing, key, hash string, opts SubmitOptions, preStamp SkillStamp, preStampOK bool) (domexec.Run, error) {
	var run domexec.Run
	ws, err := tx.Workspace(th.WorkspaceID)
	if err != nil {
		return run, err
	}
	agents, err := tx.Agents(ws.ID)
	if err != nil {
		return run, err
	}
	if in.ResearchScope == "web_discovery" && !opts.SearchEnabled {
		return run, errorf("search_unavailable", "在线搜索尚未配置")
	}
	if len(in.SourceURLs) > 10 || len(in.ArtifactRefs) > 5 || len(in.SourceIDs) > 5 {
		return run, errors.New("资料引用过多")
	}
	if err := validateSourceSelection(in.SourceIDs); err != nil {
		return run, err
	}
	for _, id := range in.SourceIDs {
		imported, err := tx.SourceImport(id)
		if err != nil || imported.ThreadID != th.ID || imported.WorkspaceID != ws.ID {
			return run, errorf("invalid_source", "上传资料不属于当前会话")
		}
		if imported.OriginalContent == "" {
			return run, errorf("source_unavailable", "资料原件不可用，请重新添加文件")
		}
	}
	for _, u := range in.SourceURLs {
		if _, err := toolweb.ValidateURL(u); err != nil {
			return run, err
		}
	}
	for _, ref := range in.ArtifactRefs {
		a, err := tx.Artifact(ref.ID, ref.Version)
		if err != nil || a.ThreadID != th.ID {
			return run, errors.New("产物引用不属于当前会话")
		}
	}
	active, err := tx.Active()
	if err != nil {
		return run, err
	}
	maxActive := opts.MaxActiveRuns
	if maxActive <= 0 {
		maxActive = MaxActiveRuns
	}
	if len(active) >= maxActive {
		return run, errorf("queue_full", "执行队列已满")
	}
	if slices.ContainsFunc(active, func(r domexec.Run) bool { return r.ThreadID == th.ID }) {
		return run, domid.ErrConflict
	}
	in.Targets = route.Targets
	if !domconv.ValidAudience(in.Audience) {
		return run, errorf("invalid_request", "audience 必须是 public、private 或 blind")
	}
	if in.Audience == domconv.AudiencePrivate {
		visibleTo, visErr := ResolvePrivateVisibleTo(in, agents)
		if visErr != nil {
			return run, errorf("invalid_request", "%s", visErr.Error())
		}
		in.VisibleTo = visibleTo
	} else {
		in.VisibleTo = nil
	}
	writeBranch := ws.Root != "" && !in.PlanOnly && len(in.Targets) <= 1 && th.TaskID != ""
	var policy *domexec.ExecutionPolicy
	if opts.ExecutionPolicy != nil {
		copied := *opts.ExecutionPolicy
		policy = &copied
	}
	run = domexec.Run{
		ID: domid.NewID(), WorkspaceID: ws.ID, Workspace: ws, ThreadID: th.ID,
		Input: in, Routing: route, ExecutionPolicy: policy,
		Status: "queued", CreatedAt: domid.Now(), CoordinatorID: th.CoordinatorID,
		SkillVersions: map[string]string{}, WriteBranch: writeBranch,
		Delivery: &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}},
	}
	settings, err := tx.Settings()
	if err != nil {
		return run, err
	}
	var inheritedParentBinding domskill.RunBinding
	hasInheritedParent := false
	if th.TaskID != "" {
		if tk, err := tx.Task(th.TaskID); err == nil && tk.ParentID != "" {
			if parentRun, err := tx.LatestTaskRun(tk.ParentID); err == nil {
				if pb, err := tx.RunSkillBinding(parentRun.ID); err == nil {
					if parentRun.SkillBundleDigest != "" && parentRun.SkillBundleDigest != pb.BundleDigest {
						return run, fmt.Errorf("%w: parent run bundle digest mismatch for %s", skill.ErrBundleCorrupted, parentRun.ID)
					}
					inheritedParentBinding = pb
					hasInheritedParent = true
					run.SkillIDs = slices.Clone(parentRun.SkillIDs)
					if parentRun.SkillVersions != nil {
						run.SkillVersions = make(map[string]string, len(parentRun.SkillVersions))
						for k, v := range parentRun.SkillVersions {
							run.SkillVersions[k] = v
						}
					}
					run.SkillSnapshot = parentRun.SkillSnapshot
					run.ChainRootRunID = pb.ChainRootRunID
					run.SkillBundleDigest = pb.BundleDigest
				} else if errors.Is(err, store.ErrNotFound) && parentRun.SkillBundleDigest != "" {
					return run, fmt.Errorf("%w: missing parent run_skill_bindings row for %s", skill.ErrBundleCorrupted, parentRun.ID)
				} else if !errors.Is(err, store.ErrNotFound) {
					return run, err
				}
			} else if !errors.Is(err, store.ErrNotFound) {
				return run, err
			}
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return run, err
		}
	}
	var rootStamp SkillStamp
	if !hasInheritedParent {
		selection := settings.SkillIDs
		if s.skills != nil {
			selection = s.skills.ResolveTolerant(settings.SkillIDs)
		}
		stamp := preStamp
		if !preStampOK || !preStamp.Matches(ws.Root, selection) {
			stamp, err = SnapshotSkills(s.skills, ws.Root, selection)
			if err != nil {
				return run, err
			}
		}
		rootStamp = stamp
		run.SkillIDs = stamp.Selection
		run.SkillVersions = stamp.Versions
		run.SkillSnapshot = stamp.Hash
		if stamp.HasBundle {
			run.ChainRootRunID = run.ID
			run.SkillBundleDigest = stamp.Bundle.Bundle.BundleDigest
		}
	}

	steps, err := Plan(run.ID, in, agents)
	if err != nil {
		return run, err
	}
	for _, step := range steps {
		a := agents[slices.IndexFunc(agents, func(a domws.Agent) bool { return a.ID == step.AgentID })]
		if opts.ValidateExecutor != nil {
			if err := opts.ValidateExecutor(a.Executor); err != nil {
				return run, err
			}
		}
		if opts.ValidateAvatar != nil {
			if err := opts.ValidateAvatar(a.Avatar); err != nil {
				return run, err
			}
		}
		if err := domws.ValidateAgent(a, nil, opts.AllowedModels); err != nil {
			return run, err
		}
		if !slices.ContainsFunc(run.Agents, func(x domws.Agent) bool { return x.ID == a.ID }) {
			run.Agents = append(run.Agents, a)
		}
		if !slices.Contains(th.AgentIDs, a.ID) {
			th.AgentIDs = append(th.AgentIDs, a.ID)
		}
	}
	if len(th.AgentIDs) > domws.MaxThreadMembers {
		return run, fmt.Errorf("会话不能超过 %d 个成员", domws.MaxThreadMembers)
	}
	for _, a := range agents {
		if !a.Disabled && slices.Contains(th.AgentIDs, a.ID) && !slices.ContainsFunc(run.Agents, func(x domws.Agent) bool { return x.ID == a.ID }) {
			run.Agents = append(run.Agents, a)
		}
	}
	th.UpdatedAt = domid.Now()
	th.Revision++
	if err := tx.SaveThread(th); err != nil {
		return run, err
	}
	messageID := domid.NewID()
	var task tasksvc.TaskView
	if th.TaskID != "" {
		task, err = s.tasks.BindRunTask(tx, th, in, messageID, run.ID)
		if err != nil {
			return run, err
		}
		run.TaskID, run.TaskRevision, run.BudgetAccountID = task.Task.ID, task.Task.CurrentRevision, task.Budget.ID
		copied := domtask.NormalizeBudgetPolicy(task.Budget.Policy)
		run.CollaborationPolicy = &copied
	} else {
		run.TaskIntake = true
		copied := domtask.NormalizeBudgetPolicy(settings.CollaborationBudget)
		run.CollaborationPolicy = &copied
	}
	run.PolicyVersion = 1
	if err := s.perms.EnsureRunAuthorization(tx, &run, messageID); err != nil {
		return run, err
	}
	if err := tx.InsertRun(run, key, hash); err != nil {
		return run, err
	}
	if hasInheritedParent {
		if _, _, err := tx.InheritRunSkillBundle(inheritedParentBinding.RunID, run.ID); err != nil {
			return run, err
		}
	} else if rootStamp.HasBundle {
		if err := tx.SaveSkillBundle(rootStamp.Bundle); err != nil {
			return run, err
		}
		if err := tx.BindRunSkillBundle(domskill.RunBinding{
			RunID:          run.ID,
			ChainRootRunID: run.ID,
			BundleDigest:   rootStamp.Bundle.Bundle.BundleDigest,
		}); err != nil {
			return run, err
		}
	}
	if err := tx.PublishSourceImports(run, in.SourceIDs); err != nil {
		return run, err
	}
	if run.TaskID != "" {
		manifest, err := s.tasks.PrepareContextInTx(tx, task.Task.ID, task.Task.CurrentRevision, tasksvc.ContextHostInput(run))
		if err != nil {
			return run, err
		}
		run.ContextRef = manifest.ID
		run.InputDigest = tasksvc.ContextInputDigest(task, manifest, messageID, in)
	}
	if err := tx.SaveRun(run); err != nil {
		return run, err
	}
	message := domconv.Message{
		ID: messageID, ThreadID: th.ID, RunID: run.ID, Role: "user",
		Content: in.Message, Status: "completed", CreatedAt: domid.Now(), AgentName: "你",
	}
	if meta := in.UserAudienceMeta(); meta.IsRestricted() {
		message.ApplyAudience(meta)
	}
	if err := tx.SaveMessage(message); err != nil {
		return run, err
	}
	for _, step := range steps {
		if err := tx.SaveStep(step); err != nil {
			return run, err
		}
	}
	return run, tx.AppendEvent(run.ID, "", "", "run_queued", run)
}
