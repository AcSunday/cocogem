import type { Agent, ToolPermissionRequest } from "../../api/client";
import { isEnglish, t, useLanguage } from "../../lib/i18n";
import type { PermissionPrompt } from "../../lib/toolActivity";
import {
  PermissionDecision,
  type PermissionDecisionKind,
  type PermissionGrantScope,
} from "./PermissionDecision";
import styles from "../../styles/permission-decision.module.css";
import {
  useLayoutEffect,
  useRef,
  type MouseEvent,
  type PointerEvent,
  type ReactNode,
} from "react";
import { Avatar } from "../../components/ui/Avatar";
import { Icon } from "../../components/ui/Icon";

const toolLabelsZh: Record<string, string> = {
  read_file: "读取文件",
  write_file: "写入文件",
  patch_file: "修改文件",
  list_files: "列出目录",
  search_content: "搜索内容",
  run_command: "执行命令",
  run_test: "运行测试",
  fetch_url: "读取网页",
  web_search: "联网搜索",
  request_tool_access: "申请工具权限",
  external_publish: "外部发布",
};

const toolLabelsEn: Record<string, string> = {
  read_file: "Read file",
  write_file: "Write file",
  patch_file: "Modify file",
  list_files: "List directory",
  search_content: "Search content",
  run_command: "Run command",
  run_test: "Run tests",
  fetch_url: "Fetch web page",
  web_search: "Web search",
  request_tool_access: "Request tool access",
  external_publish: "External publish",
};

/** A stable short label; the exact operation comes from `operation_summary`. */
function operationLabel(toolName: string) {
  const dict = isEnglish() ? toolLabelsEn : toolLabelsZh;
  return dict[toolName] ?? toolName;
}

export function permissionPrompt(
  request: ToolPermissionRequest,
): PermissionPrompt {
  return {
    requestID: request.id,
    activityKey: request.tool_call_id,
    toolCallID: request.tool_call_id,
    memberID: request.member_id,
    memberName: request.member_name ?? "",
    toolName: request.tool_name,
    label: operationLabel(request.tool_name),
    target: request.operation_summary?.trim() ?? "",
    scope: request.normalized_resource_scope,
    reason: request.reason,
  };
}

function PermissionSheet({
  trigger,
  onDismiss,
  children,
}: {
  trigger: HTMLButtonElement;
  onDismiss: () => void;
  children: ReactNode;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const backdropPress = useRef(false);
  const drag = useRef<{ pointerID: number; startY: number; startedAt: number }>(
    null,
  );

  useLayoutEffect(() => {
    const sheet = dialog.current;
    const previous = document.activeElement;
    sheet?.showModal();
    heading.current?.focus({ preventScroll: true });
    return () => {
      sheet?.close();
      const focused = document.activeElement;
      if (
        trigger.isConnected &&
        (focused === previous ||
          focused === document.body ||
          sheet?.contains(focused))
      ) {
        trigger.focus({ preventScroll: true });
      }
    };
  }, [trigger]);

  function endDrag(event: PointerEvent<HTMLDivElement>, canceled: boolean) {
    if (drag.current?.pointerID !== event.pointerId) return;
    const distance = event.clientY - drag.current.startY;
    const elapsed = Math.max(1, event.timeStamp - drag.current.startedAt);
    drag.current = null;
    dialog.current?.removeAttribute("data-dragging");
    dialog.current?.style.removeProperty("--permission-sheet-drag");
    if (
      !canceled &&
      (distance >= 80 || (distance > 32 && distance / elapsed > 0.55))
    ) {
      onDismiss();
    }
  }

  return (
    <dialog
      ref={dialog}
      className={styles.sheet}
      aria-label={t("待处理授权", "Pending approvals")}
      onCancel={(event) => {
        event.preventDefault();
        onDismiss();
      }}
      onPointerDown={(event) => {
        backdropPress.current = event.target === event.currentTarget;
      }}
      onClick={(event) => {
        if (backdropPress.current && event.target === event.currentTarget)
          onDismiss();
        backdropPress.current = false;
      }}
    >
      <div className={styles.sheetInner}>
        <div
          className={styles.grabber}
          aria-hidden="true"
          data-testid="permission-sheet-grabber"
          onPointerDown={(event) => {
            if (!event.isPrimary || event.button !== 0) return;
            drag.current = {
              pointerID: event.pointerId,
              startY: event.clientY,
              startedAt: event.timeStamp,
            };
            event.currentTarget.setPointerCapture(event.pointerId);
            dialog.current?.setAttribute("data-dragging", "");
          }}
          onPointerMove={(event) => {
            if (drag.current?.pointerID !== event.pointerId) return;
            const distance = Math.max(0, event.clientY - drag.current.startY);
            dialog.current?.style.setProperty(
              "--permission-sheet-drag",
              `${distance}px`,
            );
          }}
          onPointerUp={(event) => endDrag(event, false)}
          onPointerCancel={(event) => endDrag(event, true)}
          onLostPointerCapture={(event) => endDrag(event, true)}
        />
        <h2 ref={heading} tabIndex={-1} className={styles.srOnly}>
          {t("待处理授权", "Pending approvals")}
        </h2>
        {children}
      </div>
    </dialog>
  );
}

export function PermissionQueue({
  items,
  current,
  deferred = false,
  reviewTrigger,
  reviewRequested = false,
  phone = false,
  agents = [],
  onDecide,
  onDismiss,
  onReview,
}: {
  items: ToolPermissionRequest[];
  current: ToolPermissionRequest;
  deferred?: boolean;
  reviewTrigger?: HTMLButtonElement | null;
  reviewRequested?: boolean;
  phone?: boolean;
  agents?: Agent[];
  onDecide: (
    requestID: string,
    decision: PermissionDecisionKind,
    grantScope?: PermissionGrantScope,
  ) => Promise<void>;
  onDismiss: () => void;
  onReview: (id: string, trigger: HTMLButtonElement) => void;
}) {
  useLanguage();
  const heading = useRef<HTMLHeadingElement>(null);
  const barAction = useRef<HTMLButtonElement>(null);
  const focusOnCollapse = useRef(false);
  const isDeferred = !phone && deferred;

  // Reuse the phone bar as the sheet trigger so Escape restores focus to
  // the still-mounted Review button after the notification drawer closes.
  useLayoutEffect(() => {
    if (phone && reviewRequested && barAction.current)
      onReview(current.id, barAction.current);
  }, [current.id, phone, reviewRequested, onReview]);

  useLayoutEffect(() => {
    if (phone) return;
    if (isDeferred && focusOnCollapse.current) {
      barAction.current?.focus({ preventScroll: true });
    } else if ((reviewTrigger || reviewRequested) && heading.current) {
      heading.current.scrollIntoView?.({ block: "nearest" });
      heading.current.focus({ preventScroll: true });
    }
    focusOnCollapse.current = false;
  }, [current.id, isDeferred, phone, reviewTrigger, reviewRequested]);

  const position = items.findIndex((item) => item.id === current.id) + 1;
  const member = agents.find((agent) => agent.id === current.member_id);
  const memberName = current.member_name || member?.display_name || "";
  const prompt = permissionPrompt(current);
  prompt.memberName = memberName;
  const reopen = (event: MouseEvent<HTMLButtonElement>) =>
    onReview(current.id, event.currentTarget);
  const queueHeader = (
    <div className={styles.queueHead}>
      <span className={styles.queueTag}>
        <Icon name="shield" size={13} />
        {phone
          ? t("等待授权", "Awaiting approval")
          : t("待你拍板 · 高风险门禁", "Needs you · Security gate")}
      </span>
      <span className={styles.srOnly}>
        {t("等待授权", "Awaiting approval")}
      </span>
      {items.length > 1 && (
        <button
          type="button"
          className={styles.quiet}
          aria-label={t("下一项授权", "Next approval")}
          title={t("下一项授权", "Next approval")}
          onClick={(event) =>
            onReview(
              items[position % items.length].id,
              phone && reviewTrigger ? reviewTrigger : event.currentTarget,
            )
          }
        >
          <span aria-live="polite" className="tabular">
            {position}/{items.length}
          </span>
          <Icon name="chevronRight" size={14} />
        </button>
      )}
      <span className={styles.queueSpacer} />
      <span
        className={`cg-pulse-dot live ${styles.queuePulse}`}
        aria-hidden="true"
      />
      <button
        type="button"
        className={styles.quiet}
        title={t("请求保持待处理", "The request remains pending")}
        onClick={(event) => {
          focusOnCollapse.current =
            document.activeElement === event.currentTarget;
          onDismiss();
        }}
      >
        {t("稍后处理", "Decide later")}
      </button>
    </div>
  );
  const details = (
    <PermissionDecision
      key={current.id}
      prompt={prompt}
      request={current}
      sheet={phone}
      headerExtra={queueHeader}
      leading={
        <Avatar
          name={memberName}
          avatar={member?.avatar}
          executor={current.adapter || member?.executor}
        />
      }
      onDecide={(decision, grantScope) =>
        grantScope
          ? onDecide(current.id, decision, grantScope)
          : onDecide(current.id, decision)
      }
    />
  );

  if (phone) {
    return (
      <>
        <section
          className={styles.phoneBar}
          aria-label={t("需要你授权", "Approval needed")}
        >
          <span className={styles.phoneBarIcon}>
            <Icon name="hand" size={18} />
          </span>
          <div className={styles.phoneBarText}>
            <strong>{t("需要你授权", "Approval needed")}</strong>
            <span>
              {[
                memberName,
                prompt.label,
                items.length > 1
                  ? t(`还有 ${items.length - 1} 项`, `${items.length - 1} more`)
                  : "",
              ]
                .filter(Boolean)
                .join(" · ")}
            </span>
          </div>
          <button
            ref={barAction}
            type="button"
            className={styles.primary}
            onClick={reopen}
          >
            {t("处理", "Review")}
          </button>
        </section>
        {reviewTrigger && (
          <PermissionSheet trigger={reviewTrigger} onDismiss={onDismiss}>
            {details}
          </PermissionSheet>
        )}
      </>
    );
  }

  if (isDeferred) {
    return (
      <div className={styles.queueBar}>
        <span>
          {t(
            `${items.length} 个操作等待授权，已折叠但未决定。`,
            `${items.length} action(s) awaiting approval (collapsed, not yet decided).`,
          )}
        </span>
        <button
          type="button"
          ref={barAction}
          className={styles.link}
          onClick={reopen}
        >
          {t("重新打开", "Reopen")}
        </button>
      </div>
    );
  }

  return (
    <section
      className={styles.queue}
      aria-label={t("待处理授权", "Pending approvals")}
    >
      <h2 ref={heading} tabIndex={-1} className={styles.srOnly}>
        {t("待处理授权", "Pending approvals")}
      </h2>
      {details}
    </section>
  );
}
