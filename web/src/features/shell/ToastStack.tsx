import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import shell from "../../styles/prism-shell.module.css";

export interface ToastItem {
  id: string;
  kind: "info" | "warn" | "ok" | "gem" | "cat";
  title: string;
  detail?: string;
}

export function ToastStack({
  toasts,
  notifOpen,
  onDismiss,
  onOpenDrawer,
}: {
  toasts: ToastItem[];
  notifOpen: boolean;
  onDismiss: (id: string) => void;
  onOpenDrawer: () => void;
}) {
  useLanguage();
  if (toasts.length === 0 || notifOpen) return null;

  return (
    <div
      className={shell.toastStack}
      aria-live="polite"
      data-testid="toast-stack"
    >
      {toasts.map((item) => {
        const cls =
          item.kind === "gem" || item.kind === "ok"
            ? `${shell.toastCard} ${shell.toastCardGem}`
            : item.kind === "warn"
              ? `${shell.toastCard} ${shell.toastCardWarn}`
              : item.kind === "cat"
                ? `${shell.toastCard} ${shell.toastCardCat}`
                : shell.toastCard;
        const icon =
          item.kind === "warn"
            ? "tools"
            : item.kind === "cat"
              ? "heart"
              : item.kind === "gem"
                ? "sparkles"
                : item.kind === "ok"
                  ? "check"
                  : "bell";
        return (
          <div
            key={item.id}
            className={cls}
            onClick={() => {
              onDismiss(item.id);
              onOpenDrawer();
            }}
          >
            <Icon name={icon} size={14} />
            <div style={{ flex: 1, minWidth: 0 }}>
              <div style={{ fontSize: 12.5, fontWeight: 600 }}>{item.title}</div>
              {item.detail && (
                <div
                  style={{
                    fontSize: 11.5,
                    color: "var(--ink-secondary)",
                    marginTop: 2,
                    overflowWrap: "anywhere",
                  }}
                >
                  {item.detail}
                </div>
              )}
            </div>
            <button
              type="button"
              className={shell.toastCloseBtn}
              aria-label={t("关闭通知", "Dismiss notification")}
              onClick={(e) => {
                e.stopPropagation();
                onDismiss(item.id);
              }}
            >
              <Icon name="close" size={13} />
            </button>
          </div>
        );
      })}
    </div>
  );
}
