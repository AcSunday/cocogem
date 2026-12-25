import { useState, type CSSProperties, type ReactNode } from "react";
import type { Agent, Workspace } from "../../api/client";
import { Avatar, executorBadge } from "../../components/ui/Avatar";
import { isEnglish, t, useLanguage } from "../../lib/i18n";
import { Icon } from "../../components/ui/Icon";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import conversation from "../../styles/conversation.module.css";
import views from "../../styles/prism-views.module.css";

const cx = scoped(base, conversation);

const samplesZh = [
  "比较自己实现 Agent Loop 和使用 Agent 框架的取舍。",
  "研究多 Agent 协作的适用场景，说明证据和限制。",
  "分析示例仓库如何区分成员身份与任务职责。",
];

const samplesEn = [
  "Compare building a custom Agent Loop versus adopting an existing Agent framework.",
  "Research practical use cases for multi-agent collaboration, noting evidence and trade-offs.",
  "Analyze how the repository separates member identities from task responsibilities.",
];

const ARC_OFFSETS = ["-8px", "4px", "-12px", "4px", "-8px"];

/** Without a workspace there is one thing to do; with one, a prompt prefills the composer. */
export function Welcome({
  workspace,
  crew = [],
  children,
  workspaceSelector,
  onCreate,
  onPick,
  onPetCat,
}: {
  workspace?: Workspace;
  children?: ReactNode;
  workspaceSelector?: ReactNode;
  crew?: Agent[];
  onCreate: () => void;
  onPick: (sample: string) => void;
  onPetCat?: (agent: Agent) => void;
}) {
  useLanguage();
  const [petted, setPetted] = useState<Record<string, number>>({});
  const samples = isEnglish() ? samplesEn : samplesZh;

  if (!workspace) {
    return (
      <div className={cx("welcome")}>
        <h1>{t("把问题交给一个团队。", "Hand your problem to a team.")}</h1>
        <div className={cx("onboarding")}>
          <p>
            {t(
              "直接在下方描述目标。首次发送会创建“未命名项目”和可用成员，无需先填写项目表单。",
              "Describe your goal below. Sending your first message automatically sets up an “Untitled Project” and available team members — no project form required.",
            )}
          </p>
          <ol>
            <li>
              {t(
                "直接描述目标，或用 @ 指定成员",
                "Describe your goal directly, or @mention a specific member",
              )}
            </li>
            <li>
              {t(
                "在任务页跟踪目标、补充、来源和验证",
                "Track goals, follow-ups, sources, and verification on the Tasks view",
              )}
            </li>
            <li>
              {t(
                "选择确切成果与证据，单独记录验收",
                "Review deliverables and evidence, then record acceptance",
              )}
            </li>
          </ol>
          <button type="button" className={cx("ghost")} onClick={onCreate}>
            <Icon name="plus" />{" "}
            {t("高级：手动创建项目", "Advanced: Create project manually")}
          </button>
        </div>
      </div>
    );
  }

  const visibleCrew = crew.slice(0, 5);
  const firstBadge = executorBadge(visibleCrew[0]?.executor);
  const uniform =
    visibleCrew.length > 1 &&
    visibleCrew.every((agent) => executorBadge(agent.executor) === firstBadge);

  const handlePet = (agent: Agent) => {
    const seq = Date.now();
    setPetted((prev) => ({ ...prev, [agent.id]: seq }));
    window.setTimeout(() => {
      setPetted((prev) =>
        prev[agent.id] === seq ? { ...prev, [agent.id]: 0 } : prev,
      );
    }, 700);
    onPetCat?.(agent);
  };

  return (
    <div className={views.homeStage}>
      {visibleCrew.length > 0 && (
        <div
          className={views.catConstellation}
          aria-label={t("在线团队成员", "Team members")}
        >
          {visibleCrew.map((agent, idx) => {
            const hopping = Boolean(petted[agent.id]);
            return (
              <button
                key={agent.id}
                type="button"
                className={views.catConstellationBtn}
                style={{ "--arc-y": ARC_OFFSETS[idx] ?? "0px" } as CSSProperties}
                title={t(
                  `轻抚 ${agent.display_name}`,
                  `Pet ${agent.display_name}`,
                )}
                aria-label={agent.display_name}
                onClick={() => handlePet(agent)}
              >
                <span
                  className={`${views.catAvatarWrap} ${hopping ? views.catAvatarHop : ""}`}
                >
                  {hopping && (
                    <span
                      key={petted[agent.id]}
                      className={views.purrRipple}
                      aria-hidden="true"
                    />
                  )}
                  <Avatar
                    name={agent.display_name}
                    avatar={agent.avatar}
                    executor={agent.executor}
                    showBadge={!uniform}
                    transparent
                  />
                </span>
                <span className={views.catNameLabel}>{agent.display_name}</span>
                {agent.handle && (
                  <span className={views.catRoleLabel}>@{agent.handle}</span>
                )}
              </button>
            );
          })}
        </div>
      )}

      <div style={{ textAlign: "center", maxWidth: 640 }}>
        <h1
          style={{
            fontFamily: "var(--font-prism-display)",
            fontSize: "clamp(26px, 3.6vw, 34px)",
            fontWeight: 700,
            letterSpacing: "-0.025em",
            marginBottom: 8,
          }}
        >
          {t("把问题交给一个团队。", "Hand your problem to a team.")}
        </h1>
        <p className={cx("intro")} style={{ margin: "0 auto" }}>
          {t(
            "直接提出问题，也可以附上链接。成员会主动查证、交流与复核，把过程和结论留在这里。",
            "Ask a question or share links. Team members will research, cross-check, and review together, keeping their process and conclusions right here.",
          )}
        </p>
      </div>

      <div className={views.homeComposerAnchor}>
        {workspaceSelector && (
          <div className={views.homeWorkspaceRow}>{workspaceSelector}</div>
        )}
        {children}
      </div>

      <div className={cx("scenario-grid")}>
        {samples.map((sample) => (
          <button
            key={sample}
            type="button"
            className={cx("scenario")}
            onClick={() => onPick(sample)}
          >
            <span className={cx("scenario-icon")}>
              <Icon name="layers" size={18} />
            </span>
            <p>{sample}</p>
          </button>
        ))}
      </div>
    </div>
  );
}
