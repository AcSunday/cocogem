import {
  useEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import type { Settings } from "../../api/client";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import ui from "../../styles/settings-overview.module.css";
import settingsStyles from "../../styles/settings.module.css";
import {
  executionModes,
  type ExecutionMode,
} from "../settings/useGlobalSettings";
import { ConversationGrants } from "./PermissionDecision";

export function PermissionSettings({
  selected,
  onExecutionMode,
  loading,
  error,
  onHistory,
}: {
  selected: ExecutionMode;
  onExecutionMode: (mode: ExecutionMode) => Promise<unknown>;
  loading?: boolean;
  error?: string;
  onHistory: () => void;
}) {
  useLanguage();
  const [pending, setPending] = useState<ExecutionMode | "">("");
  const [saveError, setSaveError] = useState("");
  const [saved, setSaved] = useState("");
  useEffect(() => {
    setPending("");
  }, [selected]);
  const choose = async (mode: ExecutionMode) => {
    if (pending || mode === selected) return;
    setPending(mode);
    setSaveError("");
    setSaved("");
    try {
      await onExecutionMode(mode);
      setSaved(
        mode === "full_access"
          ? t(
              "已切换为完全访问。新的执行将使用本机 CLI 完整能力。",
              "Switched to Full access. New runs will use native CLI capabilities.",
            )
          : t(
              "已切换为沙箱自主。访问项目外部时会请求确认。",
              "Switched to Sandboxed. Actions inside the workspace run without prompts.",
            ),
      );
    } catch (failure) {
      setSaveError(errorText(failure));
    } finally {
      setPending("");
    }
  };
  const radioRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const onRadioKeyDown = (
    event: ReactKeyboardEvent<HTMLButtonElement>,
    index: number,
  ) => {
    if (
      event.key !== "ArrowRight" &&
      event.key !== "ArrowDown" &&
      event.key !== "ArrowLeft" &&
      event.key !== "ArrowUp"
    ) {
      return;
    }
    event.preventDefault();
    const dir = event.key === "ArrowLeft" || event.key === "ArrowUp" ? -1 : 1;
    const nextIdx =
      (index + dir + executionModes.length) % executionModes.length;
    const nextOption = executionModes[nextIdx];
    radioRefs.current[nextIdx]?.focus();
    void choose(nextOption.value);
  };

  return (
    <section
      className={"cg-glass " + ui.panel}
      aria-labelledby="settings-permission"
    >
      <div className={ui.heading}>
        <h2 id="settings-permission">
          {t("执行权限", "Execution permissions")}
        </h2>
        <button
          className={ui.link}
          type="button"
          data-entry="permission"
          onClick={onHistory}
        >
          {t("授权记录", "Approvals")}
          <Icon name="chevronRight" size={14} />
        </button>
      </div>
      <div
        className={ui.options}
        role="radiogroup"
        aria-label={t("执行权限模式", "Execution permission mode")}
        aria-describedby="mode-effect"
        aria-busy={!!pending || loading}
      >
        {executionModes.map((option, index) => {
          const checked = selected === option.value;
          return (
            <button
              key={option.value}
              ref={(node) => {
                radioRefs.current[index] = node;
              }}
              type="button"
              role="radio"
              aria-checked={checked}
              aria-description={option.description}
              title={option.summary + "\n" + modeEffect()}
              tabIndex={checked ? 0 : -1}
              disabled={!!pending || loading}
              data-danger={option.value === "full_access" || undefined}
              onClick={() => void choose(option.value)}
              onKeyDown={(event) => onRadioKeyDown(event, index)}
            >
              {checked && (
                <Icon
                  name={option.value === "full_access" ? "unlock" : "shield"}
                  size={16}
                />
              )}
              {option.label}
            </button>
          );
        })}
      </div>
      <span id="mode-effect" className={ui.srOnly}>
        {modeEffect()}
      </span>
      {(saveError || error) && <span role="alert">{saveError || error}</span>}
      {saved && !saveError && (
        <span className={ui.srOnly} role="status">
          {saved}
        </span>
      )}
    </section>
  );
}

function modeEffect() {
  return t(
    "切换模式后，本会话已保存的持续授权会失效，任务与历史不受影响。",
    "Switching modes expires saved session-wide approvals. Tasks and history are unaffected.",
  );
}

export function ApprovalHistory({
  settings,
  threadID,
  threadTitle,
}: {
  settings?: Settings;
  threadID?: string;
  threadTitle?: string;
}) {
  useLanguage();
  return (
    <section
      className={settingsStyles["settings-section"]}
      aria-labelledby="permission-grants"
    >
      <h3 id="permission-grants">
        {t("会话持续授权", "Session-wide approvals")}
      </h3>
      <p>
        {t(
          "当前会话中点选「本会话持续允许」的操作会列在这里，撤销后立即生效。",
          "Operations approved with “Allow for this conversation” appear here; revoking takes effect immediately.",
        )}
      </p>
      <p>{modeEffect()}</p>
      <ConversationGrants
        threadID={threadID ?? ""}
        settings={settings}
        threadTitle={threadTitle}
      />
    </section>
  );
}
