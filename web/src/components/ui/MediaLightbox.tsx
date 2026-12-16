import { useEffect, useRef, useState } from "react";
import type { MediaPreview } from "../../lib/fileRefs";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import media from "../../styles/media.module.css";
import { Icon } from "./Icon";

const cx = scoped(media);

function MediaLightboxDialog({
  preview,
  close,
}: {
  preview: MediaPreview;
  close: () => void;
}) {
  useLanguage();
  const dialogRef = useRef<HTMLDialogElement>(null);
  const startedInsideMedia = useRef(false);
  const [loadError, setLoadError] = useState(false);

  useEffect(() => {
    setLoadError(false);
  }, [preview.src, preview.kind]);

  useEffect(() => {
    const dialog = dialogRef.current;
    const previous =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    const caret =
      previous instanceof HTMLTextAreaElement ||
      previous instanceof HTMLInputElement
        ? {
            start: previous.selectionStart,
            end: previous.selectionEnd,
            value: previous.value,
          }
        : undefined;
    dialog?.showModal();
    return () => {
      dialog?.close();
      previous?.focus({ preventScroll: true });
      if (
        caret &&
        caret.start !== null &&
        caret.end !== null &&
        (previous instanceof HTMLTextAreaElement ||
          previous instanceof HTMLInputElement)
      ) {
        const target = previous;
        const restoredStart = target.selectionStart;
        const restoredEnd = target.selectionEnd;
        const { start, end, value } = caret;
        queueMicrotask(() =>
          requestAnimationFrame(() => {
            if (document.activeElement !== target) return;
            if (target.value !== value) return;
            if (
              target.selectionStart !== restoredStart ||
              target.selectionEnd !== restoredEnd
            )
              return;
            target.setSelectionRange(start, end);
          }),
        );
      }
    };
  }, []);

  const title =
    preview.title ||
    (preview.kind === "video"
      ? t("视频预览", "Video preview")
      : t("图片预览", "Image preview"));

  return (
    <dialog
      ref={dialogRef}
      className={cx("media-lightbox")}
      data-testid="media-lightbox"
      aria-label={title}
      onCancel={(event) => {
        event.preventDefault();
        close();
      }}
      onPointerDown={(event) => {
        startedInsideMedia.current = event.target !== event.currentTarget;
      }}
      onClick={(event) => {
        const onBackdrop = event.target === event.currentTarget;
        const startedInside = startedInsideMedia.current;
        startedInsideMedia.current = false;
        if (onBackdrop && !startedInside) {
          close();
        }
      }}
    >
      <div
        className={cx("media-lightbox-actions")}
        onClick={(event) => event.stopPropagation()}
      >
        {preview.downloadUrl && (
          <a
            className={cx("media-lightbox-action")}
            href={preview.downloadUrl}
            download={preview.title || undefined}
            aria-label={t("下载原文件", "Download original")}
            title={t("下载原文件", "Download original")}
            onClick={(event) => event.stopPropagation()}
          >
            <Icon name="download" size={16} />
          </a>
        )}
        <button
          type="button"
          className={cx("media-lightbox-action")}
          aria-label={t("关闭预览", "Close preview")}
          title={t("关闭预览", "Close preview")}
          onClick={(event) => {
            event.stopPropagation();
            close();
          }}
        >
          <Icon name="close" size={18} />
        </button>
      </div>
      {loadError ? (
        <p
          className={cx("media-lightbox-error")}
          role="alert"
          onClick={(event) => event.stopPropagation()}
        >
          {preview.kind === "video"
            ? t(
                "视频加载失败，可能已被移动或无法访问。",
                "Failed to load video; it may have been moved or is unavailable.",
              )
            : t(
                "图片加载失败，可能已被移动或无法访问。",
                "Failed to load image; it may have been moved or is unavailable.",
              )}
        </p>
      ) : preview.kind === "video" ? (
        <video
          src={preview.src}
          controls
          autoPlay
          playsInline
          preload="metadata"
          aria-label={title}
          className={cx("media-lightbox-video")}
          onClick={(event) => event.stopPropagation()}
          onError={() => setLoadError(true)}
        />
      ) : (
        <img
          src={preview.src}
          alt={title}
          className={cx("media-lightbox-image")}
          onClick={(event) => {
            event.stopPropagation();
            close();
          }}
          onError={() => setLoadError(true)}
        />
      )}
    </dialog>
  );
}

export function MediaLightbox({
  preview,
  close,
}: {
  preview: MediaPreview | null;
  close: () => void;
}) {
  if (!preview) return null;
  return <MediaLightboxDialog preview={preview} close={close} />;
}
