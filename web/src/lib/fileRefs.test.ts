import { describe, expect, it } from "vitest";
import {
  collectMentionedImageIds,
  collectMentionedMediaIds,
  findPlainTextImageMatches,
  findPlainTextMediaMatches,
  matchImageSource,
  matchMediaSource,
  mediaKindOf,
  resolveMarkdownMediaSrc,
  splitTextFileRefs,
  type MediaURLOverride,
} from "./fileRefs";
import type { Source } from "../api/client";

const makeSource = (
  id: string,
  path: string,
  kind = "image",
  title?: string,
  mediaType?: string,
): Source => ({
  id,
  workspace_id: "ws",
  thread_id: "th",
  run_id: "run",
  kind,
  title: title ?? (path.split("/").pop() ?? ""),
  url: "",
  path,
  start_line: 0,
  end_line: 0,
  sha256: "",
  content: "",
  truncated: false,
  captured_at: "2026-11-30T00:00:00Z",
  media_type:
    mediaType ??
    (kind === "image"
      ? "image/png"
      : kind === "video"
        ? "video/mp4"
        : "text/plain"),
});

describe("splitTextFileRefs", () => {
  it("matches standalone image filenames without requiring a line suffix", () => {
    const segments = splitTextFileRefs("请查看 standalone.png 与 captures/result.png");
    const files = segments.filter((s) => s.kind === "file").map((s) => s.value);
    expect(files).toEqual(["standalone.png", "captures/result.png"]);
  });

  it("does not misclassify library names or web URLs as local file refs", () => {
    const segments = splitTextFileRefs(
      "使用 Node.js 和 Next.js 访问 https://example.com/assets/logo.png 完成测试。",
    );
    const files = segments.filter((s) => s.kind === "file");
    expect(files).toEqual([]);
  });
});

describe("matchImageSource", () => {
  it("matches relative suffix against real view_image absolute source path", () => {
    const src = makeSource(
      "src-abs",
      "/repo/worktree/captures/abs_shot.png",
      "image",
      "abs_shot.png",
    );
    expect(matchImageSource("captures/abs_shot.png", [src])?.id).toBe("src-abs");
    expect(matchImageSource("./captures/abs_shot.png", [src])?.id).toBe("src-abs");
    expect(matchImageSource("abs_shot.png", [src])?.id).toBe("src-abs");
  });

  it("strips optional markdown title and angle brackets", () => {
    const src = makeSource("src-md", "captures/shot.png");
    expect(matchImageSource('<captures/shot.png>', [src])?.id).toBe("src-md");
    expect(matchImageSource('captures/shot.png "验收截图"', [src])?.id).toBe("src-md");
    expect(matchImageSource("captures/shot.png '预览'", [src])?.id).toBe("src-md");
  });

  it("refuses ambiguous bare basename when multiple distinct sources share it", () => {
    const s1 = makeSource("src-a", "/repo/a/home.png", "image", "home.png");
    const s2 = makeSource("src-b", "/repo/b/home.png", "image", "home.png");
    expect(matchImageSource("home.png", [s1, s2])).toBeUndefined();
    expect(matchImageSource("a/home.png", [s1, s2])?.id).toBe("src-a");
    expect(matchImageSource("b/home.png", [s1, s2])?.id).toBe("src-b");
  });

  it("matches preview_page source with empty path by source ID", () => {
    const preview = makeSource("src-preview-1", "", "image", "页面预览 首页");
    expect(matchImageSource("src-preview-1", [preview])?.id).toBe("src-preview-1");
  });
});

describe("findPlainTextImageMatches", () => {
  it("resolves numbered image refs in order while ignoring false-positive words", () => {
    const s1 = makeSource("src-1", "captures/one.png");
    const s2 = makeSource("src-2", "", "image", "页面预览 列表");
    const matches = findPlainTextImageMatches(
      "试图1次和地图1层不算；见图1与截图 2，还有 Figure 1 和图9。",
      [s1, s2],
      [s1, s2],
    );
    expect(matches.map((m) => m.source.id)).toEqual(["src-1", "src-2", "src-1"]);
  });
});

describe("collectMentionedImageIds", () => {
  it("returns empty set for empty text", () => {
    const src = makeSource("img-1", "captures/home.png");
    expect(collectMentionedImageIds("", [src]).size).toBe(0);
  });

  it("returns empty set when sources list is empty", () => {
    expect(collectMentionedImageIds("见 ![图](captures/home.png)", []).size).toBe(0);
  });

  it("returns empty set when text has no image reference", () => {
    const src = makeSource("img-2", "captures/x.png");
    expect(collectMentionedImageIds("纯文字内容，无图片提及。", [src]).size).toBe(0);
  });

  it("matches markdown image syntax by path, title, angle brackets, and ID", () => {
    const s1 = makeSource("img-3", "captures/home.png");
    const s2 = makeSource("img-4", "/repo/captures/screen.png", "image", "screen.png");
    const s3 = makeSource("src-uuid-abc", "captures/out.png");
    const ids = collectMentionedImageIds(
      '见 ![截图](<./captures/home.png> "首页") 与 ![屏](screen.png) 以及 ![图](src-uuid-abc)',
      [s1, s2, s3],
    );
    expect([...ids].sort()).toEqual(["img-3", "img-4", "src-uuid-abc"]);
  });

  it("matches plain-text paths, standalone filenames, backtick paths, and preview source IDs", () => {
    const s1 = makeSource("img-path", "captures/result.png");
    const s2 = makeSource("img-bare", "/repo/standalone.png", "image", "standalone.png");
    const s3 = makeSource("img-bt", "captures/backtick_shot.png");
    const s4 = makeSource("src-preview-1", "", "image", "页面预览 Home");
    const ids = collectMentionedImageIds(
      "如图 captures/result.png 和 standalone.png 所示，反引号 `captures/backtick_shot.png` 与 `src-preview-1` 均已核对。",
      [s1, s2, s3, s4],
    );
    expect([...ids].sort()).toEqual([
      "img-bare",
      "img-bt",
      "img-path",
      "src-preview-1",
    ]);
  });

  it("ignores image paths inside fenced code blocks, indented code, markdown links, and literal image syntax in inline code", () => {
    const s1 = makeSource("img-fence", "captures/fence.png");
    const s2 = makeSource("img-link", "captures/link.png");
    const s3 = makeSource("img-code-md", "captures/code_md.png");
    const s4 = makeSource("img-tilde", "captures/tilde.png");
    const text = [
      "```markdown",
      "![示例](captures/fence.png)",
      "captures/fence.png",
      "```",
      "",
      "~~~",
      "captures/tilde.png",
      "~~~",
      "",
      "查看 [截图链接](captures/link.png) 与 [captures/link.png](https://example.com) 及 [`captures/link.png`](https://example.com)。",
      "",
      "语法示例：`![图](captures/code_md.png)`。",
    ].join("\n");
    const ids = collectMentionedImageIds(text, [s1, s2, s3, s4]);
    expect(ids.size).toBe(0);
  });

  it("counts explicit markdown image inside a markdown link label", () => {
    const src = makeSource("img-linked", "captures/linked.png");
    const ids = collectMentionedImageIds(
      "[![预览](captures/linked.png)](https://example.com)",
      [src],
    );
    expect(ids.has("img-linked")).toBe(true);
  });

  it("respects includeAutoInline=false by counting only explicit markdown image syntax", () => {
    const s1 = makeSource("img-md", "captures/md.png");
    const s2 = makeSource("img-plain", "captures/plain.png");
    const s3 = makeSource("src-prev", "", "image", "页面预览");
    const ids = collectMentionedImageIds(
      "![图](captures/md.png) 以及 captures/plain.png 和 `src-prev` 与 图2",
      [s1, s2, s3],
      { includeAutoInline: false },
    );
    expect([...ids]).toEqual(["img-md"]);
  });

  it("does not match non-image file tokens", () => {
    const src = makeSource("src-go", "internal/api/handler.go", "file");
    const ids = collectMentionedImageIds(
      "修改了 internal/api/handler.go 文件",
      [src],
    );
    expect(ids.has("src-go")).toBe(false);
  });
});

describe("unified image & video media helpers", () => {
  it("classifies images, videos, and non-media consistently via mediaKindOf", () => {
    expect(mediaKindOf("image/png")).toBe("image");
    expect(mediaKindOf("captures/ui.webp")).toBe("image");
    expect(mediaKindOf("", "image")).toBe("image");
    expect(mediaKindOf("video/mp4")).toBe("video");
    expect(mediaKindOf("outputs/demo.webm?v=2")).toBe("video");
    expect(mediaKindOf("recording.mov")).toBe("video");
    expect(mediaKindOf("clip.m4v")).toBe("video");
    expect(mediaKindOf("walkthrough.ogv")).toBe("video");
    expect(mediaKindOf("", "video")).toBe("video");
    expect(mediaKindOf("docs/spec.md")).toBeNull();
    expect(mediaKindOf("application/pdf")).toBeNull();
  });

  it("parses standalone video filenames and relative video paths in plain prose", () => {
    const segments = splitTextFileRefs(
      "请查看 demo.mp4、outputs/ui-flow.webm 和 screen.mov 录屏结果。",
    );
    const files = segments.filter((s) => s.kind === "file").map((s) => s.value);
    expect(files).toEqual(["demo.mp4", "outputs/ui-flow.webm", "screen.mov"]);
  });

  it("matches video sources by path, basename, and source ID", () => {
    const vid = makeSource(
      "src-vid-1",
      "/repo/outputs/ui-flow.webm",
      "video",
      "ui-flow.webm",
      "video/webm",
    );
    expect(matchMediaSource("outputs/ui-flow.webm", [vid])?.id).toBe(
      "src-vid-1",
    );
    expect(matchMediaSource("ui-flow.webm", [vid])?.id).toBe("src-vid-1");
    expect(matchMediaSource("src-vid-1", [vid])?.id).toBe("src-vid-1");
  });

  it("resolves both image and video numbered refs independently", () => {
    const img = makeSource("src-img", "captures/home.png", "image");
    const vid1 = makeSource("src-vid-1", "outputs/flow.mp4", "video");
    const vid2 = makeSource("src-vid-2", "outputs/checkout.webm", "video");
    const matches = findPlainTextMediaMatches(
      "见图1、视频 1 与 录屏 2，还有 recording 1 和 video 2。",
      [img, vid1, vid2],
      [img, vid1, vid2],
    );
    expect(matches.map((m) => [m.kind, m.source.id])).toEqual([
      ["image", "src-img"],
      ["video", "src-vid-1"],
      ["video", "src-vid-2"],
      ["video", "src-vid-1"],
      ["video", "src-vid-2"],
    ]);
  });

  it("collects mentioned video IDs from explicit syntax, backticks, plain text, and numbered refs", () => {
    const v1 = makeSource("vid-md", "outputs/md.mp4", "video");
    const v2 = makeSource("vid-bt", "outputs/bt.webm", "video");
    const v3 = makeSource("vid-plain", "/repo/demo.mov", "video", "demo.mov");
    const v4 = makeSource("vid-num", "outputs/numbered.mp4", "video");
    const ids = collectMentionedMediaIds(
      "见 ![演示](outputs/md.mp4)、`outputs/bt.webm`、demo.mov 与 视频 4。",
      [v1, v2, v3, v4],
      { numberedSources: [v1, v2, v3, v4] },
    );
    expect([...ids].sort()).toEqual(["vid-bt", "vid-md", "vid-num", "vid-plain"]);
  });

  it("resolves markdown media URLs using mediaUrls overrides and thread raw fallbacks", () => {
    const vid = makeSource(
      "sf-vid",
      "demo.mp4",
      "video",
      "demo.mp4",
      "video/mp4",
    );
    const overrides = new Map<string, MediaURLOverride>([
      [
        "sf-vid",
        {
          src: "/api/v1/artifacts/art-1/versions/2/files/sf-vid?inline=1",
          downloadUrl: "/api/v1/artifacts/art-1/versions/2/files/sf-vid",
        },
      ],
    ]);

    expect(resolveMarkdownMediaSrc("demo.mp4", "th-1", [vid], overrides)).toEqual(
      {
        kind: "video",
        src: "/api/v1/artifacts/art-1/versions/2/files/sf-vid?inline=1",
        downloadUrl: "/api/v1/artifacts/art-1/versions/2/files/sf-vid",
        matchedSource: vid,
        cleanPath: "demo.mp4",
        mimeType: "video/mp4",
      },
    );

    expect(resolveMarkdownMediaSrc("outputs/walkthrough.webm", "th-1")).toEqual({
      kind: "video",
      src: "/api/v1/threads/th-1/file/raw?path=outputs%2Fwalkthrough.webm",
      downloadUrl: "/api/v1/threads/th-1/file/raw?path=outputs%2Fwalkthrough.webm",
      cleanPath: "outputs/walkthrough.webm",
    });

    expect(resolveMarkdownMediaSrc("javascript:alert(1)", "th-1")).toBeUndefined();
  });

  it("matches directory-prefixed media refs against a unique basename-only artifact file source without conflating distinct directories", () => {
    const bareArtifactImg = makeSource(
      "sf-bare-img",
      "home.png",
      "image",
      "home.png",
      "image/png",
    );
    const bareArtifactVid = makeSource(
      "sf-bare-vid",
      "demo.mp4",
      "video",
      "demo.mp4",
      "video/mp4",
    );
    expect(matchMediaSource("outputs/home.png", [bareArtifactImg])?.id).toBe(
      "sf-bare-img",
    );
    expect(matchMediaSource("outputs/demo.mp4", [bareArtifactVid])?.id).toBe(
      "sf-bare-vid",
    );

    const scopedImg = makeSource("src-a", "a/home.png", "image", "home.png");
    expect(matchMediaSource("b/home.png", [scopedImg])).toBeUndefined();
  });
});
