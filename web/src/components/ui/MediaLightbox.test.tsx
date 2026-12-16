import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import type { MediaPreview } from "../../lib/fileRefs";
import { MediaLightbox } from "./MediaLightbox";
import { Modal } from "./Modal";

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
    this.setAttribute("open", "");
  };
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
    this.removeAttribute("open");
  };
});

afterEach(cleanup);

describe("MediaLightbox", () => {
  it("renders a frameless dialog with only the image and dismisses on image click, backdrop click, or Escape", () => {
    const close = vi.fn();
    render(
      <MediaLightbox
        preview={{
          kind: "image",
          src: "/api/v1/sources/src-1/original?inline=1",
          title: "home.png",
          downloadUrl: "/api/v1/sources/src-1/original",
        }}
        close={close}
      />,
    );

    const dialog = screen.getByTestId("media-lightbox");
    expect(dialog.tagName).toBe("DIALOG");
    expect(dialog).toHaveAttribute("open");
    expect(dialog.querySelector("h2")).toBeNull();

    const img = screen.getByAltText("home.png");
    expect(img).toHaveAttribute(
      "src",
      "/api/v1/sources/src-1/original?inline=1",
    );

    const downloadLink = screen.getByRole("link", { name: "下载原文件" });
    expect(downloadLink).toHaveAttribute(
      "href",
      "/api/v1/sources/src-1/original",
    );
    // Prevent jsdom's unimplemented navigation error while preserving click bubbling check.
    downloadLink.addEventListener("click", (event) => event.preventDefault(), {
      once: true,
    });
    fireEvent.click(downloadLink);
    expect(close).not.toHaveBeenCalled();

    fireEvent.click(img);
    expect(close).toHaveBeenCalledTimes(1);

    fireEvent.click(dialog);
    expect(close).toHaveBeenCalledTimes(2);

    const cancel = new Event("cancel", { cancelable: true });
    dialog.dispatchEvent(cancel);
    expect(cancel.defaultPrevented).toBe(true);
    expect(close).toHaveBeenCalledTimes(3);
  });

  it("renders a playable video whose clicks stay open while backdrop clicks dismiss it", () => {
    const close = vi.fn();
    render(
      <MediaLightbox
        preview={{
          kind: "video",
          src: "/api/v1/artifacts/art-1/versions/1/files/vid-1?inline=1",
          title: "demo.mp4",
          downloadUrl: "/api/v1/artifacts/art-1/versions/1/files/vid-1",
          mimeType: "video/mp4",
        }}
        close={close}
      />,
    );

    const dialog = screen.getByTestId("media-lightbox");
    const video = dialog.querySelector("video");
    expect(video).not.toBeNull();
    expect(video).toHaveAttribute("controls");
    expect(video).toHaveAttribute(
      "src",
      "/api/v1/artifacts/art-1/versions/1/files/vid-1?inline=1",
    );

    fireEvent.click(video!);
    expect(close).not.toHaveBeenCalled();

    fireEvent.pointerDown(video!);
    fireEvent.click(dialog);
    expect(close).not.toHaveBeenCalled();

    fireEvent.pointerDown(dialog);
    fireEvent.click(dialog);
    expect(close).toHaveBeenCalledTimes(1);
  });

  it("shows a concise alert message when media fails to load", () => {
    const close = vi.fn();
    render(
      <MediaLightbox
        preview={{
          kind: "video",
          src: "/api/v1/sources/missing/original?inline=1",
          title: "broken.mp4",
        }}
        close={close}
      />,
    );

    const dialog = screen.getByTestId("media-lightbox");
    const video = dialog.querySelector("video")!;
    fireEvent.error(video);
    expect(screen.getByRole("alert")).toHaveTextContent(/视频加载失败/);
  });

  it("renders nothing when preview is null", () => {
    const { container } = render(
      <MediaLightbox preview={null} close={vi.fn()} />,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it("stacks on top of an already-open Modal dialog without closing it", () => {
    function StackedHarness() {
      const [modalOpen, setModalOpen] = useState(true);
      const [preview, setPreview] = useState<MediaPreview | null>(null);
      return (
        <>
          {modalOpen && (
            <Modal title="交付报告" close={() => setModalOpen(false)} wide>
              <button
                type="button"
                onClick={() =>
                  setPreview({
                    kind: "image",
                    src: "/api/v1/sources/s1/original?inline=1",
                    title: "nested.png",
                  })
                }
              >
                打开预览
              </button>
            </Modal>
          )}
          {preview && (
            <MediaLightbox preview={preview} close={() => setPreview(null)} />
          )}
        </>
      );
    }

    render(<StackedHarness />);
    expect(screen.getByRole("heading", { name: "交付报告" })).toBeVisible();

    fireEvent.click(screen.getByRole("button", { name: "打开预览" }));
    const lightbox = screen.getByTestId("media-lightbox");
    expect(lightbox).toHaveAttribute("open");
    expect(screen.getByRole("heading", { name: "交付报告" })).toBeVisible();

    fireEvent.click(screen.getByAltText("nested.png"));
    expect(screen.queryByTestId("media-lightbox")).toBeNull();
    expect(screen.getByRole("heading", { name: "交付报告" })).toBeVisible();
  });
});
