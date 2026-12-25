import type { Artifact } from "../../api/client";
import { GemIcon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import { artifactTypeLabel, formatDateTime } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import panels from "../../styles/panels.module.css";

const cx = scoped(panels);

export function ArtifactCard({
  artifact,
  onOpen,
}: {
  artifact: Artifact;
  onOpen: (artifact: Artifact) => void;
}) {
  useLanguage();
  const created = formatDateTime(artifact.created_at);
  const gemColor: "diamond" | "emerald" | "ruby" | "topaz" =
    artifact.type === "report" || artifact.type === "research_report"
      ? "diamond"
      : artifact.type === "review" || artifact.type === "qa"
        ? "ruby"
        : artifact.type === "plan" || artifact.type === "spec"
          ? "topaz"
          : "emerald";
  const accepted = artifact.feedback === "accepted";
  return (
    <button
      type="button"
      className={cx("artifact-card")}
      onClick={() => onOpen(artifact)}
    >
      <span className={cx("artifact-card-icon")} aria-hidden="true">
        <GemIcon size={20} color={gemColor} />
      </span>
      <span className={cx("artifact-card-content")}>
        <strong>{artifact.title}</strong>
        <small className={cx("artifact-card-meta")}>
          <span>
            {artifactTypeLabel(artifact.type) || artifact.type} · v
            {artifact.version}
          </span>
          {created && <span>· {created}</span>}
        </small>
      </span>
      <span
        className={cx(
          "artifact-card-arrow",
          accepted && "artifact-card-arrow-accepted",
        )}
        aria-hidden="true"
      >
        {accepted
          ? t("已验收", "Accepted")
          : `${t("审阅 / 验收", "Review")} →`}
      </span>
    </button>
  );
}
