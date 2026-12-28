import type { TaskArtifactState } from "../../lib/tasks";
import { useEffect, useMemo, useState } from "react";
import {
  artifactFileURL,
  getSource,
  sourceOriginalMediaURL,
  type Artifact,
  type Message,
  type Source,
  type Step,
} from "../../api/client";
import { buildArtifactMediaContext } from "../../lib/artifactMedia";
import {
  autoInlineMediaEnabled,
  sourceMediaKind,
  type FileRef,
  type MediaPreview,
} from "../../lib/fileRefs";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import panels from "../../styles/panels.module.css";
import {
  artifactTypeLabel,
  findingStatusLabel,
  formatDateTime,
  severityLabel,
} from "../../lib/presentation";
import { Icon } from "../../components/ui/Icon";
import { MediaEvidenceStrip } from "../../components/ui/InlineMedia";
import { DataChart } from "./DataChart";
import { Markdown, type MentionMember } from "../../components/ui/Markdown";
import { Modal } from "../../components/ui/Modal";

const cx = scoped(base, controls, layout, panels);

/** Reports read best at full width, so they open in a wide dialog rather than the side panel. */
export function ArtifactReader({
  artifact,
  state,
  sources,
  members,
  artifacts,
  messages,
  steps,
  close,
  onFeedback,
  onReference,
  onSource,
  onArtifact,
  onOpenMedia,
  onOpenFile,
  onError,
}: {
  artifact: Artifact;
  state?: TaskArtifactState;
  sources: Source[];
  members?: MentionMember[];
  artifacts?: Artifact[];
  messages?: Pick<Message, "id" | "agent_name" | "role">[];
  steps?: Pick<Step, "id" | "agent_name" | "role">[];
  close: () => void;
  onFeedback: (value: "accepted" | "dismissed") => void;
  onReference: () => void;
  onSource: (id: string) => void;
  onArtifact?: (artifact: Artifact) => void;
  onOpenMedia?: (preview: MediaPreview) => void;
  onOpenFile?: (ref: FileRef) => void;
  onError: (error: unknown) => void;
}) {
  useLanguage();
  const [copied, setCopied] = useState(false);
  const artifactKey = `${artifact.id}:${artifact.version}`;
  const [fetchedSources, setFetchedSources] = useState<{
    key: string;
    items: Source[];
  }>({ key: "", items: [] });

  useEffect(() => {
    const knownIDs = new Set<string>([
      ...sources.map((s) => s.id),
      ...(artifact.files ?? []).map((f) => f.source_id),
    ]);
    const missingIDs = [
      ...new Set([
        ...(artifact.source_ids ?? []),
        ...(artifact.findings ?? []).flatMap((f) => f.source_ids ?? []),
      ]),
    ].filter((id) => id && !knownIDs.has(id));
    if (!missingIDs.length) return;
    let canceled = false;
    void Promise.all(
      missingIDs.map((id) => getSource(id).catch(() => null)),
    ).then((loaded) => {
      if (canceled) return;
      const valid = loaded.filter((item): item is Source => item !== null);
      setFetchedSources({ key: artifactKey, items: valid });
    });
    return () => {
      canceled = true;
    };
  }, [
    artifactKey,
    artifact.source_ids,
    artifact.findings,
    artifact.files,
    sources,
  ]);

  const mergedSources = useMemo(() => {
    const loaded =
      fetchedSources.key === artifactKey ? fetchedSources.items : [];
    if (!loaded.length) return sources;
    const seen = new Set(sources.map((s) => s.id));
    return [...sources, ...loaded.filter((s) => !seen.has(s.id))];
  }, [sources, fetchedSources, artifactKey]);

  const mediaContext = useMemo(
    () =>
      buildArtifactMediaContext(artifact, mergedSources, {
        includeAutoInline: autoInlineMediaEnabled(onOpenMedia),
      }),
    [artifact, mergedSources, onOpenMedia],
  );

  const knownArtifacts = artifacts?.length ? artifacts : [artifact];
  const findSource = (id: string) =>
    mediaContext.mediaSources.find((source) => source.id === id);
  const title = (id: string) =>
    findSource(id)?.title ??
    artifact.files?.find((file) => file.source_id === id)?.name ??
    id.slice(0, 8);
  const openSourceOrMedia = (id: string) => {
    const src = findSource(id);
    const kind = src ? sourceMediaKind(src) : null;
    if (src && kind && onOpenMedia) {
      const override = mediaContext.mediaUrls.get(src.id);
      const url = override?.src ?? sourceOriginalMediaURL(src.id);
      onOpenMedia({
        kind,
        src: url,
        title: src.title || src.path || id.slice(0, 8),
        downloadUrl: override?.downloadUrl ?? url,
        mimeType: src.media_type || undefined,
        sourceId: src.id,
        path: src.path || undefined,
      });
      return;
    }
    onSource(id);
  };
  const sourceButtons = (ids: string[] | null | undefined) =>
    (ids ?? []).length > 0 && (
      <div className={cx("source-links")}>
        {(ids ?? []).map((id) => (
          <button
            key={id}
            className={cx("small")}
            onClick={() => openSourceOrMedia(id)}
          >
            <Icon name="file" size={14} />
            {t(`打开来源：${title(id)}`, `Open source: ${title(id)}`)}
          </button>
        ))}
      </div>
    );
  const report = artifact.type === "research_report";
  const evidence = (
    <>
      {(artifact.findings ?? []).length > 0 && (
        <section className={cx("reader-section")}>
          <h3>{t("结构化发现", "Structured findings")}</h3>
          {(artifact.findings ?? []).map((finding, index) => (
            <article className={cx("finding")} key={index}>
              <h4>
                {finding.title}
                <span className={cx("role-chip")}>
                  {findingStatusLabel(finding.status)}
                </span>
                {finding.severity && (
                  <span className={cx("role-chip")}>
                    {t("影响：", "Impact: ")}
                    {severityLabel(finding.severity)}
                  </span>
                )}
              </h4>
              <Markdown
                text={finding.detail}
                members={members}
                threadID={artifact.thread_id}
                sources={mediaContext.mediaSources}
                visualSources={mediaContext.visualSources}
                mediaUrls={mediaContext.mediaUrls}
                artifacts={knownArtifacts}
                messages={messages}
                steps={steps}
                onOpenFile={onOpenFile}
                onOpenMedia={onOpenMedia}
                onOpenSource={onSource}
                onOpenArtifact={onArtifact}
              />
              {sourceButtons(finding.source_ids)}
            </article>
          ))}
        </section>
      )}
      {(artifact.limitations ?? []).length > 0 && (
        <section className={cx("reader-section")}>
          <h3>{t("限制", "Limitations")}</h3>
          <ul>
            {(artifact.limitations ?? []).map((limit, index) => (
              <li key={index}>{limit}</li>
            ))}
          </ul>
        </section>
      )}
    </>
  );
  return (
    <Modal title={artifact.title} close={close} wide>
      <div data-testid="artifact-detail">
        <div className={cx("reader-meta")}>
          <span className={cx("role-chip")}>
            {artifactTypeLabel(artifact.type)} · v{artifact.version}
          </span>
          {state && (
            <span className={cx("role-chip")}>
              {
                {
                  draft: t("初稿", "Draft"),
                  delivered: t("已交付", "Delivered"),
                  previous: t("历史版本", "Previous version"),
                }[state]
              }
            </span>
          )}
          <small>{formatDateTime(artifact.created_at)}</small>
        </div>
        <div className={cx("artifact-actions")}>
          <button
            type="button"
            className="cg-pill-btn primary"
            aria-pressed={artifact.feedback === "accepted"}
            onClick={() => onFeedback("accepted")}
          >
            <Icon name="check" size={14} />
            {artifact.feedback === "accepted"
              ? t("已接受", "Accepted")
              : t("接受", "Accept")}
          </button>
          <button
            type="button"
            className="cg-pill-btn"
            aria-pressed={artifact.feedback === "dismissed"}
            onClick={() => onFeedback("dismissed")}
          >
            {artifact.feedback === "dismissed"
              ? t("已搁置", "Dismissed")
              : t("搁置", "Dismiss")}
          </button>
          <button
            type="button"
            className="cg-pill-btn sapphire"
            onClick={onReference}
          >
            <Icon name="reply" size={14} />
            {t("引用后追问", "Quote & follow up")}
          </button>
          <button
            type="button"
            className="cg-pill-btn"
            onClick={() =>
              void navigator.clipboard
                .writeText(artifact.body)
                .then(() => {
                  setCopied(true);
                  setTimeout(() => setCopied(false), 1500);
                })
                .catch(onError)
            }
          >
            <Icon name="copy" size={14} />
            {copied ? t("已复制", "Copied") : t("复制", "Copy")}
          </button>
          <a
            className={`${cx("button")} cg-pill-btn`}
            href={`/api/v1/artifacts/${artifact.id}/versions/${artifact.version}/export`}
          >
            <Icon name="download" size={14} />
            {t("下载 Markdown", "Download Markdown")}
          </a>
        </div>
        {report && evidence}
        {state !== "draft" && mediaContext.downloadFiles.length > 0 && (
          <section
            className={cx("reader-section")}
            aria-label={t("交付文件", "Delivered files")}
          >
            <h3>{t("交付文件", "Delivered files")}</h3>
            <div className={cx("artifact-actions")}>
              {mediaContext.downloadFiles.map((file) => (
                <a
                  key={file.source_id}
                  className={cx("button")}
                  href={artifactFileURL(
                    artifact.id,
                    artifact.version,
                    file.source_id,
                  )}
                  download={file.name}
                >
                  <Icon name="download" size={14} />
                  {t(
                    `下载 ${file.name}（${Math.ceil(file.size / 1024)} KiB）`,
                    `Download ${file.name} (${Math.ceil(file.size / 1024)} KiB)`,
                  )}
                </a>
              ))}
            </div>
          </section>
        )}
        {artifact.type === "data_chart" ? (
          <DataChart source={artifact.body} />
        ) : (
          <Markdown
            text={artifact.body}
            members={members}
            threadID={artifact.thread_id}
            sources={mediaContext.mediaSources}
            visualSources={mediaContext.visualSources}
            mediaUrls={mediaContext.mediaUrls}
            artifacts={knownArtifacts}
            messages={messages}
            steps={steps}
            onOpenFile={onOpenFile}
            onOpenMedia={onOpenMedia}
            onOpenSource={onSource}
            onOpenArtifact={onArtifact}
          />
        )}
        {mediaContext.unmentionedMedia.length > 0 && (
          <section
            className={cx("reader-section")}
            aria-label={t("验收媒体预览", "Media deliverables")}
          >
            <h3>{t("验收媒体", "Media deliverables")}</h3>
            <MediaEvidenceStrip
              items={mediaContext.unmentionedMedia}
              showCaption
              onOpenMedia={onOpenMedia}
              testId="artifact-media-gallery"
              ariaLabel={t("验收媒体预览", "Media deliverables")}
            />
          </section>
        )}
        {!report && evidence}
        <section className={cx("reader-section")}>
          <h3>{t("捕获来源", "Captured sources")}</h3>
          {sourceButtons(artifact.source_ids) || (
            <p className={cx("muted")}>
              {t(
                "本产物没有引用来源。",
                "This deliverable does not reference any sources.",
              )}
            </p>
          )}
        </section>
        <p className={cx("muted")}>
          {t(
            "人工标记不改变成员原文或任务结果。",
            "Manual labels do not alter member replies or task outcomes.",
          )}
        </p>
      </div>
    </Modal>
  );
}
