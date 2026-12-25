import { GemIcon, Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import shell from "../../styles/prism-shell.module.css";

export interface ToastItem {
  id: string;
  kind: "info" | "warn" | "ok" | "gem" | "cat";
  title: string;
  detail?: string;
  openDrawerOnClick?: boolean;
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
          item.kind === "gem"
            ? `${shell.toastCard} ${shell.toastCardGem}`
            : item.kind === "warn"
              ? `${shell.toastCard} ${shell.toastCardWarn}`
              : item.kind === "cat"
                ? `${shell.toastCard} ${shell.toastCardCat}`
                : shell.toastCard;
        return (
          <div
            key={item.id}
            className={cls}
            onClick={() => {
              onDismiss(item.id);
              if (item.openDrawerOnClick) {
                onOpenDrawer();
              }
            }}
          >
            {item.kind === "gem" && <GemIcon size={16} color="ruby" />}
            {item.kind === "cat" && (
              <span className={shell.toastIconCat}>
                <Icon name="heartFilled" size={14} />
              </span>
            )}
            {item.kind === "warn" && (
              <span className={shell.toastIconWarn}>
                <Icon name="shield" size={15} />
              </span>
            )}
            {item.kind === "ok" && (
              <span className={shell.toastIconOk}>
                <Icon name="check" size={15} />
              </span>
            )}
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
