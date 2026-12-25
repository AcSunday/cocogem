import { useState, type CSSProperties, type ReactNode } from "react";
import type { Agent, Workspace } from "../../api/client";
import { Avatar, executorBadge } from "../../components/ui/Avatar";
import { CatPortrait } from "../studio/CatSprite";
import { Icon } from "../../components/ui/Icon";
import { isEnglish, t, useLanguage } from "../../lib/i18n";
import views from "../../styles/prism-views.module.css";

type DefaultCat = {
  id: string;
  breed: "ragdoll" | "orange" | "maine" | "tuxedo" | "calico";
  nameZh: string;
  nameEn: string;
  roleZh: string;
  roleEn: string;
  cli: string;
  accent: string;
};

const DEFAULT_CREW: readonly DefaultCat[] = [
  {
    id: "default-ragdoll",
    breed: "ragdoll",
    nameZh: "煤球",
    nameEn: "Meiqiu",
    roleZh: "协调者 · 拆解与收口",
    roleEn: "Coordinator",
    cli: "Claude Code",
    accent: "#5b8fe8",
  },
  {
    id: "default-orange",
    breed: "orange",
    nameZh: "橘猫",
    nameEn: "Orange",
    roleZh: "架构与方案",
    roleEn: "Architect",
    cli: "Codex",
    accent: "#ee8a6b",
  },
  {
    id: "default-maine",
    breed: "maine",
    nameZh: "缅因猫",
    nameEn: "Maine Coon",
    roleZh: "后端工程",
    roleEn: "Backend",
    cli: "Antigravity",
    accent: "#f0b64e",
  },
  {
    id: "default-tuxedo",
    breed: "tuxedo",
    nameZh: "奶牛猫",
    nameEn: "Tuxedo",
    roleZh: "前端与交互",
    roleEn: "Frontend",
    cli: "Pi",
    accent: "#38c9b0",
  },
  {
    id: "default-calico",
    breed: "calico",
    nameZh: "三花猫",
    nameEn: "Calico",
    roleZh: "QA 独立复核",
    roleEn: "Independent QA",
    cli: "OpenCode",
    accent: "#9e8cfa",
  },
];

const CAT_ACCENTS = ["#5b8fe8", "#ee8a6b", "#f0b64e", "#38c9b0", "#9e8cfa"];
const ARC_OFFSETS = ["8px", "0px", "-8px", "0px", "8px"];

const CLI_LABELS: Record<string, string> = {
  claude: "Claude Code",
  codex: "Codex",
  agy: "Antigravity",
  pi: "Pi",
  opencode: "OpenCode",
};

const startersZh = [
  {
    tag: "架构 + 复核",
    label: "自研 Agent Loop 与框架取舍",
    prompt: "比较自己实现 Agent Loop 和使用 Agent 框架的取舍。",
  },
  {
    tag: "仅规划",
    label: "多 Agent 协作适用场景",
    prompt: "研究多 Agent 协作的适用场景，说明证据和限制。",
  },
  {
    tag: "前端交互",
    label: "成员身份与职责分离分析",
    prompt: "分析示例仓库如何区分成员身份与任务职责。",
  },
];

const startersEn = [
  {
    tag: "Arch + Review",
    label: "Custom Agent Loop vs framework",
    prompt:
      "Compare building a custom Agent Loop versus adopting an existing Agent framework.",
  },
  {
    tag: "Plan only",
    label: "Multi-agent collaboration trade-offs",
    prompt:
      "Research practical use cases for multi-agent collaboration, noting evidence and trade-offs.",
  },
  {
    tag: "Frontend",
    label: "How identities map to task roles",
    prompt:
      "Analyze how the repository separates member identities from task responsibilities.",
  },
];

/** Unified Prism Observatory Home Stage (identical visual shell for first-run and active workspaces). */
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
  onPick: (sample: string) => void;
  onPetCat?: (agent: Agent) => void;
}) {
  useLanguage();
  const en = isEnglish();
  const [hoveredId, setHoveredId] = useState<string | null>(null);
  const [hopSeq, setHopSeq] = useState<Record<string, number>>({});
  const starters = en ? startersEn : startersZh;

  const visibleCrew = crew.slice(0, 5);
  const useDefaultCrew = visibleCrew.length === 0;
  const memberCount = useDefaultCrew ? DEFAULT_CREW.length : visibleCrew.length;
  const firstBadge = executorBadge(visibleCrew[0]?.executor);
  const uniform =
    visibleCrew.length > 1 &&
    visibleCrew.every((agent) => executorBadge(agent.executor) === firstBadge);

  const handlePetReal = (agent: Agent) => {
    setHopSeq((prev) => ({ ...prev, [agent.id]: (prev[agent.id] ?? 0) + 1 }));
    onPetCat?.(agent);
  };

  const handlePetDefault = (cat: DefaultCat) => {
    setHopSeq((prev) => ({ ...prev, [cat.id]: (prev[cat.id] ?? 0) + 1 }));
    onPetCat?.({
      id: cat.id,
      workspace_id: "",
      display_name: en ? cat.nameEn : cat.nameZh,
      handle: cat.breed,
      aliases: [],
      role_description: en ? cat.roleEn : cat.roleZh,
      capabilities: [],
      executor: cat.breed === "ragdoll" ? "claude" : "codex",
      model: "default",
      avatar: `cat:${cat.breed}`,
      disabled: false,
      revision: 1,
    });
  };

  return (
    <div className={views.homeStage}>
      <div className={views.homeInner}>
        {/* Row 1: Quiet Status Eyebrow */}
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

        {/* Row 2: Display Gradient Headline */}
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

        {/* Row 3: 5-Cat Transparent Avatar Constellation */}
        <div
          className={`${views.catConstellation} cg-stagger`}
          data-testid="home-cat-stage"
          aria-label={t("在线团队成员", "Team members")}
          style={{ "--i": 2 } as CSSProperties}
        >
          {useDefaultCrew
            ? DEFAULT_CREW.map((cat, idx) => {
                const isHover = hoveredId === cat.id;
                const displayName = en ? cat.nameEn : cat.nameZh;
                return (
                  <button
                    key={cat.id}
                    type="button"
                    className={views.catConstellationBtn}
                    style={
                      {
                        "--arc-y": ARC_OFFSETS[idx] ?? "0px",
                        "--cat-accent": cat.accent,
                      } as CSSProperties
                    }
                    onMouseEnter={() => setHoveredId(cat.id)}
                    onMouseLeave={() => setHoveredId(null)}
                    onClick={() => handlePetDefault(cat)}
                    aria-label={t(
                      `摸一摸${displayName}`,
                      `Pet ${displayName}`,
                    )}
                  >
                    <span
                      key={hopSeq[cat.id] ?? 0}
                      className={`${views.catAvatarWrap} ${hopSeq[cat.id] ? views.catAvatarHop : ""}`}
                    >
                      <span
                        aria-hidden="true"
                        className={views.catHalo}
                        style={{
                          background: `radial-gradient(circle, ${cat.accent}${isHover ? "40" : "22"} 0%, transparent 72%)`,
                          transform: isHover ? "scale(1.12)" : "scale(1)",
                        }}
                      />
                      {Boolean(hopSeq[cat.id]) && (
                        <span
                          className={views.purrRipple}
                          style={{ borderColor: cat.accent }}
                          aria-hidden="true"
                        />
                      )}
                      <span
                        className={views.catHeadFloat}
                        style={{
                          transform: isHover
                            ? "translateY(-3px) scale(1.06)"
                            : "scale(1)",
                        }}
                      >
                        <CatPortrait preset={cat.breed} size={72} transparent />
                      </span>
                    </span>
                    <span className={views.catNameRow}>
                      <span
                        className={views.catAccentDot}
                        style={{
                          background: cat.accent,
                          boxShadow: isHover ? `0 0 8px ${cat.accent}` : "none",
                        }}
                      />
                      <span className={views.catNameLabel}>{displayName}</span>
                    </span>
                    <span className={views.catRoleLabel}>{cat.cli}</span>
                  </button>
                );
              })
            : visibleCrew.map((agent, idx) => {
                const isHover = hoveredId === agent.id;
                const accent = CAT_ACCENTS[idx % CAT_ACCENTS.length];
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
                      {Boolean(hopSeq[agent.id]) && (
                        <span
                          className={views.purrRipple}
                          style={{ borderColor: accent }}
                          aria-hidden="true"
                        />
                      )}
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
                          showBadge={!uniform}
                          size={72}
                          transparent
                        />
                      </span>
                    </span>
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
                  </button>
                );
              })}
        </div>

        {/* Row 4: Central Command Plinth with Workspace Selector anchored above left */}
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
                  {workspace.root || workspace.description || t("本地协作项目", "Local workspace")}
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
                  {t("未命名项目 · 首次发送自动创建", "Untitled Project · created on first message")}
                </span>
                <button
                  type="button"
                  className="cg-pill-btn"
                  style={{ fontSize: 12, padding: "5px 12px" }}
                  onClick={onCreate}
                >
                  <Icon name="plus" size={13} />
                  <span>{t("高级：手动创建项目", "Advanced: Create project manually")}</span>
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
                style={{ fontSize: 11.5, padding: "5px 10px" }}
                onClick={() => onPick(s.prompt)}
              >
                <span className={views.homeStarterTag}>{s.tag}</span>
                <span>{s.label}</span>
              </button>
            ))}
          </div>
        </div>

        {/* Row 5: Quiet Pending Pulse Digest */}
        {digest}
      </div>
    </div>
  );
}
