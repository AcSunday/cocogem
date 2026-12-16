import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { Markdown, type MentionMember } from "./Markdown";
import type { Artifact, Source } from "../../api/client";
import { setLanguage } from "../../lib/i18n";

afterEach(() => {
  cleanup();
  setLanguage("zh-CN");
  localStorage.clear();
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

it("reuses unchanged markup but refreshes reference labels, visibility, language and actions", () => {
  const id = "550e8400-e29b-41d4-a716-446655440901";
  const author = {
    id,
    agent_name: "研究员",
    role: "assistant",
    content: "初稿",
  };
  const text = "引用 " + id + " 和 `report.ts:2`";
  const open = vi.fn();
  const { rerender } = render(
    <Markdown text={text} messages={[author]} onOpenFile={open} />,
  );
  const file = screen.getByRole("button", { name: "report.ts:2" });
  file.focus();
  const updated = { ...author, content: "更新" };
  rerender(<Markdown text={text} messages={[updated]} onOpenFile={open} />);
  expect(file).toHaveFocus();
  expect(screen.getByText("研究员的回复")).toBeVisible();
  const currentOpen = vi.fn();
  rerender(
    <Markdown
      text={text}
      messages={[{ ...author, agent_name: "审核员" }]}
      onOpenFile={currentOpen}
    />,
  );
  expect(screen.getByText("审核员的回复")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "report.ts:2" }));
  expect(currentOpen).toHaveBeenCalledOnce();
  expect(open).not.toHaveBeenCalled();
  act(() => setLanguage("en"));
  expect(screen.getByText("审核员's reply")).toBeVisible();
  rerender(<Markdown text={text} messages={[]} onOpenFile={currentOpen} />);
  expect(screen.queryByText("审核员's reply")).toBeNull();
  expect(screen.getByText(/550e8400/)).toBeVisible();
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

it("leaves paths, packages and longer words plain beside a real mention", () => {
  const { container } = render(
    <Markdown
      members={members}
      text="请@ragdoll确认 /tmp/@ragdoll 和 @ragdoll/tools，解释 @布布的方式"
    />,
  );
  const mentions = [...container.querySelectorAll('span[tabindex="0"]')];
  expect(mentions.map((node) => node.textContent)).toEqual(["@ragdoll"]);
  expect(container).toHaveTextContent("请@ragdoll确认");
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
      onOpenMedia={(img) => openedImages.push(img)}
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
      onOpenMedia={() => {}}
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
      onOpenMedia={() => {}}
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
      onOpenMedia={() => {}}
      text={"说明 captures/home.png 与 图1：\n\n![首页](captures/home.png)"}
    />,
  );
  const imgs = container.querySelectorAll("img");
  expect(imgs).toHaveLength(1);
  expect(imgs[0]).toHaveAttribute("alt", "首页");
});

it("does not render plain-text image filename as inline image when onOpenMedia is absent", () => {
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
      onOpenMedia={(img) => openedImages.push(img)}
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

const UUID_SRC_CODE = "550e8400-e29b-41d4-a716-446655440101";
const UUID_SRC_IMG = "550e8400-e29b-41d4-a716-446655440102";
const UUID_ART = "660e8400-e29b-41d4-a716-446655440201";
const UUID_MEMBER = "770e8400-e29b-41d4-a716-446655440301";
const UUID_MSG = "880e8400-e29b-41d4-a716-446655440401";
const UUID_STEP = "990e8400-e29b-41d4-a716-446655440501";
const UUID_UNKNOWN = "ffffffff-ffff-4fff-8fff-ffffffffffff";
const KNOWN_SHA256 =
  "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90";
const GIT_SHA_40 = "deadbeef1234567890abcdef1234567890abcdef";

const uuidSource: Source = {
  id: UUID_SRC_CODE,
  workspace_id: "ws-1",
  thread_id: "th-1",
  run_id: "run-1",
  kind: "file",
  title: "web/src/components/ui/Markdown.tsx",
  url: "",
  path: "web/src/components/ui/Markdown.tsx",
  start_line: 10,
  end_line: 40,
  sha256: KNOWN_SHA256,
  content: "",
  truncated: false,
  captured_at: "2026-12-01T00:00:00Z",
};

const uuidImageSource: Source = {
  ...uuidSource,
  id: UUID_SRC_IMG,
  kind: "image",
  title: "首页视觉预览",
  path: "/repo/captures/home_preview.png",
  sha256: "",
  media_type: "image/png",
};

const uuidArtifact: Artifact = {
  id: UUID_ART,
  version: 2,
  revision: 1,
  thread_id: "th-1",
  run_id: "run-1",
  step_id: UUID_STEP,
  type: "research_report",
  title: "前端可读引用设计",
  body: "报告正文",
  findings: [],
  source_ids: [UUID_SRC_CODE],
  limitations: [],
  feedback: "unreviewed",
  feedback_at: "",
  created_at: "2026-12-01T00:00:00Z",
};

const uuidMember: MentionMember = {
  id: UUID_MEMBER,
  handle: "ragdoll",
  display_name: "布偶猫",
  role_description: "研究资料并核对证据。",
  avatar,
};

it("renders known UUIDs and SHA-256 hashes as readable interactive chips with full tooltip metadata", () => {
  const onOpenSource = vi.fn();
  const onOpenArtifact = vi.fn();

  const { container } = render(
    <Markdown
      sources={[uuidSource]}
      artifacts={[uuidArtifact]}
      members={[uuidMember]}
      messages={[{ id: UUID_MSG, agent_name: "布偶猫", role: "assistant" }]}
      steps={[{ id: UUID_STEP, agent_name: "布偶猫", role: "reviewer" }]}
      onOpenSource={onOpenSource}
      onOpenArtifact={onOpenArtifact}
      text={[
        `依据 source_id=${UUID_SRC_CODE}（摘要 \`${KNOWN_SHA256}\`，以及 sha256: \`a1b2c3d4\`）和 \`${UUID_ART}@v2\`，`,
        `由 agent_id=${UUID_MEMBER} 在 task_id=${UUID_STEP} 复核了 message_id=${UUID_MSG}。`,
      ].join("")}
    />,
  );

  const sourceButtons = screen.getAllByRole("button", { name: "Markdown.tsx" });
  expect(sourceButtons).toHaveLength(3);
  for (const button of sourceButtons) {
    expect(button).toHaveAttribute("title", expect.stringContaining(UUID_SRC_CODE));
    expect(button).toHaveAttribute("title", expect.stringContaining(KNOWN_SHA256));
  }
  fireEvent.click(sourceButtons[0]);
  expect(onOpenSource).toHaveBeenCalledWith(UUID_SRC_CODE);

  const artifactButton = screen.getByRole("button", {
    name: "前端可读引用设计 · v2",
  });
  expect(artifactButton).toHaveAttribute(
    "title",
    expect.stringContaining(`${UUID_ART}@2`),
  );
  fireEvent.click(artifactButton);
  expect(onOpenArtifact).toHaveBeenCalledWith(uuidArtifact);

  const mention = screen.getByText("@布偶猫");
  fireEvent.focus(mention);
  expect(screen.getByRole("tooltip")).toHaveTextContent("研究资料并核对证据。");

  const stepChip = screen.getByText("布偶猫 · 复核");
  expect(stepChip.tagName).toBe("SPAN");
  expect(stepChip).toHaveAttribute("title", expect.stringContaining(UUID_STEP));

  const msgChip = screen.getByText("布偶猫的回复");
  expect(msgChip.tagName).toBe("SPAN");
  expect(msgChip).toHaveAttribute("title", expect.stringContaining(UUID_MSG));

  expect(container.textContent).not.toContain("source_id=");
  expect(container.textContent).not.toContain("sha256:");
  expect(container.textContent).not.toContain("agent_id=");
  expect(container.textContent).not.toContain("task_id=");
  expect(container.textContent).not.toContain("message_id=");
  expect(container.textContent).not.toContain(UUID_SRC_CODE);
  expect(container.textContent).not.toContain(KNOWN_SHA256);

  act(() => setLanguage("en"));
  expect(screen.getByText("布偶猫 · Review")).toBeVisible();
  expect(screen.getByText("布偶猫's reply")).toBeVisible();
});

it("keeps fenced code blocks, indented code blocks, markdown links, unknown IDs, and git commits untouched", () => {
  const { container } = render(
    <Markdown
      sources={[uuidSource]}
      members={[uuidMember]}
      onOpenSource={vi.fn()}
      text={[
        `普通未知 ${UUID_UNKNOWN} 与提交 ${GIT_SHA_40} 和链接 [查看 ${UUID_SRC_CODE}](https://example.com/${UUID_SRC_CODE}) 与 [\`${UUID_SRC_CODE}\`](https://example.com/code)。`,
        "",
        "```",
        `source_id=${UUID_SRC_CODE}`,
        KNOWN_SHA256,
        "```",
        "",
        `    ${UUID_SRC_CODE}`,
      ].join("\n")}
    />,
  );

  expect(screen.queryByRole("button", { name: "Markdown.tsx" })).toBeNull();
  expect(container.textContent).toContain(UUID_UNKNOWN);
  expect(container.textContent).toContain(GIT_SHA_40);

  const links = screen.getAllByRole("link");
  expect(links).toHaveLength(2);
  expect(links[0]).toHaveAttribute("href", `https://example.com/${UUID_SRC_CODE}`);
  expect(links[1]).toHaveAttribute("href", "https://example.com/code");
  expect(links[1].querySelector("button")).toBeNull();

  const codeBlocks = [...container.querySelectorAll("pre code")];
  expect(codeBlocks).toHaveLength(2);
  expect(codeBlocks[0]).toHaveTextContent(UUID_SRC_CODE);
  expect(codeBlocks[0]).toHaveTextContent(KNOWN_SHA256);
  expect(codeBlocks[1]).toHaveTextContent(UUID_SRC_CODE);
});

it("lifts image UUID thumbnails while replacing the raw UUID in prose with a clickable image chip", () => {
  const onOpenMedia = vi.fn();
  const onOpenSource = vi.fn();

  const { container } = render(
    <Markdown
      threadID="th-1"
      sources={[uuidImageSource]}
      visualSources={[uuidImageSource]}
      onOpenMedia={onOpenMedia}
      onOpenSource={onOpenSource}
      text={`预览截图 source_id=\`${UUID_SRC_IMG}\` 已对齐。`}
    />,
  );

  const paragraph = container.querySelector("p");
  expect(paragraph).not.toBeNull();
  expect(paragraph?.textContent).not.toContain(UUID_SRC_IMG);
  expect(paragraph?.textContent).not.toContain("source_id=");

  const chip = screen.getByRole("button", { name: "home_preview.png" });
  expect(chip).toHaveAttribute("title", expect.stringContaining(UUID_SRC_IMG));
  fireEvent.click(chip);
  expect(onOpenMedia).toHaveBeenCalledTimes(1);
  expect(onOpenMedia.mock.calls[0]?.[0]?.sourceId).toBe(UUID_SRC_IMG);
  expect(onOpenMedia.mock.calls[0]?.[0]?.kind).toBe("image");
  expect(onOpenSource).not.toHaveBeenCalled();

  const gallery = paragraph?.nextElementSibling;
  expect(gallery?.tagName).toBe("DIV");
  const img = gallery?.querySelector("img");
  expect(img).toHaveAttribute(
    "src",
    `/api/v1/sources/${UUID_SRC_IMG}/original?inline=1`,
  );
});

it("renders markdown and plain-text videos as inline playable <video> cards and pauses before opening lightbox", () => {
  const opened: Array<{ kind: string; src: string; title: string; sourceId?: string }> = [];
  const pauseSpy = vi
    .spyOn(HTMLMediaElement.prototype, "pause")
    .mockImplementation(() => {});
  const videoSource: Source = {
    id: "src-vid-flow",
    workspace_id: "ws-1",
    thread_id: "th-1",
    run_id: "run-1",
    kind: "video",
    title: "flow.mp4",
    url: "",
    path: "/repo/outputs/flow.mp4",
    start_line: 0,
    end_line: 0,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-12-01T00:00:00Z",
    media_type: "video/mp4",
  };
  const { container } = render(
    <Markdown
      threadID="th-1"
      sources={[videoSource]}
      visualSources={[videoSource]}
      onOpenMedia={(preview) => opened.push(preview)}
      onOpenFile={() => {}}
      text={"演示录屏 outputs/flow.mp4 已录制完成。\n\n![操作演示](outputs/extra.webm)"}
    />,
  );

  const firstParagraph = container.querySelector("p");
  const gallery = firstParagraph?.nextElementSibling;
  expect(gallery?.tagName).toBe("DIV");
  const liftedVideo = gallery?.querySelector("video");
  expect(liftedVideo).not.toBeNull();
  expect(liftedVideo).toHaveAttribute("controls");
  expect(liftedVideo).toHaveAttribute(
    "src",
    "/api/v1/sources/src-vid-flow/original?inline=1",
  );

  expect(container.querySelector("img")).toBeNull();
  const videos = container.querySelectorAll("video");
  expect(videos).toHaveLength(2);
  expect(videos[1]).toHaveAttribute(
    "src",
    "/api/v1/threads/th-1/file/raw?path=outputs%2Fextra.webm",
  );

  const expandButtons = screen.getAllByRole("button", { name: "放大播放视频" });
  expect(expandButtons).toHaveLength(2);
  fireEvent.click(expandButtons[0]);
  expect(pauseSpy).toHaveBeenCalledTimes(1);
  expect(opened).toEqual([
    expect.objectContaining({
      kind: "video",
      src: "/api/v1/sources/src-vid-flow/original?inline=1",
      sourceId: "src-vid-flow",
    }),
  ]);
  pauseSpy.mockRestore();
});

it("falls back to onOpenFile or static span when source/artifact handlers are omitted, and respects resolveInternalRefs=false", () => {
  const onOpenFile = vi.fn();
  const { rerender } = render(
    <Markdown
      sources={[uuidSource]}
      artifacts={[uuidArtifact]}
      onOpenFile={onOpenFile}
      text={`参考 ${UUID_SRC_CODE} 与 ${UUID_ART}`}
    />,
  );

  const fileFallbackBtn = screen.getByRole("button", { name: "Markdown.tsx" });
  fireEvent.click(fileFallbackBtn);
  expect(onOpenFile).toHaveBeenCalledWith({
    path: "web/src/components/ui/Markdown.tsx",
    startLine: 10,
    endLine: 40,
    label: "Markdown.tsx",
  });

  const staticArtifact = screen.getByText("前端可读引用设计 · v2");
  expect(staticArtifact.tagName).toBe("SPAN");

  rerender(
    <Markdown
      sources={[uuidSource]}
      members={[uuidMember]}
      resolveInternalRefs={false}
      text={`请 @ragdoll 核对 ${UUID_SRC_CODE} 和 ${UUID_MEMBER}`}
    />,
  );
  expect(screen.getByText("@ragdoll")).toBeVisible();
  expect(screen.queryByRole("button", { name: "Markdown.tsx" })).toBeNull();
  expect(screen.getByText(new RegExp(UUID_SRC_CODE))).toBeVisible();
  expect(screen.getByText(new RegExp(UUID_MEMBER))).toBeVisible();
});
