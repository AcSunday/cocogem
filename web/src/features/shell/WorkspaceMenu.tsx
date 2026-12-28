import { useCallback, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { Workspace } from "../../api/client";
import { errorText } from "../../lib/presentation";
import { workspaceLabel, workspaceAccent } from "../../lib/workspaceLabel";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import shell from "../../styles/prism-shell.module.css";

export function WorkspaceMenu({
  workspaces,
  activeWorkspace,
  onSelect,
  onCreate,
  onQuickCreate,
  onEdit,
}: {
  workspaces: Workspace[];
  activeWorkspace: Workspace;
  onSelect: (id: string) => void;
  onCreate: () => void;
  onEdit: () => void;
  onQuickCreate: (name: string, description: string) => Promise<void>;
}) {
  useLanguage();
  const [open, setOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const close = useCallback(() => {
    setOpen(false);
    setCreating(false);
    triggerRef.current?.focus();
  }, []);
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
    const estimatedH = Math.min(
      480,
      workspaces.length * 55 + (creating ? 200 : 96),
    );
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
  }, [workspaces.length, creating]);

  useLayoutEffect(() => {
    if (!open) return;
    updatePosition();
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        close();
      }
    };
    document.addEventListener("keydown", onKey);
    const onResize = () => updatePosition();
    window.addEventListener("resize", onResize);
    window.addEventListener("scroll", onResize, true);
    return () => {
      document.removeEventListener("keydown", onKey);
      window.removeEventListener("resize", onResize);
      window.removeEventListener("scroll", onResize, true);
    };
  }, [open, updatePosition, close]);

  const activeAccent = workspaceAccent(
    Math.max(
      0,
      workspaces.findIndex((item) => item.id === activeWorkspace.id),
    ),
  );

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
              onClick={close}
            />
            <div
              role={creating ? "dialog" : "menu"}
              aria-label={t("工作空间", "Workspaces")}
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
              {workspaces.map((ws, index) => {
                const selected = ws.id === activeWorkspace.id;
                const dotColor = workspaceAccent(index);
                return (
                  <div className={shell.wsEntry} key={ws.id}>
                    <button
                      type="button"
                      role="menuitem"
                      className={`${shell.wsMenuItem} ${selected ? shell.wsMenuItemSelected : ""}`}
                      onClick={() => {
                        onSelect(ws.id);
                        close();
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
                        {workspaceLabel(ws) && (
                          <div
                            style={{
                              fontSize: 11,
                              color: "var(--ink-muted)",
                              overflow: "hidden",
                              textOverflow: "ellipsis",
                              whiteSpace: "nowrap",
                            }}
                          >
                            {workspaceLabel(ws)}
                          </div>
                        )}
                      </div>
                    </button>
                    {selected && (
                      <button
                        role="menuitem"
                        type="button"
                        className={shell.wsEdit}
                        aria-label={t("编辑项目", "Edit project")}
                        onClick={() => {
                          close();
                          onEdit();
                        }}
                      >
                        <Icon name="edit" size={14} />
                      </button>
                    )}
                  </div>
                );
              })}
              <div className={shell.wsMenuDivider} />
              {creating ? (
                <NewWorkspace
                  onCancel={() => setCreating(false)}
                  onAdvanced={() => {
                    close();
                    onCreate();
                  }}
                  onSubmit={async (name, label) => {
                    await onQuickCreate(name, label);
                    close();
                  }}
                />
              ) : (
                <button
                  type="button"
                  className={shell.wsMenuCreateBtn}
                  data-testid="home-new-workspace-btn"
                  onClick={() => setCreating(true)}
                >
                  <Icon name="plus" size={14} />
                  <span>{t("新建工作空间", "New workspace")}</span>
                </button>
              )}
            </div>
          </>,
          document.body,
        )}
    </div>
  );
}

function NewWorkspace({
  onCancel,
  onAdvanced,
  onSubmit,
}: {
  onCancel: () => void;
  onAdvanced: () => void;
  onSubmit: (name: string, label: string) => Promise<void>;
}) {
  const [name, setName] = useState("");
  const [label, setLabel] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <form
      className={shell.wsForm}
      onSubmit={async (e) => {
        e.preventDefault();
        if (!name.trim() || busy) return;
        setBusy(true);
        try {
          await onSubmit(name.trim(), label.trim());
        } catch (err) {
          setError(errorText(err));
          setBusy(false);
        }
      }}
    >
      <input
        autoFocus
        required
        aria-label={t("工作空间名称", "Workspace name")}
        placeholder={t("工作空间名称", "Workspace name")}
        value={name}
        onChange={(e) => setName(e.target.value)}
      />
      <input
        aria-label={t("仓库或目录标签", "Repository or folder label")}
        placeholder={t(
          "仓库或目录标签（可选）",
          "Repository or folder label (optional)",
        )}
        value={label}
        onChange={(e) => setLabel(e.target.value)}
      />
      {error && <span role="alert">{error}</span>}
      <div>
        <button type="button" disabled={busy} onClick={onAdvanced}>
          {t("绑定目录", "Link folder")}
        </button>
        <button
          className="cg-pill-btn"
          type="button"
          disabled={busy}
          onClick={onCancel}
        >
          {t("取消", "Cancel")}
        </button>
        <button
          type="submit"
          className="cg-pill-btn primary"
          disabled={busy || !name.trim()}
        >
          {t("创建", "Create")}
        </button>
      </div>
    </form>
  );
}
