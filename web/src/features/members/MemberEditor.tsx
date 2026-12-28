import {
  useEffect,
  useId,
  useState,
  type CSSProperties,
  type ReactNode,
} from "react";
import { getModelOptions, verifyExecutorModel } from "../../api/client";
import type { Agent, System, WorkspaceMember } from "../../api/client";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import members from "../../styles/member-editor.module.css";
import settings from "../../styles/settings.module.css";

const cx = scoped(
  base,
  controls,
  layout,
  conversation,
  panels,
  members,
  settings,
);
import { errorText } from "../../lib/presentation";
import { t } from "../../lib/i18n";
import { CAT_PRESETS, usedCatAvatarOwners } from "../../lib/cats";
import { Avatar, memberImage } from "../../components/ui/Avatar";
import { CatPortrait } from "../studio/CatSprite";
import { InfoTip } from "../../components/ui/InfoTip";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";
import { WorkspaceMembershipForm } from "./WorkspaceMembershipForm";

const executors = ["claude", "codex", "agy", "pi", "opencode"] as const;
const cliAccents: Record<string, string> = {
  claude: "var(--prism-coral)",
  codex: "var(--prism-jade)",
  agy: "var(--prism-sapphire)",
  pi: "var(--prism-violet)",
  opencode: "var(--prism-amber)",
};
/** Empty keeps the CLI's own default; only these explicit levels are forwarded. */
const thinkingLevels: Record<string, string[]> = {
  claude: ["low", "medium", "high", "xhigh", "max"],
  codex: ["low", "medium", "high", "xhigh", "ultra", "max"],
  agy: ["low", "medium", "high", "xhigh", "max"],
  pi: ["low", "medium", "high", "xhigh", "max"],
};
const minContextTokens = 1024;
const avatarMaxBytes = 512 * 1024;
const avatarMaxDimension = 2048;
const handlePattern = /^[a-z][a-z0-9-]{1,31}$/;
const names = (value: string) =>
  value
    .split(/[,，]/)
    .map((item) => item.trim())
    .filter(Boolean);

const editable = (agent: Agent): Agent =>
  agent.executor && (executors as readonly string[]).includes(agent.executor)
    ? agent
    : { ...agent, executor: "", model: "default", thinking_level: "" };

/** Reads PNG or JPEG dimensions from the encoded header; null rejects the file. */
function avatarPixelSize(
  uri: string,
): { width: number; height: number } | null {
  const base64 = uri.replace(/^data:image\/(?:png|jpeg);base64,/i, "");
  let bytes: Uint8Array;
  try {
    bytes = Uint8Array.from(atob(base64), (char) => char.charCodeAt(0));
  } catch {
    return null;
  }
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const png = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
  if (bytes.length >= 24 && png.every((byte, index) => bytes[index] === byte)) {
    const width = view.getUint32(16);
    const height = view.getUint32(20);
    return width && height ? { width, height } : null;
  }
  if (bytes.length >= 4 && bytes[0] === 0xff && bytes[1] === 0xd8) {
    let at = 2;
    while (at + 9 < bytes.length) {
      if (bytes[at] !== 0xff) {
        at++;
        continue;
      }
      const marker = bytes[at + 1];
      if (marker === 0xff) {
        at++;
        continue;
      }
      if (
        marker === 0xd8 ||
        marker === 0xd9 ||
        marker === 0x01 ||
        (marker >= 0xd0 && marker <= 0xd7)
      ) {
        at += 2;
        continue;
      }
      const length = (bytes[at + 2] << 8) | bytes[at + 3];
      if (length < 2) return null;
      const startOfFrame =
        (marker >= 0xc0 && marker <= 0xc3) ||
        (marker >= 0xc5 && marker <= 0xc7) ||
        (marker >= 0xc9 && marker <= 0xcb) ||
        (marker >= 0xcd && marker <= 0xcf);
      if (startOfFrame) {
        const height = (bytes[at + 5] << 8) | bytes[at + 6];
        const width = (bytes[at + 7] << 8) | bytes[at + 8];
        return width && height ? { width, height } : null;
      }
      at += 2 + length;
    }
  }
  return null;
}

export function MemberEditor({
  agent: initialAgent,
  existingProfiles,
  system,
  catalog,
  global,
  membership,
  saveMembership,
  unlink,
  save,
  onSaved,
  actions,
  coordinator,
}: {
  agent: Agent;
  existingProfiles: Agent[];
  system: System;
  catalog?: Agent[];
  global?: boolean;
  membership?: WorkspaceMember;
  saveMembership?: (
    agent: Agent,
    member: WorkspaceMember | undefined,
    value: { enabled: boolean },
  ) => Promise<void>;
  unlink?: (member: WorkspaceMember) => Promise<void>;
  save: (value: Agent) => Promise<Agent>;
  onSaved: (agent: Agent) => void;
  actions?: (busy: boolean) => ReactNode;
  coordinator?: { id?: string; set: (id: string) => Promise<unknown> };
}) {
  const uid = useId();
  const field = (name: string) => `${uid}-${name}`;
  const [value, setValue] = useState<Agent>(() => editable(initialAgent));
  const [aliases, setAliases] = useState(
    (initialAgent.aliases ?? []).join(","),
  );
  const [capabilities, setCapabilities] = useState(
    (initialAgent.capabilities ?? []).join(","),
  );
  const [contextSize, setContextSize] = useState(() =>
    initialAgent.context_size ? String(initialAgent.context_size) : "",
  );
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const [avatarError, setAvatarError] = useState("");
  const [verifying, setVerifying] = useState(false);
  const [verifiedKey, setVerifiedKey] = useState("");
  const [verifyState, setVerifyState] = useState<{
    key: string;
    error: string;
  } | null>(null);
  const [variantState, setVariantState] = useState<{
    key: string;
    levels: string[];
    error: string;
    loading: boolean;
  }>({ key: "", levels: [], error: "", loading: false });
  const modelKey = value.model.trim() || "default";
  useEffect(() => {
    if (value.executor !== "opencode") return;
    let active = true;
    const timer = setTimeout(() => {
      setVariantState({ key: modelKey, levels: [], error: "", loading: true });
      void getModelOptions("opencode", modelKey)
        .then((options) => {
          if (active)
            setVariantState({
              key: modelKey,
              levels: options.thinking_levels,
              error: "",
              loading: false,
            });
        })
        .catch((failure) => {
          if (active)
            setVariantState({
              key: modelKey,
              levels: [],
              error: errorText(failure),
              loading: false,
            });
        });
    }, 250);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [value.executor, modelKey]);
  const openCode = value.executor === "opencode";
  const variantCurrent = variantState.key === modelKey;
  const levels = openCode
    ? variantCurrent
      ? variantState.levels
      : []
    : (thinkingLevels[value.executor ?? ""] ?? []);
  const variantLoading = openCode && (!variantCurrent || variantState.loading);
  const variantError = openCode && variantCurrent ? variantState.error : "";
  const levelValid =
    !openCode ||
    !value.thinking_level ||
    (!variantLoading && !variantError && levels.includes(value.thinking_level));
  const model = value.model.trim() || "default";
  const executorInfo = system.executors?.find(
    (item) => item.id === value.executor,
  );
  const contextText = contextSize.trim();
  const contextNumber = contextText ? Number(contextText) : 0;
  const contextValid =
    !contextText ||
    (Number.isInteger(contextNumber) && contextNumber >= minContextTokens);
  const verifyKey = [
    value.executor,
    model,
    contextText ? String(contextNumber) : "",
    value.thinking_level ?? "",
  ].join("|");
  const verified = verifiedKey === verifyKey;
  const verifyError = verifyState?.key === verifyKey ? verifyState.error : "";
  const update = (next: Partial<Agent>) => {
    setSaved(false);
    setError("");
    setValue((current) => ({ ...current, ...next }));
  };
  const uploadAvatar = (file: File | undefined) => {
    setAvatarError("");
    if (!file) return;
    if (file.type !== "image/png" && file.type !== "image/jpeg") {
      setAvatarError(
        t(
          "仅支持 PNG 或 JPEG 图片。",
          "Only PNG or JPEG images are supported.",
        ),
      );
      return;
    }
    if (file.size > avatarMaxBytes) {
      setAvatarError(
        t("头像不能超过 512 KiB。", "Avatar cannot exceed 512 KiB."),
      );
      return;
    }
    const reader = new FileReader();
    reader.onerror = () =>
      setAvatarError(
        t(
          "读取头像失败，请重试。",
          "Failed to read avatar image; please try again.",
        ),
      );
    reader.onload = () => {
      const uri = typeof reader.result === "string" ? reader.result : "";
      const size = memberImage(uri) ? avatarPixelSize(uri) : null;
      if (!size) {
        setAvatarError(
          t(
            "头像文件不是有效的 PNG 或 JPEG 图片。",
            "The selected file is not a valid PNG or JPEG image.",
          ),
        );
        return;
      }
      if (size.width > avatarMaxDimension || size.height > avatarMaxDimension) {
        setAvatarError(
          t(
            "头像尺寸不能超过 2048×2048 像素。",
            "Avatar dimensions cannot exceed 2048×2048 pixels.",
          ),
        );
        return;
      }
      update({ avatar: uri });
    };
    reader.readAsDataURL(file);
  };
  const verify = () => {
    if (!value.executor || verifying) return;
    if (!contextValid) {
      setVerifyState({
        key: verifyKey,
        error: t(
          "上下文预算必须是不小于 1024 的整数（tokens），或留空跟随执行 CLI 默认。",
          "Context budget must be an integer >= 1024 tokens, or left blank to use the CLI default.",
        ),
      });
      return;
    }
    if (!levelValid) {
      setVerifyState({
        key: verifyKey,
        error: t(
          "当前模型不支持此思考级别，请重新选择。",
          "The current model does not support this thinking level; please choose another.",
        ),
      });
      return;
    }
    setVerifying(true);
    setVerifyState(null);
    void verifyExecutorModel({
      executor: value.executor,
      model,
      ...(contextText ? { context_size: contextNumber } : {}),
      ...(value.thinking_level ? { thinking_level: value.thinking_level } : {}),
    })
      .then(() => setVerifiedKey(verifyKey))
      .catch((failure) =>
        setVerifyState({ key: verifyKey, error: errorText(failure) }),
      )
      .finally(() => setVerifying(false));
  };
  const submit = () => {
    setError("");
    if (!value.display_name.trim()) {
      setError(t("请填写显示名。", "Please enter a display name."));
      return;
    }
    if (!handlePattern.test(value.handle)) {
      setError(
        t(
          "Handle 需以小写字母开头，只能包含小写字母、数字或连字符，长度为 2–32。",
          "Handle must start with a lowercase letter, contain only lowercase letters, numbers, or hyphens, and be 2–32 characters long.",
        ),
      );
      return;
    }
    if (!value.executor) {
      setError(t("请选择执行 CLI。", "Please select a local CLI."));
      return;
    }
    if (!contextValid) {
      setError(
        t(
          "上下文预算必须是不小于 1024 的整数（tokens），或留空跟随执行 CLI 默认。",
          "Context budget must be an integer >= 1024 tokens, or left blank to use the CLI default.",
        ),
      );
      return;
    }
    if (!levelValid) {
      setError(
        t(
          "当前模型不支持此思考级别，请重新选择。",
          "The current model does not support this thinking level; please choose another.",
        ),
      );
      return;
    }
    setSaving(true);
    void save({
      ...value,
      model,
      aliases: names(aliases),
      ...(catalog ? { capabilities: names(capabilities) } : {}),
      context_size: contextText ? contextNumber : undefined,
      thinking_level: value.thinking_level || undefined,
    })
      .then((savedAgent) => {
        setValue(savedAgent);
        setSaved(true);
        if (savedAgent.id) onSaved(savedAgent);
      })
      .catch((failure) => setError(errorText(failure)))
      .finally(() => setSaving(false));
  };
  const membershipActions =
    !global && catalog && value.id && saveMembership && unlink
      ? { saveMembership, unlink }
      : undefined;
  return (
    <>
      <form
        className={cx("member-editor")}
        onSubmit={(event) => {
          event.preventDefault();
          submit();
        }}
      >
        <section className={cx("member-section")}>
          <div className={cx("profileHeader")}>
            <div>
              <h3>{t("成员档案", "Member profile")}</h3>
              {catalog && (
                <p className={cx("member-note")}>
                  {t(
                    "档案跨工作空间共享，各空间可单独控制启用。",
                    "Shared across projects. Enable separately in each project.",
                  )}
                </p>
              )}
            </div>
            <span className={cx("avatar-preview")}>
              <Avatar
                name={value.display_name || t("新成员", "New member")}
                avatar={value.avatar}
                size={46}
                transparent={value.avatar?.startsWith("cat:")}
                showBadge={false}
              />
            </span>
          </div>
          <div className={cx("identity")}>
            <div>
              <label htmlFor={field("name")}>
                {t("显示名", "Display name")}
              </label>
              <input
                id={field("name")}
                required
                value={value.display_name}
                onChange={(event) =>
                  update({ display_name: event.target.value })
                }
              />
            </div>
            <div>
              <label htmlFor={field("handle")}>Handle</label>
              <input
                id={field("handle")}
                required
                pattern="[a-z][a-z0-9-]{1,31}"
                placeholder={t(
                  "小写字母、数字或连字符，用于 @ 提及",
                  "Lowercase letters, numbers, or hyphens for @mentions",
                )}
                title={t(
                  "以小写字母开头，只能包含小写字母、数字或连字符，长度为 2–32。",
                  "Start with a lowercase letter; use only lowercase letters, numbers, or hyphens (2–32 characters).",
                )}
                value={value.handle}
                onChange={(event) => update({ handle: event.target.value })}
              />
            </div>
          </div>
          <span className={cx("field-label")}>
            {t("执行 CLI", "Execution CLI")}
          </span>
          <div
            className={cx("cli-pill-strip")}
            role="group"
            aria-label={t("执行 CLI", "Execution CLI")}
          >
            {executors.map((id) => {
              const info = system.executors?.find((item) => item.id === id);
              const readiness = !info?.installed
                ? "missing"
                : info.supported === false
                  ? "unsupported"
                  : "ready";
              const statusLabel = !info?.installed
                ? t("未检测", "Not detected")
                : info.supported === false
                  ? t("不支持", "Unsupported")
                  : t("就绪", "Ready");
              const selected = value.executor === id;
              return (
                <button
                  key={id}
                  type="button"
                  className={cx("cli-pill")}
                  aria-pressed={selected}
                  data-readiness={readiness}
                  style={
                    {
                      "--cli-accent": cliAccents[id] ?? "var(--prism-jade)",
                    } as CSSProperties
                  }
                  title={`${id} · ${statusLabel}`}
                  onClick={() => {
                    if (selected) return;
                    update({
                      executor: id,
                      model: "default",
                      thinking_level: "",
                    });
                  }}
                >
                  <span className={cx("cli-pill-dot")} aria-hidden="true" />
                  <span className={cx("cli-pill-name")}>{id}</span>
                  <span
                    className={cx(
                      "cli-pill-badge",
                      `cli-pill-badge-${readiness}`,
                    )}
                    aria-hidden="true"
                  >
                    {statusLabel}
                  </span>
                </button>
              );
            })}
          </div>
          {!value.executor && (
            <p role="status" className={cx("member-note")}>
              {t(
                "此成员尚未绑定本机 CLI。请选择执行 CLI；原 API 模型配置不会自动沿用。",
                "This member is not bound to a local CLI yet. Please select an execution CLI.",
              )}
            </p>
          )}
          {executorInfo?.reason && (
            <p role="status" className={cx("member-note")}>
              {executorInfo.supported === false
                ? t("此 CLI 当前不可执行：", "This CLI cannot be run: ")
                : t("说明：", "Note: ")}
              {executorInfo.reason}
            </p>
          )}
          {coordinator && value.id && (
            <CoordinatorSwitch
              selected={coordinator.id === value.id}
              disabled={
                saving ||
                ((value.disabled || initialAgent.disabled) &&
                  coordinator.id !== value.id)
              }
              onChange={(checked) => coordinator.set(checked ? value.id : "")}
            />
          )}
        </section>
        <section className={cx("member-section")}>
          <h3>{t("职责与称呼", "Role & aliases")}</h3>
          <div className={cx("identity")}>
            <div>
              {" "}
              <label htmlFor={field("aliases")}>
                {t("别名（用逗号分隔）", "Aliases (comma-separated)")}
              </label>
              <input
                id={field("aliases")}
                value={aliases}
                onChange={(event) => {
                  setSaved(false);
                  setAliases(event.target.value);
                }}
              />
            </div>
            {catalog && (
              <div>
                <label htmlFor={field("capabilities")}>
                  {t(
                    "能力标签（用逗号分隔）",
                    "Capability tags (comma-separated)",
                  )}
                </label>
                <input
                  id={field("capabilities")}
                  value={capabilities}
                  onChange={(event) => {
                    setSaved(false);
                    setCapabilities(event.target.value);
                  }}
                />
              </div>
            )}
          </div>
          <label htmlFor={field("role")}>{t("职责", "Role description")}</label>
          <textarea
            id={field("role")}
            value={value.role_description}
            onChange={(event) =>
              update({ role_description: event.target.value })
            }
          />
        </section>
        <section className={cx("member-section")}>
          <h3 className={cx("heading-with-tip")}>
            {t("头像与猫猫形象", "Avatar & Cat Persona")}
            <InfoTip
              label={t(
                "查看头像与猫猫形象说明",
                "Avatar & cat persona details",
              )}
              content={t(
                "内置 10 只猫猫形象与猫猫研发室联动，每只仅可由一位成员使用；也可上传自定义 PNG/JPEG（最大 512 KiB、2048×2048 像素），留空显示名称首字。",
                "10 built-in pixel cats sync with Cat Studio (one member per cat). You may also upload a custom PNG/JPEG (up to 512 KiB, 2048×2048 px), or leave blank for initials.",
              )}
            />
          </h3>
          <div className={cx("cat-picker-wrap")}>
            <div
              className={cx("cat-picker")}
              role="group"
              aria-label={t("选择猫猫形象", "Choose a cat persona")}
            >
              {(() => {
                const usedBy = usedCatAvatarOwners(existingProfiles, value.id);
                return CAT_PRESETS.map((cat) => {
                  const owner = usedBy.get(cat.value);
                  const selected = value.avatar === cat.value;
                  const breedLabel = t(cat.zhName, cat.enName);
                  return (
                    <button
                      key={cat.id}
                      type="button"
                      className={cx("cat-option")}
                      aria-pressed={selected}
                      aria-label={
                        owner
                          ? t(
                              `${breedLabel}（已被 ${owner} 使用）`,
                              `${breedLabel} (used by ${owner})`,
                            )
                          : breedLabel
                      }
                      disabled={!!owner}
                      title={
                        owner
                          ? t(`已被 ${owner} 使用`, `Used by ${owner}`)
                          : `${breedLabel} · ${t(cat.zhTag, cat.enTag)}`
                      }
                      onClick={() => {
                        setAvatarError("");
                        update({ avatar: cat.value });
                      }}
                    >
                      <span className={cx("cat-option-portrait-wrap")}>
                        <span className={cx("cat-option-halo")} />
                        <span className={cx("cat-option-portrait")}>
                          <CatPortrait preset={cat} size={56} transparent />
                        </span>
                      </span>
                      <span className={cx("cat-option-name")}>
                        {breedLabel}
                      </span>
                      {owner ? (
                        <span className={cx("cat-option-taken")}>
                          {t("已占用", "Taken")} · {owner}
                        </span>
                      ) : (
                        <span className={cx("cat-option-meta")}>
                          {t(cat.zhTag, cat.enTag)}
                        </span>
                      )}
                    </button>
                  );
                });
              })()}
            </div>
          </div>
          <div className={cx("avatar-field")}>
            <div className={cx("avatar-controls")}>
              <div className={cx("avatar-actions")}>
                <label className={cx("avatar-upload")}>
                  {value.avatar
                    ? t("替换头像", "Replace avatar")
                    : t("上传头像", "Upload avatar")}
                  <input
                    className={cx("sr-only")}
                    type="file"
                    accept="image/png,image/jpeg"
                    aria-label={t("上传头像", "Upload avatar")}
                    onChange={(event) => {
                      uploadAvatar(event.target.files?.[0]);
                      event.target.value = "";
                    }}
                  />
                </label>
                {value.avatar && (
                  <button
                    type="button"
                    className={cx("avatar-remove")}
                    onClick={() => update({ avatar: "" })}
                  >
                    {t("移除头像", "Remove avatar")}
                  </button>
                )}
              </div>
              {avatarError && (
                <p role="alert" className={cx("error")}>
                  {avatarError}
                </p>
              )}
            </div>
          </div>
        </section>
        <section className={cx("member-section")}>
          <h3>{t("执行与模型", "CLI & model")}</h3>
          <label htmlFor={field("model")}>
            {t(
              "模型（留空使用 CLI 默认）",
              "Model (leave blank for CLI default)",
            )}
          </label>
          <div className={cx("verify-row")}>
            <input
              id={field("model")}
              value={value.model === "default" ? "" : value.model}
              placeholder={
                value.executor === "opencode"
                  ? t(
                      "provider/model 或 provider/model#variant",
                      "provider/model or provider/model#variant",
                    )
                  : t("CLI 默认模型", "CLI default model")
              }
              onChange={(event) =>
                update({
                  model: event.target.value || "default",
                  ...(openCode ? { thinking_level: "" } : {}),
                })
              }
            />
            <button
              type="button"
              className="cg-pill-btn"
              disabled={!value.executor || verifying}
              onClick={verify}
            >
              {verifying
                ? t("验证中…", "Verifying…")
                : t("验证模型连接", "Verify connection")}
            </button>
          </div>
          <div className={cx("field-label-tip")}>
            <label htmlFor={field("context")}>
              {t("上下文预算（tokens）", "Context budget (tokens)")}
            </label>
            <InfoTip
              label={t("查看上下文预算说明", "Context budget details")}
              content={t(
                "留空时由所选 CLI 按其默认上下文窗口处理；填写 token 数后，会按该值限制发给此成员的单次输入大小。",
                "Leave blank to use the CLI's default context window; enter a token count to cap the initial prompt size sent to this member.",
              )}
            />
          </div>
          <input
            id={field("context")}
            type="number"
            min={minContextTokens}
            step={1}
            inputMode="numeric"
            value={contextSize}
            placeholder={
              value.executor
                ? t(
                    `跟随 ${value.executor} 默认`,
                    `Follow ${value.executor} default`,
                  )
                : t("跟随执行 CLI 默认", "Follow CLI default")
            }
            onChange={(event) => {
              setSaved(false);
              setContextSize(event.target.value);
            }}
          />
          <span className={cx("field-label")}>
            {t(
              "思考等级（留空保持 CLI 默认）",
              "Thinking level (leave blank for CLI default)",
            )}
          </span>
          {(() => {
            const thinkingDisabled =
              !value.executor ||
              (!levels.length && !value.thinking_level) ||
              variantLoading;
            const currentThinking = value.thinking_level ?? "";
            return (
              <div
                className={cx("thinking-pill-strip")}
                role="group"
                aria-label={t(
                  "思考等级（留空保持 CLI 默认）",
                  "Thinking level (leave blank for CLI default)",
                )}
              >
                <button
                  type="button"
                  className={cx("thinking-pill")}
                  aria-pressed={currentThinking === ""}
                  disabled={thinkingDisabled}
                  onClick={() => update({ thinking_level: "" })}
                >
                  {t("默认", "Default")}
                </button>
                {openCode &&
                  value.thinking_level &&
                  !levels.includes(value.thinking_level) && (
                    <button
                      type="button"
                      className={cx("thinking-pill", "thinking-pill-warn")}
                      aria-pressed={true}
                      disabled={variantLoading}
                      onClick={() =>
                        update({ thinking_level: value.thinking_level })
                      }
                    >
                      <span>{value.thinking_level}</span>
                      <span
                        className={cx("thinking-pill-unverified")}
                        aria-hidden="true"
                      >
                        {t("待校验", "Unverified")}
                      </span>
                    </button>
                  )}
                {levels.map((level) => (
                  <button
                    key={level}
                    type="button"
                    className={cx("thinking-pill")}
                    aria-pressed={currentThinking === level}
                    disabled={thinkingDisabled}
                    onClick={() => update({ thinking_level: level })}
                  >
                    {level}
                  </button>
                ))}
              </div>
            );
          })()}
          {value.executor === "opencode" &&
            (variantLoading || variantError || !levels.length) && (
              <small>
                {variantLoading
                  ? t(
                      "正在读取当前模型支持的思考级别…",
                      "Loading supported thinking levels for this model…",
                    )
                  : variantError
                    ? t(
                        `无法读取思考级别：${variantError}`,
                        `Could not load thinking levels: ${variantError}`,
                      )
                    : t(
                        "当前模型未声明可选思考变体，沿用本机配置。",
                        "This model declares no thinking variants; using local configuration.",
                      )}
              </small>
            )}
          {verified && (
            <p role="status" className={cx("verify-ok")}>
              {t(
                "已验证当前执行 CLI、模型、上下文预算（tokens）和思考等级。",
                "Verified the current CLI, model, context budget, and thinking level.",
              )}
            </p>
          )}
          {verifyError && (
            <p role="alert" className={cx("error")}>
              {verifyError}
            </p>
          )}
        </section>
        <section className={cx("member-section")}>
          <h3>
            {catalog ? t("启用状态", "Status") : t("成员状态", "Member status")}
          </h3>
          <div className={cx("status-toggle-card")}>
            <div className={cx("status-toggle-copy")}>
              <strong>
                {catalog
                  ? t("在所有工作空间启用此成员", "Enable across all projects")
                  : t("启用此成员", "Enable this member")}
              </strong>
              <small>
                {!value.disabled
                  ? t(
                      "已启用 · 可在工作空间中参与会话与任务",
                      "Active · Available for conversations and tasks",
                    )
                  : t(
                      "已停用 · 所有工作空间均暂停执行",
                      "Disabled · Paused across all projects",
                    )}
              </small>
            </div>
            <ToggleSwitch
              checked={!value.disabled}
              ariaLabel={
                catalog
                  ? t(
                      "在所有工作空间启用此成员",
                      "Enable this member across all projects",
                    )
                  : t("启用此成员", "Enable this member")
              }
              onChange={(enabled) => update({ disabled: !enabled })}
            />
          </div>
        </section>
        {error && (
          <p className={cx("error")} role="alert">
            {error}
          </p>
        )}
        {saved && (
          <p role="status">
            {t(
              "已保存，可以继续编辑此成员。",
              "Saved. You can continue editing this member.",
            )}
          </p>
        )}
        <div className={cx("form-actions")}>
          {actions?.(saving)}
          <button
            type="submit"
            className="cg-pill-btn primary"
            disabled={saved || saving}
          >
            {saving ? t("保存中…", "Saving…") : t("保存成员", "Save member")}
          </button>
        </div>
      </form>
      {membershipActions && (
        <WorkspaceMembershipForm
          key={`${value.id}:${membership?.revision ?? 0}`}
          agent={value}
          membership={membership}
          save={(grant) =>
            membershipActions.saveMembership(value, membership, grant)
          }
          unlink={() =>
            membership
              ? membershipActions.unlink(membership)
              : Promise.resolve()
          }
        />
      )}
    </>
  );
}

function CoordinatorSwitch({
  selected,
  disabled,
  onChange,
}: {
  selected: boolean;
  disabled: boolean;
  onChange: (next: boolean) => Promise<unknown>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const label = t("默认协调者", "Default coordinator");
  return (
    <>
      <div className={cx("status-toggle-card")}>
        <div className={cx("status-toggle-copy")}>
          <strong>{label}</strong>
          <small>
            {t(
              "立即生效。没有 @ 指定成员时优先由它协调，无法参与时自动改用会话内可用成员。",
              "Applies immediately when nobody is @mentioned. Falls back to an available member if needed.",
            )}
          </small>
        </div>
        <ToggleSwitch
          ariaLabel={label}
          checked={selected}
          disabled={busy || disabled}
          onChange={(checked) => {
            setBusy(true);
            setError("");
            void onChange(checked)
              .catch((failure) => setError(errorText(failure)))
              .finally(() => setBusy(false));
          }}
        />
      </div>
      {error && (
        <p className={cx("error")} role="alert">
          {error}
        </p>
      )}
    </>
  );
}
