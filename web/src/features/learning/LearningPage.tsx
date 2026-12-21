import { useState } from "react";
import type { Agent } from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/learning.module.css";
import { ReflectionQueue } from "./ReflectionQueue";
import { RegressionPanel } from "./RegressionPanel";

const cx = scoped(base, controls, styles);

export function LearningPage({
  workspaceID,
  members,
  onOpenSettings,
}: {
  workspaceID: string;
  members: Pick<Agent, "id" | "display_name">[];
  onOpenSettings: () => void;
}) {
  useLanguage();
  const [tab, setTab] = useState<"review" | "regressions">("review");

  if (!workspaceID) {
    return (
      <div className={cx("page")}>
        <div className={cx("empty")}>
          {t("请先选择一个项目以查看反思与回归。", "Select a project to view reflections and regressions.")}
        </div>
      </div>
    );
  }

  return (
    <main className={cx("page")} aria-label={t("学习与回归", "Learning & Regressions")}>
      <header className={cx("header")}>
        <div className={cx("titleGroup")}>
          <h1>{t("学习与回归", "Learning & Regressions")}</h1>
          <p className={cx("subtitle")}>
            {t(
              "审核异步反思生成的经验草稿，并在隔离沙箱中运行本地回归套件对比效果。",
              "Review drafts from async reflection and run isolated local regression suites.",
            )}
          </p>
        </div>
        <div className={cx("tabs")} role="tablist" aria-label={t("学习视图", "Learning tabs")}>
          <button
            type="button"
            role="tab"
            className={cx("tab")}
            aria-selected={tab === "review"}
            onClick={() => setTab("review")}
          >
            {t("待审核反思", "Pending Review")}
          </button>
          <button
            type="button"
            role="tab"
            className={cx("tab")}
            aria-selected={tab === "regressions"}
            onClick={() => setTab("regressions")}
          >
            {t("回归测试", "Regressions")}
          </button>
        </div>
      </header>

      {tab === "review" ? (
        <ReflectionQueue
          key={workspaceID}
          workspaceID={workspaceID}
          onOpenSettings={onOpenSettings}
        />
      ) : (
        <RegressionPanel
          key={workspaceID}
          workspaceID={workspaceID}
          members={members}
        />
      )}
    </main>
  );
}
