import { useRef } from "react";
import type { MediaEvidenceItem } from "../../lib/artifactMedia";
import type { MediaPreview } from "../../lib/fileRefs";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import media from "../../styles/media.module.css";
import { Icon } from "./Icon";

const cx = scoped(media);

function toMediaPreview(item: MediaEvidenceItem): MediaPreview {
  return {
    kind: item.kind,
    src: item.src,
    title: item.title,
    ...(item.downloadUrl ? { downloadUrl: item.downloadUrl } : {}),
    ...(item.mimeType ? { mimeType: item.mimeType } : {}),
    ...(item.sourceId ? { sourceId: item.sourceId } : {}),
    ...(item.path ? { path: item.path } : {}),
  };
}

export function InlineImageThumb({
  item,
  variant = "inline",
  showCaption = false,
  onOpenMedia,
}: {
  item: MediaEvidenceItem;
  variant?: "inline" | "compact";
  showCaption?: boolean;
  onOpenMedia?: (preview: MediaPreview) => void;
}) {
  useLanguage();

  if (onOpenMedia) {
    return (
      <button
        type="button"
        className={cx("inline-image-thumb", `inline-media-${variant}`)}
        title={t(`点击放大查看：${item.title}`, `Inspect image: ${item.title}`)}
        onClick={() => onOpenMedia(toMediaPreview(item))}
      >
        <img src={item.src} alt={item.title} loading="lazy" />
        {showCaption && (
          <span className={cx("inline-media-caption")}>{item.title}</span>
        )}
      </button>
    );
  }

  return (
    <span className={cx("inline-image-static", `inline-media-${variant}`)}>
      <img src={item.src} alt={item.title} loading="lazy" />
      {showCaption && (
        <span className={cx("inline-media-caption")}>{item.title}</span>
      )}
    </span>
  );
}

export function InlineVideoCard({
  item,
  variant = "inline",
  showCaption = false,
  onOpenMedia,
}: {
  item: MediaEvidenceItem;
  variant?: "inline" | "compact";
  showCaption?: boolean;
  onOpenMedia?: (preview: MediaPreview) => void;
}) {
  useLanguage();
  const videoRef = useRef<HTMLVideoElement>(null);

  const expand = () => {
    videoRef.current?.pause();
    onOpenMedia?.(toMediaPreview(item));
  };

  return (
    <span className={cx("inline-video-card", `inline-media-${variant}`)}>
      <span className={cx("inline-video-stage")}>
        <video
          ref={videoRef}
          src={item.src}
          controls
          playsInline
          preload="metadata"
          aria-label={item.title}
        />
        {onOpenMedia && (
          <button
            type="button"
            className={cx("inline-video-expand")}
            aria-label={t("放大播放视频", "Expand video")}
            title={t("放大播放视频", "Expand video")}
            onClick={(event) => {
              event.stopPropagation();
              expand();
            }}
          >
            <Icon name="expand" size={14} />
          </button>
        )}
      </span>
      {showCaption &&
        (onOpenMedia ? (
          <button
            type="button"
            className={cx("inline-video-caption-btn")}
            title={t(
              `点击放大查看：${item.title}`,
              `Expand video: ${item.title}`,
            )}
            onClick={expand}
          >
            <span className={cx("inline-media-caption")}>{item.title}</span>
          </button>
        ) : (
          <span className={cx("inline-media-caption")}>{item.title}</span>
        ))}
    </span>
  );
}

export function MediaEvidenceStrip({
  items,
  variant = "inline",
  showCaption = false,
  onOpenMedia,
  testId,
  ariaLabel,
  className,
}: {
  items: MediaEvidenceItem[];
  variant?: "inline" | "compact";
  showCaption?: boolean;
  onOpenMedia?: (preview: MediaPreview) => void;
  testId?: string;
  ariaLabel?: string;
  className?: string;
}) {
  if (!items.length) return null;

  return (
    <div
      className={
        className
          ? `${cx("inline-media-strip")} ${className}`
          : cx("inline-media-strip")
      }
      data-testid={testId}
      aria-label={ariaLabel}
    >
      {items.map((item) => {
        const key = `${item.id}:${item.src}`;
        if (item.kind === "video") {
          return (
            <InlineVideoCard
              key={key}
              item={item}
              variant={variant}
              showCaption={showCaption}
              onOpenMedia={onOpenMedia}
            />
          );
        }
        return (
          <InlineImageThumb
            key={key}
            item={item}
            variant={variant}
            showCaption={showCaption}
            onOpenMedia={onOpenMedia}
          />
        );
      })}
    </div>
  );
}
