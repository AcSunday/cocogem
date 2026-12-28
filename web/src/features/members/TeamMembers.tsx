import type { Agent } from "../../api/client";
import { Avatar } from "../../components/ui/Avatar";
import { Icon } from "../../components/ui/Icon";
import { t } from "../../lib/i18n";
import { CLI_LABELS, orderedCrew } from "../../lib/roster";
import ui from "../../styles/settings-overview.module.css";

export function TeamMembers({
  agents,
  coordinator,
  edit,
}: {
  agents: Agent[];
  coordinator?: string;
  edit: (id: string) => void;
}) {
  return (
    <section className={"cg-glass " + ui.panel} aria-labelledby="settings-team">
      <div className={ui.heading}>
        <h2 id="settings-team">{t("团队成员", "Team members")}</h2>
        <button
          type="button"
          className={ui.link}
          data-entry="new"
          onClick={() => edit("")}
        >
          <Icon name="plus" size={15} />
          {t("新成员", "New member")}
        </button>
      </div>
      <div
        className={ui.roster}
        role="group"
        aria-label={t("成员列表", "Member list")}
      >
        {orderedCrew(agents).map((agent) => {
          const lead = !agent.disabled && agent.id === coordinator;
          const subtitle = agent.disabled
            ? t("已停用", "Disabled")
            : lead
              ? t("默认协调者", "Coordinator")
              : CLI_LABELS[agent.executor ?? ""] || agent.executor;
          const label = agent.display_name + " (@" + agent.handle + ")";
          return (
            <button
              key={agent.id}
              type="button"
              data-entry={agent.id}
              data-lead={lead || undefined}
              data-disabled={agent.disabled || undefined}
              aria-label={label}
              aria-description={subtitle}
              title={[label, subtitle].filter(Boolean).join(" · ")}
              onClick={() => edit(agent.id)}
            >
              <Avatar
                size={44}
                name={agent.display_name}
                avatar={agent.avatar}
                transparent={agent.avatar?.startsWith("cat:")}
                showBadge={false}
              />
              <strong>{agent.display_name}</strong>
              <small>{subtitle}</small>
            </button>
          );
        })}
      </div>
    </section>
  );
}
