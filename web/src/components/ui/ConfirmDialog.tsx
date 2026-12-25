import { useState, type ReactNode } from "react";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import settings from "../../styles/settings.module.css";
import { errorText } from "../../lib/presentation";
import { Modal } from "./Modal";

const cx = scoped(base, controls, conversation, panels, settings);

/** Destructive actions always pass through an explicit, labelled confirmation. */
export function ConfirmDialog({
  title,
  children,
  action,
  close,
  confirm,
}: {
  title: string;
  children: ReactNode;
  action: string;
  close: () => void;
  confirm: () => Promise<void>;
}) {
  useLanguage();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  return (
    <Modal title={title} close={close}>
      {children}
      {error && (
        <p className={cx("error")} role="alert">
          {error}
        </p>
      )}
      <div className={cx("form-actions")}>
        <button
          type="button"
          className="cg-pill-btn"
          onClick={close}
          disabled={busy}
        >
          {t("取消", "Cancel")}
        </button>
        <button
          type="button"
          className="cg-pill-btn danger"
          disabled={busy}
          onClick={() => {
            setBusy(true);
            setError("");
            void confirm()
              .catch((error) => setError(errorText(error)))
              .finally(() => setBusy(false));
          }}
        >
          {busy ? t("正在删除…", "Deleting…") : action}
        </button>
      </div>
    </Modal>
  );
}
