import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { Markdown, type MentionMember } from "./Markdown";
import type { Source } from "../../api/client";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});
const rect = (top: number, left: number, width: number, height: number) =>
  ({
    top,
    left,
    width,
    height,
    bottom: top + height,
    right: left + width,
  }) as unknown as DOMRect;
it("renders useful Markdown without executing raw HTML or unsafe links", () => {
  const { container } = render(
    <Markdown
      text={
        "# Report\n\n[Source](https://example.com)\n\n<script>alert(1)</script>\n\n[bad](javascript:alert(1))"
      }
    />,
  );
  expect(screen.getByRole("heading", { name: "Report" })).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Source" })).toHaveAttribute(
    "rel",
    "noopener noreferrer",
  );
  expect(container.querySelector("script")).toBeNull();
  expect(container.querySelector('[href^="javascript:"]')).toBeNull();
});

it("renders GFM tables, task lists and strikethrough from agent replies", () => {
  const { container } = render(
    <Markdown
      text={"| 公司 | 薪资 |\n| --- | --- |\n| DeBank | 30k |\n\n- [x] 已完成\n\n~~旧结论~~"}
    />,
  );
  expect(container.querySelector("table")).not.toBeNull();
  expect(screen.getByRole("cell", { name: "DeBank" })).toBeInTheDocument();
  expect(container.querySelector('input[type="checkbox"]')).not.toBeNull();
  expect(container.querySelector("del")).not.toBeNull();
});

const avatar = "data:image/png;base64,iVBORw0KGgo=";

const members: MentionMember[] = [
  {
    id: "ragdoll",
    handle: "ragdoll",
    display_name: "布偶猫",
    aliases: ["布布"],
    role_description: "研究资料并核对证据。",
    avatar,
  },
];

it("highlights only known member mentions and keeps code, links and emails intact", () => {
  const { container } = render(
    <Markdown
      members={members}
      text={
        "请 @ragdoll 和 @布布 复核，@unknown 保持普通。\n\n`@ragdoll`\n\n[资料 @ragdoll](https://example.com/@ragdoll)\n\nragdoll@example.com"
      }
    />,
  );
  const mentions = [...container.querySelectorAll('span[tabindex="0"]')];
  expect(mentions.map((node) => node.textContent)).toEqual([
    "@ragdoll",
    "@布布",
  ]);
  expect(screen.getByText(/@unknown 保持普通/)).toBeVisible();
  expect(container.querySelector("code")).toHaveTextContent("@ragdoll");
  expect(screen.queryByText("资料 @ragdoll")).not.toBeNull();
  expect(container.querySelectorAll('span[tabindex="0"]')).toHaveLength(2);
  const link = screen.getByRole("link", { name: "资料 @ragdoll" });
  expect(link).toHaveAttribute("href", "https://example.com/@ragdoll");
  expect(screen.getByText("ragdoll@example.com")).toBeVisible();
});

it("reveals the real member avatar, name, handle and role on hover or focus", () => {
  render(<Markdown members={members} text="请 @ragdoll 复核" />);
  const mention = screen.getByText("@ragdoll");
  expect(screen.queryByRole("tooltip")).toBeNull();
  fireEvent.focus(mention);
  const tooltip = screen.getByRole("tooltip");
  expect(tooltip).toHaveTextContent("布偶猫");
  expect(tooltip).toHaveTextContent("@ragdoll");
  expect(tooltip).toHaveTextContent("研究资料并核对证据。");
  expect(tooltip.querySelector("img")).toHaveAttribute("src", avatar);
  fireEvent.keyDown(mention, { key: "Escape" });
  expect(screen.queryByRole("tooltip")).toBeNull();
  fireEvent.mouseEnter(mention.parentElement as HTMLElement);
  expect(screen.getByRole("tooltip")).toBeVisible();
  fireEvent.mouseLeave(mention.parentElement as HTMLElement);
  expect(screen.queryByRole("tooltip")).toBeNull();
});

it("keeps the mention card in the viewport, flipping below and clamping at the edge", () => {
  const width = vi
    .spyOn(window, "innerWidth", "get")
    .mockReturnValue(1024);
  vi.spyOn(window, "innerHeight", "get").mockReturnValue(768);
  const anchor = { top: 300, left: 100 };
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(
    function (this: Element) {
      if (this.getAttribute("role") === "tooltip") return rect(0, 0, 200, 80);
      if (this.getAttribute("tabindex") === "0")
        return rect(anchor.top, anchor.left, 60, 20);
      return rect(0, 0, 0, 0);
    },
  );

  render(<Markdown members={members} text="请 @ragdoll 复核" />);
  const mention = screen.getByText("@ragdoll");
  fireEvent.focus(mention);
  const card = screen.getByRole("tooltip");
  expect(card.parentElement).toBe(document.body);
  expect(card.style.top).toBe("214px");
  expect(card.style.left).toBe("100px");

  // No room above the mention: the card flips below it.
  fireEvent.blur(mention);
  anchor.top = 20;
  fireEvent.focus(mention);
  expect(screen.getByRole("tooltip").style.top).toBe("46px");

  // A mention near the right edge pulls the card back inside the viewport.
  fireEvent.blur(mention);
  width.mockReturnValue(400);
  anchor.top = 300;
  anchor.left = 380;
  fireEvent.focus(mention);
  expect(screen.getByRole("tooltip").style.left).toBe("192px");
});

it("mentions render once inside nested bold and list items", () => {
  const { container } = render(
    <Markdown members={members} text={"- **@布偶猫** 复核\n- @ragdoll 研究"} />,
  );
  expect(container.querySelectorAll('span[tabindex="0"]')).toHaveLength(2);
  expect(container.querySelector('strong span[tabindex="0"]')).toHaveTextContent(
    "@布偶猫",
  );
});

it("renders a plain-text image filename as a lifted block image while preserving sentence readability", () => {
  const openedImages: Array<{ src: string; title: string; sourceId?: string }> = [];
  const source: Source = {
    id: "src-plain-img",
    workspace_id: "ws-1",
    thread_id: "th-1",
    run_id: "run-1",
    kind: "image",
    title: "result.png",
    url: "",
    path: "/repo/worktree/captures/result.png",
    start_line: 0,
    end_line: 0,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-11-30T00:00:00Z",
    media_type: "image/png",
  };
  const { container } = render(
    <Markdown
      threadID="th-1"
      sources={[source]}
      onOpenImage={(img) => openedImages.push(img)}
      onOpenFile={() => {}}
      text="如图 captures/result.png 所示，按钮已对齐。"
    />,
  );
  // Original sentence and file link stay intact in the paragraph.
  const paragraph = container.querySelector("p");
  expect(paragraph).not.toBeNull();
  expect(paragraph).toHaveTextContent("如图 captures/result.png 所示，按钮已对齐。");
  expect(paragraph?.querySelector("img")).toBeNull();
  // Lifted image card sits in the sibling gallery block immediately below.
  const gallery = paragraph?.nextElementSibling;
  expect(gallery?.tagName).toBe("DIV");
  const img = gallery?.querySelector("img");
  expect(img).not.toBeNull();
  expect(img).toHaveAttribute("alt", "captures/result.png");
  expect(img).toHaveAttribute(
    "src",
    "/api/v1/sources/src-plain-img/original?inline=1",
  );
  fireEvent.click(img!.closest("button")!);
  expect(openedImages).toHaveLength(1);
  expect(openedImages[0]?.title).toContain("result.png");
  expect(openedImages[0]?.sourceId).toBe("src-plain-img");
});

it("only inlines plain-text image paths that match real sources and leaves missing paths intact", () => {
  const source: Source = {
    id: "src-real",
    workspace_id: "ws-1",
    thread_id: "th-1",
    run_id: "run-1",
    kind: "image",
    title: "standalone.png",
    url: "",
    path: "/repo/captures/standalone.png",
    start_line: 0,
    end_line: 0,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-11-30T00:00:00Z",
    media_type: "image/png",
  };
  const { container } = render(
    <Markdown
      threadID="th-1"
      sources={[source]}
      onOpenImage={() => {}}
      onOpenFile={() => {}}
      text="未捕获路径 assets/missing_logo.png 不应伪造破损图；真实图 standalone.png 正常内联。"
    />,
  );
  const imgs = container.querySelectorAll("img");
  expect(imgs).toHaveLength(1);
  expect(imgs[0]).toHaveAttribute(
    "src",
    "/api/v1/sources/src-real/original?inline=1",
  );
  expect(
    screen.getByRole("button", { name: "assets/missing_logo.png" }),
  ).toBeInTheDocument();
});

it("lifts backtick paths, preview_page source IDs, and numbered refs inside lists while skipping code blocks and links, and deduplicates", () => {
  const sBacktick: Source = {
    id: "src-bt",
    workspace_id: "ws-1",
    thread_id: "th-1",
    run_id: "run-1",
    kind: "image",
    title: "backtick_shot.png",
    url: "",
    path: "/repo/captures/backtick_shot.png",
    start_line: 0,
    end_line: 0,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-11-30T00:00:00Z",
    media_type: "image/png",
  };
  const sPreview: Source = {
    ...sBacktick,
    id: "src-preview-1",
    title: "页面预览 首页",
    path: "",
  };
  const sFenceOnly: Source = {
    ...sBacktick,
    id: "src-fence",
    title: "fence_only.png",
    path: "captures/fence_only.png",
  };
  const sLinkOnly: Source = {
    ...sBacktick,
    id: "src-link",
    title: "link_only.png",
    path: "captures/link_only.png",
  };
  const { container } = render(
    <Markdown
      threadID="th-1"
      sources={[sBacktick, sPreview, sFenceOnly, sLinkOnly]}
      visualSources={[sBacktick, sPreview, sFenceOnly, sLinkOnly]}
      onOpenImage={() => {}}
      onOpenFile={() => {}}
      text={[
        "- 反引号路径 `captures/backtick_shot.png` 重复提及 captures/backtick_shot.png 与 图1",
        "- 预览截图 source `src-preview-1`",
        "",
        "链接 [查看](captures/link_only.png) 与 [captures/link_only.png](https://example.com) 不内联。",
        "",
        "```",
        "captures/fence_only.png",
        "![示例](captures/fence_only.png)",
        "```",
      ].join("\n")}
    />,
  );
  const imgs = [...container.querySelectorAll("img")];
  expect(imgs.map((el) => el.getAttribute("src"))).toEqual([
    "/api/v1/sources/src-bt/original?inline=1",
    "/api/v1/sources/src-preview-1/original?inline=1",
  ]);
  // Code chips remain intact in the list items.
  const listItems = container.querySelectorAll("li");
  expect(listItems[0]).toHaveTextContent("captures/backtick_shot.png");
  expect(listItems[0]?.querySelector("img")).toHaveAttribute(
    "src",
    "/api/v1/sources/src-bt/original?inline=1",
  );
  expect(listItems[1]?.querySelector("code")).toHaveTextContent("src-preview-1");
  expect(listItems[1]?.querySelector("img")).toHaveAttribute(
    "src",
    "/api/v1/sources/src-preview-1/original?inline=1",
  );
});

it("does not duplicate an image already rendered via explicit markdown syntax", () => {
  const source: Source = {
    id: "src-dedup",
    workspace_id: "ws-1",
    thread_id: "th-1",
    run_id: "run-1",
    kind: "image",
    title: "home.png",
    url: "",
    path: "/repo/captures/home.png",
    start_line: 0,
    end_line: 0,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-11-30T00:00:00Z",
    media_type: "image/png",
  };
  const { container } = render(
    <Markdown
      threadID="th-1"
      sources={[source]}
      visualSources={[source]}
      onOpenImage={() => {}}
      text={"说明 captures/home.png 与 图1：\n\n![首页](captures/home.png)"}
    />,
  );
  const imgs = container.querySelectorAll("img");
  expect(imgs).toHaveLength(1);
  expect(imgs[0]).toHaveAttribute("alt", "首页");
});

it("does not render plain-text image filename as inline image when onOpenImage is absent", () => {
  const source: Source = {
    id: "src-plain-img2",
    workspace_id: "ws-1",
    thread_id: "th-1",
    run_id: "run-1",
    kind: "image",
    title: "shot.png",
    url: "",
    path: "captures/shot.png",
    start_line: 0,
    end_line: 0,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-11-30T00:00:00Z",
    media_type: "image/png",
  };
  render(
    <Markdown
      threadID="th-1"
      sources={[source]}
      onOpenFile={() => {}}
      text="执行结果如下：captures/shot.png"
    />,
  );
  // Without onOpenImage, image inline is off; path rendered as file link button.
  expect(screen.queryByAltText("captures/shot.png")).toBeNull();
  expect(
    screen.getByRole("button", { name: "captures/shot.png" }),
  ).toBeInTheDocument();
});

it("parses file links, inline code paths, and local markdown images without breaking URLs or times", () => {
  const openedFiles: Array<{ path: string; startLine?: number; endLine?: number }> = [];
  const openedImages: Array<{ src: string; title: string }> = [];
  render(
    <Markdown
      threadID="th-1"
      sources={[
        {
          id: "src-img-1",
          workspace_id: "ws-1",
          thread_id: "th-1",
          run_id: "run-1",
          kind: "image",
          title: "home.png",
          url: "",
          path: "captures/home.png",
          start_line: 0,
          end_line: 0,
          sha256: "",
          content: "",
          truncated: false,
          captured_at: "2026-11-28T00:00:00Z",
          media_type: "image/png",
        },
      ]}
      onOpenFile={(ref) => openedFiles.push(ref)}
      onOpenImage={(img) => openedImages.push(img)}
      text={
        "请看 `internal/httpapi/thread_files.go:10-20` 和 [第5行](file:///repo/README.md#L5) 以及 src/app.tsx:42。\n\n" +
        "时间 10:30 访问 https://example.com/a.ts:12 保持原样。\n\n" +
        "![验收截图](captures/home.png)"
      }
    />,
  );

  fireEvent.click(screen.getByText("internal/httpapi/thread_files.go:10-20"));
  fireEvent.click(screen.getByRole("link", { name: "第5行" }));
  fireEvent.click(screen.getByRole("button", { name: "src/app.tsx:42" }));
  expect(openedFiles).toEqual([
    { path: "internal/httpapi/thread_files.go", startLine: 10, endLine: 20 },
    { path: "/repo/README.md", startLine: 5, label: "第5行" },
    { path: "src/app.tsx", startLine: 42 },
  ]);

  // Web URL stays a normal external link, not intercepted by onOpenFile.
  const webLink = screen.getByRole("link", { name: "https://example.com/a.ts:12" });
  expect(webLink).toHaveAttribute("target", "_blank");
  expect(screen.queryByRole("button", { name: "10:30" })).toBeNull();

  // Markdown image referencing a captured image source uses inline source URL & opens lightbox.
  const img = screen.getByAltText("验收截图");
  expect(img).toHaveAttribute("src", "/api/v1/sources/src-img-1/original?inline=1");
  fireEvent.click(img.closest("button")!);
  expect(openedImages).toHaveLength(1);
  expect(openedImages[0]?.title).toBe("验收截图");
});
