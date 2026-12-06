import { Select } from "../../components/ui/Select";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import {
  directoryGitInfo,
  type GitRepoInfo,
  type PRDeliveryPolicy,
  type PRDeliveryPolicyOverride,
  type System,
  type Workspace,
} from "../../api/client";
import { normalizePRDeliveryPolicy } from "../settings/useGlobalSettings";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import members from "../../styles/member-editor.module.css";
import settings from "../../styles/settings.module.css";
import { errorText, skillLabel } from "../../lib/presentation";
import { Modal } from "../../components/ui/Modal";
import { DirectoryPicker } from "./DirectoryPicker";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";

const cx = scoped(base, controls, layout, conversation, panels, members, settings);

export function WorkspaceForm({
  current,
  system,
  globalPRPolicy,
  close,
  save,
  onDelete,
}: {
  current?: Workspace;
  system: System;
  globalPRPolicy?: PRDeliveryPolicy | null;
  close: () => void;
  save: (value: Workspace) => Promise<void>;
  onDelete?: () => void;
}) {
  useLanguage();
  const inheritedPR = normalizePRDeliveryPolicy(globalPRPolicy);
  const [value, setValue] = useState<Workspace>(
    current ?? {
      id: "",
      name: "",
      description: "",
      root: "",
      revision: 1,
      created_at: "",
      skill_ids: null,
      repo_url: "",
      base_branch: "",
      pr_provider: "",
      pr_custom_command: "",
      pr_delivery_override: null,
    },
  );
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [browsing, setBrowsing] = useState(false);
  const [probingGit, setProbingGit] = useState(false);
  const [gitInfo, setGitInfo] = useState<GitRepoInfo | null>(null);
  const browseButton = useRef<HTMLButtonElement>(null);
  const [customRoot, setCustomRoot] = useState(
    !!current?.root && !system.roots.includes(current.root),
  );
  // Keep user's explicit repo_url / base_branch edits (including clearing
  // repo_url to stay in pure local mode) from being overwritten by auto-probe.
  const repoTouched = useRef(!!current);
  const branchTouched = useRef(!!current);
  const probeSeq = useRef(0);
  const lastProbedRoot = useRef(current?.root ?? "");
  const rootHelpID = useId();
  const skills = system.skills ?? [];
  const enabledSkills = value.skill_ids ?? skills.map((skill) => skill.id);
  const hasRoot = Boolean(value.root.trim());
  const hasRepoURL = Boolean((value.repo_url ?? "").trim());
  const hasPROverride = value.pr_delivery_override != null;
  const effectiveOverride: PRDeliveryPolicy = {
    auto_push_on_qa_pass:
      value.pr_delivery_override?.auto_push_on_qa_pass ??
      inheritedPR.auto_push_on_qa_pass,
    pr_draft: value.pr_delivery_override?.pr_draft ?? inheritedPR.pr_draft,
    on_accept_action:
      value.pr_delivery_override?.on_accept_action ??
      inheritedPR.on_accept_action,
    merge_strategy:
      value.pr_delivery_override?.merge_strategy ?? inheritedPR.merge_strategy,
  };

  const probeGit = useCallback(async (root: string, forceFill = false) => {
    const trimmed = root.trim();
    const ticket = ++probeSeq.current;
    if (!trimmed) {
      setGitInfo(null);
      setProbingGit(false);
      return;
    }
    setProbingGit(true);
    try {
      const info = await directoryGitInfo(trimmed);
      if (ticket !== probeSeq.current) return;
      if (info && typeof info.is_git === "boolean") {
        setGitInfo(info);
        if (info.is_git) {
          setValue((prev) => {
            const next = { ...prev };
            if (forceFill || !repoTouched.current) {
              next.repo_url = info.repo_url ?? "";
            }
            if (forceFill || !branchTouched.current) {
              next.base_branch = info.base_branch ?? "";
            }
            return next;
          });
        }
      } else {
        setGitInfo(null);
      }
    } catch {
      if (ticket === probeSeq.current) setGitInfo(null);
    } finally {
      if (ticket === probeSeq.current) setProbingGit(false);
    }
  }, []);

  useEffect(() => {
    const trimmed = value.root.trim();
    if (!trimmed) {
      setGitInfo(null);
      lastProbedRoot.current = "";
      return;
    }
    if (trimmed === lastProbedRoot.current) return;
    const timer = window.setTimeout(() => {
      lastProbedRoot.current = trimmed;
      void probeGit(trimmed, false);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [value.root, probeGit]);

  const updateRoot = (nextRoot: string, immediateProbe = false) => {
    setError("");
    if (nextRoot.trim() !== value.root.trim()) {
      repoTouched.current = false;
      branchTouched.current = false;
    }
    setValue((prev) => ({
      ...prev,
      root: nextRoot,
      ...(nextRoot.trim() === ""
        ? {
            repo_url: "",
            base_branch: "",
            pr_provider: "",
            pr_custom_command: "",
            pr_delivery_override: null,
          }
        : {}),
    }));
    if (immediateProbe && nextRoot.trim()) {
      lastProbedRoot.current = nextRoot.trim();
      void probeGit(nextRoot, false);
    }
  };

  const updatePROverride = (patch: Partial<PRDeliveryPolicyOverride>) => {
    setValue((prev) => ({
      ...prev,
      pr_delivery_override: {
        auto_push_on_qa_pass:
          prev.pr_delivery_override?.auto_push_on_qa_pass ??
          inheritedPR.auto_push_on_qa_pass,
        pr_draft: prev.pr_delivery_override?.pr_draft ?? inheritedPR.pr_draft,
        on_accept_action:
          prev.pr_delivery_override?.on_accept_action ??
          inheritedPR.on_accept_action,
        merge_strategy:
          prev.pr_delivery_override?.merge_strategy ??
          inheritedPR.merge_strategy,
        ...patch,
      },
    }));
  };

  const normalizedForSave = (): Workspace => {
    const rootTrimmed = value.root.trim();
    const repoTrimmed = (value.repo_url ?? "").trim();
    if (!rootTrimmed || !repoTrimmed) {
      return {
        ...value,
        repo_url: "",
        base_branch: "",
        pr_provider: "",
        pr_custom_command: "",
        pr_delivery_override: null,
      };
    }
    return {
      ...value,
      repo_url: repoTrimmed,
      base_branch: (value.base_branch ?? "").trim(),
      pr_provider: value.pr_provider || "auto",
      pr_custom_command:
        value.pr_provider === "custom"
          ? (value.pr_custom_command ?? "").trim()
          : "",
    };
  };

  return (
    <Modal
      title={
        current
          ? t("编辑工作空间", "Edit Project")
          : t("创建工作空间", "New Project")
      }
      close={close}
    >
      <form
        id="workspace-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (saving || browsing) return;
          setSaving(true);
          void save(normalizedForSave())
            .catch((error) => setError(errorText(error)))
            .finally(() => setSaving(false));
        }}
      >
        <label>
          {t("名称", "Name")}
          <input
            autoFocus
            required
            maxLength={100}
            value={value.name}
            onChange={(event) =>
              setValue({ ...value, name: event.target.value })
            }
            placeholder={t("例如：我的研究室", "e.g., Research Lab")}
          />
        </label>
        <label>
          {t("说明", "Description")}
          <textarea
            value={value.description}
            onChange={(event) =>
              setValue({ ...value, description: event.target.value })
            }
            placeholder={t(
              "这个空间想一起完成什么？",
              "What do you want to accomplish in this project?",
            )}
          />
        </label>
        <div className={cx("directory-location")}>
          <label>
            {t("本地资料目录", "Local project directory")}
            <Select
              disabled={saving || browsing}
              value={customRoot ? "custom-root" : value.root}
              onChange={(selected) => {
                setError("");
                setCustomRoot(selected === "custom-root");
                if (selected !== "custom-root") updateRoot(selected, true);
              }}
            >
              <option value="">{t("暂不绑定", "None (unbound)")}</option>
              {system.roots.map((root) => (
                <option key={root}>{root}</option>
              ))}
              <option value="custom-root">
                {t("输入目录路径…", "Enter directory path…")}
              </option>
            </Select>
          </label>
          <button
            type="button"
            ref={browseButton}
            aria-expanded={browsing}
            disabled={saving}
            onClick={() => setBrowsing((current) => !current)}
          >
            {t("浏览目录", "Browse")}
          </button>
        </div>
        {browsing && (
          <DirectoryPicker
            initialPath={value.root}
            restricted={system.roots.length > 0}
            close={() => {
              setBrowsing(false);
              browseButton.current?.focus();
            }}
            choose={(root) => {
              updateRoot(root, true);
              setCustomRoot(!system.roots.includes(root));
              setBrowsing(false);
              browseButton.current?.focus();
            }}
          />
        )}
        {customRoot && (
          <>
            <label>
              {t("目录路径", "Directory path")}
              <input
                disabled={saving || browsing}
                value={value.root}
                maxLength={4096}
                spellCheck={false}
                autoComplete="off"
                aria-describedby={rootHelpID}
                placeholder={t(
                  "例如：/完整路径/项目目录",
                  "e.g., /full/path/to/project",
                )}
                onChange={(event) => updateRoot(event.target.value, false)}
              />
            </label>
            <small id={rootHelpID}>
              {t(
                "填写本机文件夹的完整路径，支持 ~/。",
                "Enter the full path to a local folder (supports ~/). ",
              )}
              {system.roots.length > 0
                ? t(
                    "请选择上列允许目录或其子目录。",
                    "Choose one of the allowed roots above or a subdirectory.",
                  )
                : t(
                    "保存时会检查目录是否存在、可读。",
                    "Verified for existence and read access on save.",
                  )}
            </small>
          </>
        )}
        {hasRoot && (
          <fieldset className={cx("workspace-pr-config")}>
            <legend>{t("Git 仓库与 PR 交付", "Git Repository & PR Delivery")}</legend>
            <div className={cx("directory-location")}>
              <label>
                {t("远程仓库地址（可选）", "Remote repository URL (optional)")}
                <input
                  disabled={saving || browsing}
                  value={value.repo_url ?? ""}
                  maxLength={2048}
                  spellCheck={false}
                  autoComplete="off"
                  placeholder={t(
                    "例如：https://github.com/org/repo.git（留空为纯本地项目）",
                    "e.g. https://github.com/org/repo.git (empty = pure local mode)",
                  )}
                  onChange={(event) => {
                    repoTouched.current = true;
                    setError("");
                    setValue({ ...value, repo_url: event.target.value });
                  }}
                />
              </label>
              <button
                type="button"
                disabled={saving || browsing || probingGit}
                onClick={() => {
                  repoTouched.current = false;
                  branchTouched.current = false;
                  void probeGit(value.root, true);
                }}
              >
                {probingGit
                  ? t("探测中…", "Detecting…")
                  : t("自动探测", "Detect Git")}
              </button>
            </div>
            <small>
              {hasRepoURL
                ? t(
                    "已配置远程仓库：任务将启用惰性单任务分支、隐藏快照 QA 闭环与结构化 PR 交付，互不污染主工作区。",
                    "Remote repo configured: tasks use lazy task branches, hidden snapshot QA loops, and structured PR delivery without touching your main working tree.",
                  )
                : gitInfo && !gitInfo.is_git
                  ? t(
                      "当前目录不是 Git 仓库，将按纯本地项目模式运行。",
                      "This folder is not a Git repository; pure local mode will be used.",
                    )
                  : t(
                      "清空或留空则视为纯本地项目，沿用隔离工作区与验收自动应用/本地提交模式。",
                      "Leave empty to treat as a pure local project using isolated worktree apply/local-commit delivery.",
                    )}
            </small>

            {hasRepoURL && (
              <div className={cx("workspace-pr-fields")}>
                <div className={cx("settings-fields")}>
                  <label>
                    {t("目标基线分支", "Base branch")}
                    <input
                      disabled={saving || browsing}
                      value={value.base_branch ?? ""}
                      maxLength={255}
                      spellCheck={false}
                      placeholder="main"
                      onChange={(event) => {
                        branchTouched.current = true;
                        setError("");
                        setValue({
                          ...value,
                          base_branch: event.target.value,
                        });
                      }}
                    />
                  </label>
                  <label>
                    {t("PR 平台提供者", "PR provider")}
                    <Select
                      aria-label={t("PR 平台提供者", "PR provider")}
                      disabled={saving || browsing}
                      value={value.pr_provider || "auto"}
                      onChange={(selected) => {
                        setError("");
                        setValue({ ...value, pr_provider: selected });
                      }}
                    >
                      <option value="auto">
                        {t("自动识别（按仓库域名）", "Auto-detect from URL")}
                      </option>
                      <option value="github">
                        {t("GitHub（本机 gh CLI）", "GitHub (local gh CLI)")}
                      </option>
                      <option value="gitlab">
                        {t("GitLab（git push -o / glab）", "GitLab (git push -o / glab)")}
                      </option>
                      <option value="git_only">
                        {t("通用 Git（仅推送并提取建 PR 链接）", "Generic Git (push + extract URL)")}
                      </option>
                      <option value="custom">
                        {t("自定义外部命令 Hook", "Custom command hook")}
                      </option>
                    </Select>
                  </label>
                </div>

                {value.pr_provider === "custom" && (
                  <label>
                    {t("自定义 PR Hook 命令", "Custom PR hook command")}
                    <input
                      disabled={saving || browsing}
                      value={value.pr_custom_command ?? ""}
                      maxLength={1000}
                      spellCheck={false}
                      placeholder={t(
                        "例如：/path/to/pr-hook.sh（接收 action 参数与 JSON stdin）",
                        "e.g. /path/to/pr-hook.sh (receives action arg + JSON stdin)",
                      )}
                      onChange={(event) => {
                        setError("");
                        setValue({
                          ...value,
                          pr_custom_command: event.target.value,
                        });
                      }}
                    />
                  </label>
                )}

                <div className={cx("settings-toggle-row")}>
                  <div className={cx("settings-toggle-copy")}>
                    <strong>
                      {t(
                        "按项目覆盖全局 PR 交付策略",
                        "Override global PR delivery policy",
                      )}
                    </strong>
                    <p>
                      {hasPROverride
                        ? t(
                            "当前项目使用下方自定义 PR 交付规则。",
                            "Using project-specific PR delivery rules below.",
                          )
                        : t(
                            "关闭时自动继承「设置 → 协作」中的全局 PR 默认策略。",
                            "When off, inherits global PR defaults from Settings → Collaboration.",
                          )}
                    </p>
                  </div>
                  <ToggleSwitch
                    checked={hasPROverride}
                    disabled={saving || browsing}
                    ariaLabel={t(
                      "按项目覆盖全局 PR 交付策略",
                      "Override global PR delivery policy",
                    )}
                    onChange={(checked) =>
                      setValue((prev) => ({
                        ...prev,
                        pr_delivery_override: checked
                          ? { ...inheritedPR }
                          : null,
                      }))
                    }
                  />
                </div>

                {hasPROverride && (
                  <div className={cx("workspace-pr-override")}>
                    <div className={cx("settings-toggle-row")}>
                      <div className={cx("settings-toggle-copy")}>
                        <strong>
                          {t(
                            "QA 通过后自动推送并创建 PR",
                            "Auto-push & create PR on QA pass",
                          )}
                        </strong>
                      </div>
                      <ToggleSwitch
                        checked={effectiveOverride.auto_push_on_qa_pass}
                        disabled={saving || browsing}
                        ariaLabel={t(
                          "项目覆盖：QA 通过后自动推送并创建 PR",
                          "Project override: auto-push PR on QA pass",
                        )}
                        onChange={(checked) =>
                          updatePROverride({ auto_push_on_qa_pass: checked })
                        }
                      />
                    </div>
                    <div className={cx("settings-toggle-row")}>
                      <div className={cx("settings-toggle-copy")}>
                        <strong>
                          {t(
                            "默认创建 Draft PR",
                            "Create Draft PR by default",
                          )}
                        </strong>
                      </div>
                      <ToggleSwitch
                        checked={effectiveOverride.pr_draft}
                        disabled={saving || browsing}
                        ariaLabel={t(
                          "项目覆盖：默认创建 Draft PR",
                          "Project override: create Draft PR by default",
                        )}
                        onChange={(checked) =>
                          updatePROverride({ pr_draft: checked })
                        }
                      />
                    </div>
                    <div className={cx("settings-fields")}>
                      <label>
                        {t("验收通过收尾动作", "Action on acceptance")}
                        <Select
                          aria-label={t(
                            "项目覆盖：验收通过收尾动作",
                            "Project override: action on acceptance",
                          )}
                          disabled={saving || browsing}
                          value={effectiveOverride.on_accept_action}
                          onChange={(selected) =>
                            updatePROverride({ on_accept_action: selected })
                          }
                        >
                          <option value="mark_complete_only">
                            {t("仅标记完成", "Mark complete only")}
                          </option>
                          <option value="merge_pr">
                            {t("验收并合并 PR", "Accept & merge PR")}
                          </option>
                        </Select>
                      </label>
                      <label>
                        {t("合并策略", "Merge strategy")}
                        <Select
                          aria-label={t(
                            "项目覆盖：合并策略",
                            "Project override: merge strategy",
                          )}
                          disabled={saving || browsing}
                          value={effectiveOverride.merge_strategy}
                          onChange={(selected) =>
                            updatePROverride({ merge_strategy: selected })
                          }
                        >
                          <option value="squash">
                            {t("Squash 合并", "Squash")}
                          </option>
                          <option value="merge">
                            {t("Merge 提交", "Merge commit")}
                          </option>
                          <option value="rebase">
                            {t("Rebase 合并", "Rebase")}
                          </option>
                        </Select>
                      </label>
                    </div>
                  </div>
                )}
              </div>
            )}
          </fieldset>
        )}
        {!!skills.length && (
          <fieldset className={cx("workspace-skills")}>
            <legend>{t("共享协作技能", "Shared collaboration skills")}</legend>
            {skills.map((skill) => (
              <label className={cx("check-label")} key={skill.id}>
                <input
                  type="checkbox"
                  checked={enabledSkills.includes(skill.id)}
                  onChange={(event) =>
                    setValue({
                      ...value,
                      skill_ids: event.target.checked
                        ? [...enabledSkills, skill.id]
                        : enabledSkills.filter((id) => id !== skill.id),
                    })
                  }
                />
                <span>
                  {skillLabel(skill.id)}
                  <small>{skill.description}</small>
                </span>
              </label>
            ))}
          </fieldset>
        )}
      </form>
      {error && (
        <p className={cx("error")} role="alert">
          {error}
        </p>
      )}
      <div className={cx("form-actions workspace-save-actions")}>
        <button type="button" onClick={close}>
          {t("取消", "Cancel")}
        </button>
        <button
          form="workspace-form"
          className={cx("primary")}
          disabled={saving || browsing}
        >
          {saving
            ? t("保存中…", "Saving…")
            : t("保存工作空间", "Save project")}
        </button>
      </div>
      {onDelete && (
        <section className={cx("danger-zone")}>
          <p className={cx("muted")}>
            {t(
              "删除后，此空间的成员关联、会话、来源和产物都会被永久移除。全局成员档案会保留。",
              "Deleting permanently removes this project's member links, conversations, sources, and deliverables. Global member profiles are kept.",
            )}
          </p>
          <button type="button" className={cx("danger")} onClick={onDelete}>
            {t("删除工作空间", "Delete project")}
          </button>
        </section>
      )}
    </Modal>
  );
}
