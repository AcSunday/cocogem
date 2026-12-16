import type { Artifact } from "../../api/client";
import { useLanguage } from "../../lib/i18n";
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
  return (
    <button
      type="button"
      className={cx("artifact-card")}
      onClick={() => onOpen(artifact)}
    >
      <span className={cx("artifact-card-icon")} aria-hidden="true">
        {artifact.type === "report" ? "▤" : "▥"}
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
      <span className={cx("artifact-card-arrow")} aria-hidden="true">
        →
      </span>
    </button>
  );
}
