import { describe, expect, it } from "vitest";
import {
  collectMentionedImageIds,
  findPlainTextImageMatches,
  matchImageSource,
  splitTextFileRefs,
} from "./fileRefs";
import type { Source } from "../api/client";

const makeSource = (
  id: string,
  path: string,
  kind = "image",
  title?: string,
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
  media_type: kind === "image" ? "image/png" : "text/plain",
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
