import { useEffect, useRef, useState } from "react";
import {
  createWorkspaceTask,
  listWorkspaceAgents,
  startTask,
  type Agent,
  type ProjectTaskView,
  type Run,
} from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { orderedCrew } from "../../lib/roster";
import { errorText } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import taskBoard from "../../styles/task-board.module.css";
import styles from "../../styles/project.module.css";
import { Avatar } from "../../components/ui/Avatar";
import { Icon } from "../../components/ui/Icon";
import { Select } from "../../components/ui/Select";

const cx = scoped(base, controls, styles, taskBoard);

export function TaskCreateForm({
  workspaces,
  inline = false,
  workspaceID = "",
  parentID,
  threadID,
  initialGoal = "",
  onCancel,
  onCreated,
}: {
  workspaces: Record<string, string>;
  inline?: boolean;
  workspaceID?: string;
  parentID?: string;
  threadID?: string;
  initialGoal?: string;
  onCancel?: () => void;
  onCreated: (task: ProjectTaskView, run?: Run) => void;
}) {
  useLanguage();
  const [workspace, setWorkspace] = useState(
    workspaceID || Object.keys(workspaces)[0] || "",
  );
  const [priority, setPriority] = useState("2");
  const [members, setMembers] = useState<Agent[]>([]);
  const [owner, setOwner] = useState("");
  const [title, setTitle] = useState(initialGoal.split("\n")[0].slice(0, 100));
  const [goal, setGoal] = useState(initialGoal);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState<ProjectTaskView>();
  const requestID = useRef(crypto.randomUUID());
  useEffect(() => {
    let canceled = false;
    setMembers([]);
    setOwner("");
    if (workspace)
      void listWorkspaceAgents(workspace)
        .then((page) => {
          if (!canceled)
            setMembers((page.items ?? []).filter((member) => !member.disabled));
        })
        .catch((failure) => {
          if (!canceled) setError(errorText(failure));
        });
    return () => {
      canceled = true;
    };
  }, [workspace]);
  const submit = async (start: boolean) => {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const task =
        saved ??
        (await createWorkspaceTask(workspace, {
          request_id: requestID.current,
          title: title.trim(),
          goal: goal.trim() || title.trim(),
          owner_member_id: owner,
          priority: Number(priority),
          parent_id: parentID,
          thread_id: threadID,
        }));
      setSaved(task);
      const run = start ? await startTask(task.task.id) : undefined;
      onCreated(task, run);
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  };
  const workspacePicker = (
    <label>
      <span className={inline ? cx("sr-only") : undefined}>
        {t("所属工作空间", "Project")}
      </span>
      <Select
        aria-label={t("所属工作空间", "Project")}
        required
        value={workspace}
        disabled={busy || !!saved || !!parentID || !!threadID}
        onChange={setWorkspace}
      >
        {Object.entries(workspaces).map(([id, name]) => (
          <option key={id} value={id}>
            {name}
          </option>
        ))}
      </Select>
    </label>
  );
  return (
    <form
      className={cx("task-create-form", inline ? "task-inline" : "task-form")}
      onKeyDown={(e) => {
        if (inline && !busy && !e.nativeEvent.isComposing && e.key === "Escape")
          onCancel?.();
      }}
      onSubmit={(event) => {
        event.preventDefault();
        void submit(false);
      }}
    >
      {inline ? (
        <div className={cx("task-inline-head")}>
          <strong>{t("新建持久任务", "New persistent task")}</strong>
          {workspacePicker}
          <button
            disabled={busy}
            type="button"
            aria-label={t("关闭新建任务", "Close new task")}
            onClick={onCancel}
          >
            <Icon name="close" size={14} />
          </button>
        </div>
      ) : (
        <p className={cx("section-note")}>
          {parentID
            ? t(
                "子任务保留父任务关联，并共享协作预算。",
                "Subtasks remain linked to their parent task and share its collaboration budget.",
              )
            : threadID
              ? t(
                  "把当前讨论整理成任务，继续使用这个会话。",
                  "Turn the current discussion into a task while continuing in this conversation.",
                )
              : t(
                  "先保存目标，准备好后再开始执行。",
                  "Save the objective first, or create and start execution right away.",
                )}
        </p>
      )}
      <label>
        <span className={inline ? cx("sr-only") : undefined}>
          {t("任务标题", "Task title")}
        </span>
        <input
          autoFocus
          required
          maxLength={150}
          value={title}
          disabled={busy || !!saved}
          onChange={(event) => setTitle(event.target.value)}
          placeholder={t(
            "任务标题（例如：验证隔离 worktree 清理钩子）",
            "e.g., Fix conversation navigation highlight",
          )}
        />
      </label>
      <label>
        <span className={inline ? cx("sr-only") : undefined}>
          {t("目标与交付要求", "Goal & delivery requirements")}
        </span>
        <textarea
          value={goal}
          disabled={busy || !!saved}
          maxLength={16000}
          onChange={(event) => setGoal(event.target.value)}
          placeholder={t(
            "写明验收标准与边界（将作为 v1 不可变修订存档）…",
            "Describe the expected outcome, constraints, and acceptance criteria…",
          )}
          rows={inline ? 2 : 5}
        />
      </label>
      <div className={cx("task-create-footer")}>
        <div className={cx("task-create-properties")}>
          {!inline && workspacePicker}
          <div className={cx("task-owner-field")}>
            <span className={cx(inline ? "sr-only" : "task-owner-label")}>
              {t("任务负责人", "Task owner")}
            </span>
            <div
              className={cx("task-owner-strip")}
              role="group"
              aria-label={t("任务负责人", "Task owner")}
            >
              {(!inline || !members.length) && (
                <button
                  type="button"
                  className={cx("task-owner-pill", owner === "" && "active")}
                  aria-pressed={owner === ""}
                  disabled={busy || !!saved || !!threadID}
                  onClick={() => setOwner("")}
                >
                  <span>
                    {t("沿用空间默认成员", "Use project default member")}
                  </span>
                </button>
              )}
              {orderedCrew(members).map((member) => (
                <button
                  key={member.id}
                  type="button"
                  className={cx(
                    "task-owner-pill",
                    owner === member.id && "active",
                  )}
                  aria-pressed={owner === member.id}
                  disabled={busy || !!saved || !!threadID}
                  onClick={() => setOwner(owner === member.id ? "" : member.id)}
                >
                  <Avatar
                    name={member.display_name}
                    avatar={member.avatar}
                    executor={member.executor}
                    showBadge={false}
                    size={20}
                    transparent
                  />
                  <span>{member.display_name}</span>
                </button>
              ))}
            </div>
          </div>
          <Select
            containerClassName={cx("priority-slot")}
            value={priority}
            disabled={busy || !!saved}
            onChange={setPriority}
            aria-label={t("任务优先级", "Priority")}
          >
            <option value="3">P0</option>
            <option value="2">P1</option>
            <option value="1">P2</option>
          </Select>
        </div>
        {error && (
          <p role="alert" className={cx("error")}>
            {error}
            {saved &&
              t(
                "；任务已保存，可以重试开始或查看任务。",
                "; the task has been saved — you can retry starting it or view the task.",
              )}
          </p>
        )}
        <div className={cx("task-actions")}>
          {!inline && onCancel && (
            <button type="button" className="cg-pill-btn" onClick={onCancel}>
              {t("取消", "Cancel")}
            </button>
          )}
          <button
            type="submit"
            className={inline ? "cg-pill-btn primary" : "cg-pill-btn"}
            disabled={busy || !workspace || !title.trim()}
          >
            {saved
              ? t("查看已保存任务", "View saved task")
              : inline
                ? t("创建并打开", "Create & open")
                : t("保存任务", "Save task")}
          </button>
          <button
            type="button"
            className={inline ? "cg-pill-btn" : "cg-pill-btn primary"}
            disabled={busy || !workspace || !title.trim()}
            onClick={() => void submit(true)}
          >
            {busy
              ? t("正在保存…", "Saving…")
              : saved
                ? t("重试开始", "Retry start")
                : t("创建并开工", "Create & start")}
          </button>
        </div>
      </div>
    </form>
  );
}
