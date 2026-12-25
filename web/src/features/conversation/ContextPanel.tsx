import { useLayoutEffect, useRef, useState } from "react";
import {
  sourceOriginalMediaURL,
  type Artifact,
  type CandidateView,
  type Source,
} from "../../api/client";
import {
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
import settings from "../../styles/settings.module.css";
import {
  formatDateTime,
  latestSources,
  sourceKindLabel,
} from "../../lib/presentation";
import { ArtifactCard } from "./ArtifactCard";
import { CandidateChangesPanel } from "./CandidateChangesPanel";
import { Icon } from "../../components/ui/Icon";
import { InlineVideoCard } from "../../components/ui/InlineMedia";

const cx = scoped(base, controls, layout, panels, settings);

export type PanelTab = "changes" | "sources" | "artifacts";

/**
 * Right collaboration sidebar: pending code changes (when present), sources,
 * and artifacts. Tool activity lives in the conversation body (D08), so a
 * stale "tools" selection falls back to sources instead of leaving an empty panel.
 */
export function ContextPanel({
  open,
  close,
  tab,
  setTab,
  sources,
  source,
  sourceID,
  sourceLoading,
  onSource,
  onOpenFile,
  onOpenMedia,
  artifacts,
  onArtifact,
  candidates = [],
  candidateLocked = false,
  onApplyCandidate,
  onDiscardCandidate,
  onDiffCandidate,
  onExportCandidateBranch,
}: {
  open: boolean;
  close: () => void;
  tab: PanelTab;
  setTab: (tab: PanelTab) => void;
  sources: Source[];
  source?: Source;
  sourceID?: string;
  sourceLoading?: boolean;
  onSource: (source: Source | string) => void;
  onOpenFile?: (ref: FileRef) => void;
  onOpenMedia?: (preview: MediaPreview) => void;
  artifacts: Artifact[];
  onArtifact: (artifact: Artifact) => void;
  candidates?: CandidateView[];
  candidateLocked?: boolean;
  onApplyCandidate?: (item: CandidateView) => Promise<void>;
  onDiscardCandidate?: (item: CandidateView) => Promise<void>;
  onDiffCandidate?: (item: CandidateView) => Promise<string>;
  onExportCandidateBranch?: (item: CandidateView) => Promise<string>;
}) {
  useLanguage();
  const hasChanges =
    candidates.length > 0 && !!onApplyCandidate && !!onDiscardCandidate;
  const totalChangedFiles = candidates.reduce(
    (sum, item) => sum + (item.verification.changed_paths?.length ?? 0),
    0,
  );
  const tabs: [PanelTab, string][] = [
    ...(hasChanges
      ? ([["changes", t("变更", "Changes")]] as [PanelTab, string][])
      : []),
    ["sources", t("来源", "Sources")],
    ["artifacts", t("产物", "Deliverables")],
  ];
  const activeTab: PanelTab =
    tab === "changes" && hasChanges
      ? "changes"
      : tab === "artifacts"
        ? "artifacts"
        : "sources";
  const shownSources = latestSources(sources);
  const counts: Partial<Record<PanelTab, number>> = {
    changes: totalChangedFiles || candidates.length,
    sources: shownSources.length,
    artifacts: artifacts.length,
  };
  const tabsRef = useRef<HTMLDivElement>(null);
  const tabBtnRefs = useRef<Partial<Record<PanelTab, HTMLButtonElement | null>>>(
    {},
  );
  const [thumb, setThumb] = useState<{
    left: number;
    width: number;
    ready: boolean;
  }>({ left: 0, width: 0, ready: false });

  useLayoutEffect(() => {
    if (!open) return;
    const measure = () => {
      const container = tabsRef.current;
      const activeBtn = tabBtnRefs.current[activeTab];
      if (!container || !activeBtn) return;
      const cRect = container.getBoundingClientRect();
      const bRect = activeBtn.getBoundingClientRect();
      if (bRect.width <= 0) return;
      setThumb({
        left: bRect.left - cRect.left,
        width: bRect.width,
        ready: true,
      });
    };
    measure();
    const ro =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(measure)
        : null;
    if (tabsRef.current && ro) ro.observe(tabsRef.current);
    window.addEventListener("resize", measure);
    return () => {
      ro?.disconnect();
      window.removeEventListener("resize", measure);
    };
  }, [open, activeTab, tabs.length, counts.changes, counts.sources, counts.artifacts]);

  return (
    <aside
      className={cx(`context-panel ${open ? "open" : ""}`)}
      id="collaboration-panel"
      inert={!open}
      aria-label={t("协作资料", "Collaboration resources")}
    >
      <div className={cx("panel-head")}>
        <div
          ref={tabsRef}
          className={cx("panel-tabs")}
          role="tablist"
          aria-label={t("协作资料", "Collaboration resources")}
        >
          <span
            aria-hidden="true"
            className={cx("panel-tabs-thumb")}
            style={{
              width: thumb.width,
              transform: `translate3d(${thumb.left}px, 0, 0)`,
              opacity: thumb.ready ? 1 : 0,
            }}
          />
          {tabs.map(([key, name], index) => (
            <button
              key={key}
              ref={(el) => {
                tabBtnRefs.current[key] = el;
              }}
              type="button"
              role="tab"
              id={`tab-${key}`}
              aria-controls="context-panel"
              aria-selected={activeTab === key}
              tabIndex={activeTab === key ? 0 : -1}
              onClick={() => setTab(key)}
              onKeyDown={(event) => {
                const next = (
                  {
                    ArrowRight: (index + 1) % tabs.length,
                    ArrowLeft: (index + tabs.length - 1) % tabs.length,
                    Home: 0,
                    End: tabs.length - 1,
                  } as Record<string, number>
                )[event.key];
                if (next === undefined) return;
                event.preventDefault();
                setTab(tabs[next][0]);
                document.getElementById(`tab-${tabs[next][0]}`)?.focus();
              }}
            >
              {name}
              {counts[key] ? (
                <span className={`${cx("count")} tabular`}>{counts[key]}</span>
              ) : null}
            </button>
          ))}
        </div>
        <button
          type="button"
          className={cx("icon-button panel-close")}
          aria-label={t("关闭协作面板", "Close collaboration panel")}
          onClick={close}
        >
          <Icon name="close" size={16} />
        </button>
      </div>
      <div
        className={cx(
          "panel-body",
          activeTab === "changes" && "panel-body-changes",
        )}
        id="context-panel"
        role="tabpanel"
        aria-labelledby={`tab-${activeTab}`}
      >
        {activeTab === "changes" &&
          hasChanges &&
          onApplyCandidate &&
          onDiscardCandidate && (
            <CandidateChangesPanel
              items={candidates}
              locked={candidateLocked}
              onApply={onApplyCandidate}
              onDiscard={onDiscardCandidate}
              onDiff={onDiffCandidate}
              onExportBranch={onExportCandidateBranch}
              onOpenFile={onOpenFile}
            />
          )}
        {activeTab === "sources" && (
          <>
            {!shownSources.length && (
              <p className={cx("panel-empty")}>
                {t(
                  "成员读取资料后，来源会出现在这里。",
                  "Sources read by team members will appear here.",
                )}
              </p>
            )}
            {shownSources.map((item) => (
              <button
                className={cx(
                  `source-card ${sourceID === item.id ? "selected" : ""}`,
                )}
                key={item.id}
                aria-pressed={sourceID === item.id}
                onClick={() => onSource(item)}
              >
                <span className={cx("card-kicker")}>
                  <Icon
                    name={
                      item.kind === "video"
                        ? "play"
                        : item.kind === "file" ||
                            item.kind === "native_file" ||
                            item.kind === "diff" ||
                            item.kind === "test" ||
                            item.kind === "image"
                          ? "file"
                          : "globe"
                    }
                    size={12}
                  />
                  {sourceKindLabel(item)}
                </span>
                <strong>{item.title}</strong>
                <small>{item.path || item.url}</small>
              </button>
            ))}
            {sourceLoading && (
              <p className={cx("muted")} role="status">
                {t("正在读取来源正文…", "Loading source content…")}
              </p>
            )}
            {source && (
              <section
                data-testid="source-detail"
                className={cx("source-detail")}
              >
                <h3>{source.title}</h3>
                <small>
                  {formatDateTime(source.captured_at)}
                  {source.path &&
                    source.end_line > 0 &&
                    t(
                      ` · 第 ${source.start_line}–${source.end_line} 行`,
                      ` · Lines ${source.start_line}–${source.end_line}`,
                    )}
                  {source.kind === "test" &&
                    ` · exit ${
                      source.timed_out
                        ? t("超时", "timed out")
                        : (source.exit_code ?? 0)
                    }`}
                </small>
                {(() => {
                  const mediaKind = sourceMediaKind(source);
                  const mediaURL = mediaKind
                    ? sourceOriginalMediaURL(source.id)
                    : "";
                  const mediaTitle =
                    source.title ||
                    source.path ||
                    (mediaKind === "video"
                      ? t("视频证据", "Video evidence")
                      : t("视觉证据", "Visual evidence"));
                  return (
                    <>
                      {source.path && onOpenFile && (
                        <div className={cx("source-actions")}>
                          <button
                            type="button"
                            className={cx("ghost", "compact")}
                            onClick={() =>
                              onOpenFile({
                                path: source.path,
                                startLine:
                                  source.start_line > 0
                                    ? source.start_line
                                    : undefined,
                                endLine:
                                  source.end_line > 0
                                    ? source.end_line
                                    : undefined,
                                tab: source.kind === "diff" ? "diff" : "file",
                              })
                            }
                          >
                            {source.kind === "diff"
                              ? t("打开完整 Diff", "Open full diff")
                              : t("打开完整文件", "Open file")}
                          </button>
                        </div>
                      )}
                      {mediaKind === "image" ? (
                        <button
                          type="button"
                          className={cx("source-image-preview")}
                          onClick={() =>
                            onOpenMedia?.({
                              kind: "image",
                              src: mediaURL,
                              title: mediaTitle,
                              downloadUrl: mediaURL,
                              mimeType: source.media_type || undefined,
                              sourceId: source.id,
                              path: source.path || undefined,
                            })
                          }
                        >
                          <img src={mediaURL} alt={mediaTitle} />
                        </button>
                      ) : mediaKind === "video" ? (
                        <InlineVideoCard
                          item={{
                            id: source.id,
                            kind: "video",
                            src: mediaURL,
                            title: mediaTitle,
                            downloadUrl: mediaURL,
                            mimeType: source.media_type || undefined,
                            sourceId: source.id,
                            path: source.path || undefined,
                          }}
                          variant="inline"
                          onOpenMedia={onOpenMedia}
                        />
                      ) : (
                        <pre className={cx("pre")} tabIndex={0}>
                          {source.content}
                        </pre>
                      )}
                    </>
                  );
                })()}
                {source.truncated && (
                  <p className={cx("muted")}>
                    {t("内容已截断。", "Content truncated.")}
                  </p>
                )}
                {source.sha256 && (
                  <small title={source.sha256}>
                    SHA-256 {source.sha256.slice(0, 12)}…
                  </small>
                )}
              </section>
            )}
          </>
        )}
        {activeTab === "artifacts" && (
          <>
            {!artifacts.length && (
              <p className={cx("panel-empty")}>
                {t(
                  "协作生成的纪要和报告会出现在这里。",
                  "Summaries and reports produced during collaboration will appear here.",
                )}
              </p>
            )}
            {artifacts.map((item) => (
              <ArtifactCard
                key={`${item.id}:${item.version}`}
                artifact={item}
                onOpen={onArtifact}
              />
            ))}
          </>
        )}
      </div>
    </aside>
  );
}
