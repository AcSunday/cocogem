import { useState, type CSSProperties, type ReactNode } from "react";
import type { Agent, Workspace } from "../../api/client";
import { Avatar } from "../../components/ui/Avatar";
import { Icon } from "../../components/ui/Icon";
import { workspaceLabel } from "../../lib/workspaceLabel";
import { t, useLanguage } from "../../lib/i18n";
import views from "../../styles/home.module.css";

import { catAccent, CLI_LABELS, orderedCrew } from "../../lib/roster";
const ARC_OFFSETS = ["8px", "0px", "-8px", "0px", "8px"];

function goalStarters(crew: Agent[]) {
  const member = (breed: string, zh: string, en: string) => {
    const agent = crew.find((a) => a.avatar === "cat:" + breed);
    return agent?.handle ? "@" + agent.handle : t(zh, en);
  };
  const author = member("orange", "架构师", "the architect");
  const reviewer = member("calico", "复核者", "the reviewer");
  const designer = member("tuxedo", "前端成员", "the frontend engineer");
  return [
    {
      tag: t("架构 + 复核", "Arch + Review"),
      label: t("拆解并评审一个并发竞态方案", "Review a concurrency design"),
      prompt: t(
        "帮我设计一个 SQLite WAL 下的多 worker 租约抢占机制，让 " +
          author +
          " 出方案、" +
          reviewer +
          " 挑刺边界。",
        "Design multi-worker lease acquisition under SQLite WAL. Have " +
          author +
          " propose a design and " +
          reviewer +
          " review edge cases.",
      ),
    },
    {
      tag: t("仅规划", "Plan only"),
      label: t("起草一份可落地的重构计划", "Plan a refactor"),
      prompt: t(
        "把当前的权限门禁审批抽象成可插拔的策略引擎，先给出最小 diff 计划。",
        "Plan a minimal refactor of permission approvals into a pluggable policy engine.",
      ),
      planOnly: true,
    },
    {
      tag: t("前端交互", "Frontend"),
      label: t("优化像素研发室手势与过渡动画", "Improve studio gestures"),
      prompt: t(
        designer +
          " 为研发室加入更丝滑的猫猫拖拽吸附和点击呼噜波纹，同时保持 60fps。",
        designer +
          ", improve cat drag snapping and tap ripples in the studio while maintaining 60 fps.",
      ),
    },
  ];
}

export function Welcome({
  workspace,
  crew = [],
  children,
  workspaceSelector,
  digest,
  onCreate,
  onPick,
  onPetCat,
}: {
  workspace?: Workspace;
  children?: ReactNode;
  workspaceSelector?: ReactNode;
  digest?: ReactNode;
  crew?: Agent[];
  onCreate: () => void;
  onPick: (sample: string, planOnly: boolean) => void;
  onPetCat?: (agent: Agent) => void;
}) {
  useLanguage();
  const [hoveredId, setHoveredId] = useState<string | null>(null);
  const [hopSeq, setHopSeq] = useState<Record<string, number>>({});
  const starters = goalStarters(crew);
  const visibleCrew = orderedCrew(crew).slice(0, 5);
  const memberCount = crew.length;

  const handlePetReal = (agent: Agent) => {
    setHopSeq((prev) => ({ ...prev, [agent.id]: (prev[agent.id] ?? 0) + 1 }));
    onPetCat?.(agent);
  };

  return (
    <div className={views.homeStage}>
      <div className={views.homeInner}>
        <div
          className={`${views.homeEyebrow} cg-stagger`}
          style={{ "--i": 0 } as CSSProperties}
        >
          <span className={views.homeEyebrowLive}>
            <span
              className="cg-pulse-dot live"
              style={{
                background: "var(--prism-jade)",
                color: "var(--prism-jade)",
              }}
            />
            <span style={{ fontWeight: 600, color: "var(--ink-primary)" }}>
              {t("本地多 Agent 观测台", "Local Multi-Agent Observatory")}
            </span>
          </span>
          <span className={views.homeEyebrowSep}>·</span>
          <span className={views.homeEyebrowCount}>
            {t(
              `${memberCount} 位猫猫成员在岗`,
              `${memberCount} cat agents ready`,
            )}
          </span>
        </div>

        <div
          className={`${views.homeHeroText} cg-stagger`}
          style={{ "--i": 1 } as CSSProperties}
        >
          <h1 className={views.homeHeroTitle}>
            {t("把问题交给一个团队。", "Hand your problem to a team.")}
          </h1>
          <p className={views.homeHeroSubtitle}>
            {t(
              "Claude Code、Codex、Antigravity、Pi 与 OpenCode 齐聚同一本地观测台——分工、接力、留证、复核，你只管掌舵关键决策。",
              "Claude Code, Codex, Antigravity, Pi, and OpenCode in one local observatory — delegate, relay, verify, and stay in charge of key decisions.",
            )}
          </p>
        </div>

        <div
          className={`${views.catConstellation} cg-stagger`}
          data-testid="home-cat-stage"
          aria-label={t("在线团队成员", "Team members")}
          style={{ "--i": 2 } as CSSProperties}
        >
          {visibleCrew.map((agent, idx) => {
            const isHover = hoveredId === agent.id;
            const accent = catAccent(agent, idx);
            const cliText =
              (agent.executor ? CLI_LABELS[agent.executor] : undefined) ??
              agent.executor ??
              agent.handle;
            return (
              <button
                key={agent.id}
                type="button"
                className={views.catConstellationBtn}
                style={
                  {
                    "--arc-y": ARC_OFFSETS[idx] ?? "0px",
                    "--cat-accent": accent,
                  } as CSSProperties
                }
                title={t(
                  `轻抚 ${agent.display_name}`,
                  `Pet ${agent.display_name}`,
                )}
                aria-label={agent.display_name}
                onMouseEnter={() => setHoveredId(agent.id)}
                onMouseLeave={() => setHoveredId(null)}
                onClick={() => handlePetReal(agent)}
              >
                <span
                  key={hopSeq[agent.id] ?? 0}
                  className={`${views.catAvatarWrap} ${hopSeq[agent.id] ? views.catAvatarHop : ""}`}
                >
                  <span
                    aria-hidden="true"
                    className={views.catHalo}
                    style={{
                      background: `radial-gradient(circle, ${accent}${isHover ? "40" : "22"} 0%, transparent 72%)`,
                      transform: isHover ? "scale(1.12)" : "scale(1)",
                    }}
                  />
                  <span
                    className={views.catHeadFloat}
                    style={{
                      transform: isHover
                        ? "translateY(-3px) scale(1.06)"
                        : "scale(1)",
                    }}
                  >
                    <Avatar
                      name={agent.display_name}
                      avatar={agent.avatar}
                      executor={agent.executor}
                      showBadge={false}
                      size={72}
                      transparent
                    />
                  </span>
                </span>
                <span className={views.catCaption}>
                  <span className={views.catNameRow}>
                    <span
                      className={views.catAccentDot}
                      style={{
                        background: accent,
                        boxShadow: isHover ? `0 0 8px ${accent}` : "none",
                      }}
                    />
                    <span className={views.catNameLabel}>
                      {agent.display_name}
                    </span>
                  </span>
                  <span className={views.catRoleLabel}>{cliText}</span>
                </span>
              </button>
            );
          })}
        </div>

        <div
          className={`${views.homeComposerAnchor} cg-stagger`}
          style={{ "--i": 3 } as CSSProperties}
        >
          <div
            className={views.homeWorkspaceRow}
            data-testid="composer-workspace-bar"
          >
            {workspace ? (
              <>
                {workspaceSelector}
                <span className={views.homeRepoLabel}>
                  {workspaceLabel(workspace) ||
                    t("本地协作项目", "Local workspace")}
                </span>
              </>
            ) : (
              <>
                <span className={views.homeFirstRunPill}>
                  <span
                    className="cg-ws-dot"
                    style={{
                      background: "var(--prism-jade)",
                      color: "var(--prism-jade)",
                    }}
                  />
                  {t(
                    "未命名项目 · 首次发送自动创建",
                    "Untitled Project · created on first message",
                  )}
                </span>
                <button
                  type="button"
                  className="cg-pill-btn"
                  style={{ fontSize: 12, padding: "5px 12px" }}
                  onClick={onCreate}
                >
                  <Icon name="plus" size={13} />
                  <span>
                    {t(
                      "高级：手动创建项目",
                      "Advanced: Create project manually",
                    )}
                  </span>
                </button>
              </>
            )}
          </div>

          {children}

          <div className={views.homeStarterRow}>
            {starters.map((s) => (
              <button
                key={s.label}
                type="button"
                className="cg-pill-btn"
                style={{ fontSize: 12, padding: "6px 12px" }}
                onClick={() => onPick(s.prompt, !!s.planOnly)}
              >
                <span className={views.homeStarterTag}>{s.tag}</span>
                <span>{s.label}</span>
              </button>
            ))}
          </div>
        </div>

        {digest}
      </div>
    </div>
  );
}
