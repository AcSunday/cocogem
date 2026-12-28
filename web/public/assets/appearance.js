// Apply the local preference before the page paints, including before React loads.
// A removed theme (e.g. warm or deepseek) falls back to the system pair.
document.documentElement.dataset.theme = window.matchMedia?.(
  "(prefers-color-scheme: light)",
)?.matches
  ? "light"
  : "dark";
try {
  localStorage.removeItem("cocogem.member-colors");
  const appearance = localStorage.getItem("cocogem-appearance");
  if (["light", "dark", "system"].includes(appearance)) {
    document.documentElement.dataset.appearance = appearance;
    if (appearance === "light" || appearance === "dark") {
      document.documentElement.dataset.theme = appearance;
    }
  }
  const language = localStorage.getItem("cocogem-language");
  if (language === "en" || language === "zh-CN") {
    document.documentElement.lang = language;
    document.title =
      language === "en"
        ? "Cocogem · Collaborative Workspace"
        : "Cocogem · 协作工作空间";
  }
} catch {
  // System appearance still works when browser storage is unavailable.
}
