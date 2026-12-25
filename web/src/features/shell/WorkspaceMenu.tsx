import { useCallback, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { Workspace } from "../../api/client";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import shell from "../../styles/prism-shell.module.css";

const WORKSPACE_ACCENTS = [
  "var(--prism-jade)",
  "var(--prism-sapphire)",
  "var(--prism-coral)",
  "var(--prism-amber)",
  "var(--prism-violet)",
];

function accentFor(id: string): string {
  let hash = 0;
  for (let i = 0; i < id.length; i++) {
    hash = (hash * 31 + id.charCodeAt(i)) >>> 0;
  }
  return WORKSPACE_ACCENTS[hash % WORKSPACE_ACCENTS.length];
}

export function WorkspaceMenu({
  workspaces,
  activeWorkspace,
  onSelect,
  onCreate,
}: {
  workspaces: Workspace[];
  activeWorkspace: Workspace;
  onSelect: (id: string) => void;
  onCreate: () => void;
}) {
  useLanguage();
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const [pos, setPos] = useState<{
    left: number;
    top?: number;
    bottom?: number;
    maxHeight: number;
  }>({ left: 16, top: 100, maxHeight: 360 });

  const updatePosition = useCallback(() => {
    const el = triggerRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const menuW = Math.min(312, window.innerWidth - 24);
    const left = Math.min(
      Math.max(12, rect.left),
      window.innerWidth - menuW - 12,
    );
    const spaceBelow = window.innerHeight - rect.bottom - 16;
    const spaceAbove = rect.top - 16;
    const estimatedH = Math.min(300, workspaces.length * 50 + 96);
    if (spaceBelow < estimatedH && spaceAbove > spaceBelow) {
      setPos({
        left,
        bottom: window.innerHeight - rect.top + 8,
        maxHeight: Math.max(180, spaceAbove),
      });
    } else {
      setPos({
        left,
        top: rect.bottom + 8,
        maxHeight: Math.max(180, spaceBelow),
      });
    }
  }, [workspaces.length]);

  useLayoutEffect(() => {
    if (!open) return;
    updatePosition();
    const onResize = () => updatePosition();
    window.addEventListener("resize", onResize);
    window.addEventListener("scroll", onResize, true);
    return () => {
      window.removeEventListener("resize", onResize);
      window.removeEventListener("scroll", onResize, true);
    };
  }, [open, updatePosition]);

  const activeAccent = accentFor(activeWorkspace.id);

  return (
    <div style={{ position: "relative", display: "inline-flex" }}>
      <button
        ref={triggerRef}
        type="button"
        className={shell.wsPill}
        aria-expanded={open}
        aria-haspopup="menu"
        aria-label={t("选择工作空间", "Select workspace")}
        onClick={() => setOpen((v) => !v)}
      >
        <span
          className={shell.wsDot}
          style={{ background: activeAccent, color: activeAccent }}
        />
        <span className={shell.wsName}>{activeWorkspace.name}</span>
        <span
          style={{
            color: "var(--ink-muted)",
            display: "inline-flex",
            flexShrink: 0,
          }}
        >
          <Icon name="chevronDown" size={13} />
        </span>
      </button>

      {open &&
        createPortal(
          <>
            <button
              type="button"
              className={shell.wsMenuBackdrop}
              aria-label={t("关闭工作空间菜单", "Close workspace menu")}
              onClick={() => setOpen(false)}
            />
            <div
              role="menu"
              className={shell.wsMenuPopover}
              data-testid="workspace-menu-popover"
              style={{
                left: pos.left,
                top: pos.top,
                bottom: pos.bottom,
                maxHeight: pos.maxHeight,
              }}
            >
              <div className={shell.wsMenuSectionLabel}>
                {t(
                  `工作空间 (${workspaces.length})`,
                  `Workspaces (${workspaces.length})`,
                )}
              </div>
              {workspaces.map((ws) => {
                const selected = ws.id === activeWorkspace.id;
                const dotColor = accentFor(ws.id);
                return (
                  <button
                    key={ws.id}
                    type="button"
                    role="menuitem"
                    className={`${shell.wsMenuItem} ${selected ? shell.wsMenuItemSelected : ""}`}
                    onClick={() => {
                      onSelect(ws.id);
                      setOpen(false);
                    }}
                  >
                    <span
                      className={shell.wsDot}
                      style={{ background: dotColor, color: dotColor }}
                    />
                    <div style={{ minWidth: 0, flex: 1 }}>
                      <div style={{ fontSize: 13, fontWeight: 600 }}>
                        {ws.name}
                      </div>
                      {(ws.root || ws.description) && (
                        <div
                          style={{
                            fontSize: 11,
                            color: "var(--ink-muted)",
                            overflow: "hidden",
                            textOverflow: "ellipsis",
                            whiteSpace: "nowrap",
                          }}
                        >
                          {ws.root || ws.description}
                        </div>
                      )}
                    </div>
                  </button>
                );
              })}
              <div className={shell.wsMenuDivider} />
              <button
                type="button"
                className={shell.wsMenuCreateBtn}
                data-testid="home-new-workspace-btn"
                onClick={() => {
                  setOpen(false);
                  onCreate();
                }}
              >
                <Icon name="plus" size={14} />
                <span>{t("新建工作空间", "New workspace")}</span>
              </button>
            </div>
          </>,
          document.body,
        )}
    </div>
  );
}
