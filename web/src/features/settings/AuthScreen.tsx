import { useEffect, useState } from "react";
import { APIError, authenticateSession, getAuthStatus } from "../../api/client";
import { type Language, t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import ui from "../../styles/auth.module.css";
import { AuthLandscape } from "./AuthLandscape";
import { BrandLogo } from "../../components/ui/BrandLogo";
import { Icon, RunSpinner } from "../../components/ui/Icon";
import { Select } from "../../components/ui/Select";

export function AuthScreen({
  required,
  error,
  connect,
}: {
  required: boolean;
  error: string;
  connect: () => Promise<void>;
}) {
  const [language, setLanguage] = useLanguage();
  const [initialized, setInitialized] = useState<boolean>();
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [visible, setVisible] = useState(false);
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!required) return;
    let canceled = false;
    void getAuthStatus()
      .then((status) => {
        if (!canceled) setInitialized(status.initialized);
      })
      .catch((error) => {
        if (!canceled) setMessage(errorText(error));
      });
    return () => {
      canceled = true;
    };
  }, [required]);
  const setup = initialized === false;
  const issue = message || error;
  const pending = initialized === undefined;

  return (
    <main className={ui.screen}>
      <section className={ui.card} aria-labelledby="auth-title">
        <div className={ui.banner}>
          <AuthLandscape />
          <div className={ui.brand}>
            <BrandLogo size={24} />
            Cocogem
          </div>
        </div>
        <div className={ui.content}>
          <header className={ui.intro}>
            <h1 id="auth-title">
              {pending
                ? issue
                  ? t("连接失败", "Connection failed")
                  : t("正在连接工作空间", "Connecting to workspace")
                : setup
                  ? t("设置访问密码", "Set a password")
                  : t("欢迎回来", "Welcome Back")}
            </h1>
            {!pending && (
              <p>
                {setup
                  ? t(
                      "用于保护这台设备上的工作空间。",
                      "Protect the workspace on this device.",
                    )
                  : t(
                      "输入密码，继续你的协作。",
                      "Enter your password to continue.",
                    )}
              </p>
            )}
          </header>
          {pending && !issue && (
            <span
              role="status"
              aria-label={t("正在连接工作空间", "Connecting to workspace")}
            >
              <RunSpinner size={24} />
            </span>
          )}
          {!pending && (
            <form
              aria-busy={busy}
              onSubmit={async (event) => {
                event.preventDefault();
                if (busy) return;
                if (setup && password !== confirmation) {
                  setMessage(
                    t("两次输入的密码不一致", "Passwords do not match"),
                  );
                  return;
                }
                if (setup) {
                  setLanguage(language);
                }
                setBusy(true);
                setMessage("");
                try {
                  await authenticateSession(setup, password);
                  setPassword("");
                  setConfirmation("");
                  setVisible(false);
                  await connect();
                } catch (error) {
                  if (error instanceof APIError && error.status === 409) {
                    const status = await getAuthStatus().catch(() => null);
                    if (status) setInitialized(status.initialized);
                  }
                  setMessage(errorText(error));
                } finally {
                  setBusy(false);
                }
              }}
            >
              {setup && (
                <div className={ui.field}>
                  <label htmlFor="auth-language">
                    {t("界面语言", "Language")}
                  </label>
                  <Select
                    id="auth-language"
                    className={ui.language}
                    value={language}
                    onChange={(selected) => setLanguage(selected as Language)}
                    disabled={busy}
                  >
                    <option value="zh-CN">简体中文</option>
                    <option value="en">English</option>
                  </Select>
                </div>
              )}
              <div className={ui.field}>
                <label htmlFor="auth-password">
                  {setup
                    ? t("设置密码", "Set password")
                    : t("密码", "Password")}
                </label>
                <div className={ui.password}>
                  <Icon name="lock" size={17} />
                  <input
                    id="auth-password"
                    type={visible ? "text" : "password"}
                    value={password}
                    onChange={(event) => {
                      setPassword(event.target.value);
                      setMessage("");
                    }}
                    autoComplete={setup ? "new-password" : "current-password"}
                    minLength={12}
                    maxLength={128}
                    required
                    autoFocus
                    aria-invalid={(!setup && !!message) || undefined}
                    aria-describedby={
                      setup ? "password-hint" : issue ? "auth-error" : undefined
                    }
                    disabled={busy}
                  />
                  <button
                    type="button"
                    className={ui.visibility}
                    aria-label={
                      visible
                        ? t("隐藏密码", "Hide password")
                        : t("显示密码", "Show password")
                    }
                    aria-pressed={visible}
                    disabled={busy}
                    onClick={() => setVisible((shown) => !shown)}
                  >
                    <Icon name={visible ? "eyeOff" : "eye"} size={18} />
                  </button>
                </div>
                {setup && (
                  <p id="password-hint" className={ui.hint}>
                    {t(
                      "12–128 个字符，可以使用好记的短语。",
                      "Use 12–128 characters, such as a memorable phrase.",
                    )}
                  </p>
                )}
              </div>
              {setup && (
                <div className={ui.field}>
                  <label htmlFor="auth-confirm">
                    {t("确认密码", "Confirm password")}
                  </label>
                  <div className={ui.password}>
                    <Icon name="lock" size={17} />
                    <input
                      id="auth-confirm"
                      type="password"
                      value={confirmation}
                      onChange={(event) => {
                        setConfirmation(event.target.value);
                        setMessage("");
                      }}
                      autoComplete="new-password"
                      minLength={12}
                      maxLength={128}
                      required
                      aria-invalid={
                        (!!message && password !== confirmation) || undefined
                      }
                      aria-describedby={issue ? "auth-error" : undefined}
                      disabled={busy}
                    />
                  </div>
                </div>
              )}
              {issue && (
                <p id="auth-error" role="alert" className={ui.error}>
                  {issue}
                </p>
              )}
              <button
                type="submit"
                className={"cg-pill-btn primary " + ui.submit}
                disabled={busy}
              >
                {busy
                  ? setup
                    ? t("正在设置…", "Saving…")
                    : t("正在解锁…", "Unlocking…")
                  : setup
                    ? t("设置密码并进入", "Set Password & Enter")
                    : t("解锁工作空间", "Unlock Workspace")}
                {!busy && <Icon name="arrowRight" size={17} />}
              </button>
            </form>
          )}
          {pending && issue && (
            <>
              <p role="alert" className={ui.error}>
                {issue}
              </p>
              <button
                type="button"
                className="cg-pill-btn"
                onClick={() => location.reload()}
              >
                {t("重新连接", "Reconnect")}
              </button>
            </>
          )}
        </div>
      </section>
    </main>
  );
}
