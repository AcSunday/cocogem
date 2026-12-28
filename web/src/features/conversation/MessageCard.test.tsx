import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { MessageCard, rememberCursor } from "./MessageCard";
import type {
  Artifact,
  Message,
  MessageContentPage,
  Source,
  Step,
} from "../../api/client";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const message = (extra: Partial<Message> = {}): Message => ({
  id: "message",
  thread_id: "thread",
  run_id: "run",
  step_id: "step",
  agent_id: "agent",
  agent_name: "研究成员",
  role: "assistant",
  content: "消息预览",
  content_format: "chunks_v1",
  content_bytes: 90000,
  content_truncated: true,
  status: "completed",
  created_at: "2026-10-20T00:00:00Z",
  ...extra,
});

const page = (extra: Partial<MessageContentPage> = {}): MessageContentPage => ({
  message_id: "message",
  content_format: "chunks_v1",
  content: "第一页正文",
  content_bytes: 90000,
  content_truncated: true,
  has_more: true,
  next_cursor: "cursor-2",
  ...extra,
});

it("shows a short message without full-text controls", () => {
  render(
    <MessageCard
      message={message({
        content: "短回复",
        content_truncated: false,
        content_bytes: 9,
      })}
    />,
  );
  expect(screen.getByText("短回复")).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "展开全文" }),
  ).not.toBeInTheDocument();
});

it("shows the avatar supplied by the run snapshot or the name initial", () => {
  const avatar =
    "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==";
  const { container, rerender } = render(
    <MessageCard message={message()} avatar={avatar} />,
  );
  expect(container.querySelector("img")).toHaveAttribute("src", avatar);
  rerender(<MessageCard message={message()} avatar="not-allowed" />);
  expect(container.querySelector("img")).toBeNull();
  expect(screen.getByText("研")).toBeVisible();
  expect(container.querySelector('[aria-hidden="true"]')).not.toHaveTextContent(
    "not-allowed",
  );
});

it("colors default avatars by the displayed name rather than the member ID", () => {
  const { container, rerender } = render(<MessageCard message={message()} />);
  const avatar = container.querySelector('[aria-hidden="true"]');
  const originalClass = avatar?.className;
  expect(originalClass).toContain("avatar-tone-");
  expect(container.querySelector("article")).not.toHaveAttribute("style");
  rerender(<MessageCard message={message({ agent_id: "another-member" })} />);
  expect(container.querySelector('[aria-hidden="true"]')?.className).toBe(
    originalClass,
  );
  rerender(<MessageCard message={message({ agent_name: "新的称呼" })} />);
  expect(container.querySelector('[aria-hidden="true"]')?.className).not.toBe(
    originalClass,
  );
  expect(screen.getByText("新的称呼")).toBeVisible();
});

it("shows the model recorded by the message's own attempt", () => {
  const { rerender } = render(
    <MessageCard
      message={message({ model: "requested", resolved_model: "resolved" })}
    />,
  );
  expect(screen.getByText("研究成员")).toBeVisible();
  expect(screen.getByText("resolved")).toBeVisible();
  rerender(
    <MessageCard
      message={message({
        model: "legacy-requested",
        resolved_model: undefined,
      })}
    />,
  );
  expect(screen.getByText("legacy-requested")).toBeVisible();
});

it("labels default and unresolved models without claiming a resolved model", () => {
  const { rerender } = render(
    <MessageCard
      message={message({ model: "default", resolved_model: "cli-default" })}
    />,
  );
  expect(screen.getByText("CLI 默认模型")).toBeVisible();
  rerender(
    <MessageCard
      message={message({ model: "default", resolved_model: undefined })}
    />,
  );
  expect(screen.getByText("CLI 默认模型")).toBeVisible();
});

it("never shows a model for the user's own message", () => {
  render(
    <MessageCard
      message={message({
        role: "user",
        agent_name: "你",
        model: "default",
        resolved_model: "resolved",
      })}
    />,
  );
  expect(screen.getByText("你")).toBeVisible();
  expect(screen.queryByText("resolved")).not.toBeInTheDocument();
  expect(screen.queryByText("CLI 默认模型")).not.toBeInTheDocument();
});

it("replaces the current page while walking the full text, then keeps its state across rerenders", async () => {
  const fetcher = vi
    .fn()
    .mockResolvedValueOnce(Response.json(page()))
    .mockResolvedValueOnce(
      Response.json(
        page({
          content: "第二页正文",
          has_more: false,
          next_cursor: undefined,
        }),
      ),
    )
    .mockResolvedValueOnce(Response.json(page()));
  vi.stubGlobal("fetch", fetcher);
  const user = userEvent.setup();
  const { rerender } = render(<MessageCard message={message()} />);
  expect(screen.getByText("消息预览")).toBeVisible();
  expect(screen.getByText("全文 90000 字节 · 当前为部分预览")).toBeVisible();
  expect(document.body.textContent).not.toContain("chunks_v1");
  await user.click(screen.getByRole("button", { name: "展开全文" }));
  expect(await screen.findByText("第一页正文")).toBeVisible();
  expect(screen.queryByText("消息预览")).not.toBeInTheDocument();
  expect(fetcher.mock.calls[0][0]).toBe(
    "/api/v1/runs/run/messages/message/content?limit=8",
  );
  await user.click(screen.getByRole("button", { name: "查看下一页全文" }));
  expect(await screen.findByText("第二页正文")).toBeVisible();
  expect(screen.queryByText("第一页正文")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "查看下一页全文" })).toBeDisabled();
  expect(fetcher.mock.calls[1][0]).toContain("cursor=cursor-2");

  rerender(<MessageCard message={message({ content: "更新后的预览" })} />);
  expect(screen.getByText("第二页正文")).toBeVisible();
  expect(fetcher).toHaveBeenCalledTimes(2);

  await user.click(screen.getByRole("button", { name: "查看上一页全文" }));
  expect(await screen.findByText("第一页正文")).toBeVisible();
  expect(screen.queryByText("第二页正文")).not.toBeInTheDocument();
});

it("shows loading and retryable errors without exposing protocol fields", async () => {
  const fetcher = vi
    .fn()
    .mockRejectedValueOnce(new Error("读取失败"))
    .mockResolvedValueOnce(Response.json(page({ has_more: false })));
  vi.stubGlobal("fetch", fetcher);
  const user = userEvent.setup();
  render(<MessageCard message={message()} />);
  await user.click(screen.getByRole("button", { name: "展开全文" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("读取失败");
  expect(document.body.textContent).not.toContain("chunks_v1");
  await user.click(screen.getByRole("button", { name: "重新加载全文" }));
  expect(await screen.findByText("第一页正文")).toBeVisible();
});

it("retries the exact page that failed instead of reloading the previous page", async () => {
  const fetcher = vi
    .fn()
    .mockResolvedValueOnce(Response.json(page()))
    .mockRejectedValueOnce(new Error("第二页读取失败"))
    .mockResolvedValueOnce(
      Response.json(
        page({
          content: "第二页正文",
          has_more: false,
          next_cursor: undefined,
        }),
      ),
    );
  vi.stubGlobal("fetch", fetcher);
  const user = userEvent.setup();
  render(<MessageCard message={message()} />);
  await user.click(screen.getByRole("button", { name: "展开全文" }));
  await screen.findByText("第一页正文");
  await user.click(screen.getByRole("button", { name: "查看下一页全文" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("第二页读取失败");
  expect(screen.getByText("第一页正文")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "重新加载全文" }));
  expect(await screen.findByText("第二页正文")).toBeVisible();
  expect(screen.queryByText("第一页正文")).not.toBeInTheDocument();
  expect(fetcher).toHaveBeenCalledTimes(3);
  expect(fetcher.mock.calls[2][0]).toContain("cursor=cursor-2");
});

it("ignores a page that resolves after the card switched to another message", async () => {
  let releaseOld: (value: Response) => void = () => {};
  const oldPage = new Promise<Response>((resolve) => {
    releaseOld = resolve;
  });
  const fetcher = vi.fn((path: string) => {
    if (path.includes("/messages/old-message/")) return oldPage;
    return Promise.resolve(
      Response.json(page({ message_id: "new-message", content: "新消息正文" })),
    );
  });
  vi.stubGlobal("fetch", fetcher);
  const user = userEvent.setup();
  const { rerender } = render(
    <MessageCard message={message({ id: "old-message", content: "旧消息" })} />,
  );
  await user.click(screen.getByRole("button", { name: "展开全文" }));
  rerender(
    <MessageCard
      message={message({
        id: "new-message",
        run_id: "run-2",
        content: "新消息预览",
      })}
    />,
  );
  expect(screen.getByText("新消息预览")).toBeVisible();
  expect(screen.queryByRole("button", { name: "收起全文" })).toBeNull();
  await act(async () => {
    releaseOld(
      Response.json(page({ message_id: "old-message", content: "旧消息正文" })),
    );
    await oldPage;
  });
  await waitFor(() =>
    expect(screen.queryByText("旧消息正文")).not.toBeInTheDocument(),
  );
  expect(screen.queryByText("旧消息正文")).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "展开全文" }));
  expect(await screen.findByText("新消息正文")).toBeVisible();
  expect(fetcher).toHaveBeenCalledTimes(2);
});

it("offers the newest snapshot after appends without moving the reader there", async () => {
  const fetcher = vi
    .fn()
    .mockResolvedValueOnce(Response.json(page()))
    .mockResolvedValueOnce(
      Response.json(
        page({
          content: "第二页正文",
          has_more: false,
          next_cursor: undefined,
        }),
      ),
    )
    .mockResolvedValueOnce(
      Response.json(
        page({
          content: "最新快照首页",
          content_bytes: 120000,
          has_more: false,
        }),
      ),
    );
  vi.stubGlobal("fetch", fetcher);
  const user = userEvent.setup();
  const { rerender } = render(<MessageCard message={message()} />);
  await user.click(screen.getByRole("button", { name: "展开全文" }));
  await screen.findByText("第一页正文");
  await user.click(screen.getByRole("button", { name: "查看下一页全文" }));
  await screen.findByText("第二页正文");

  // The same message receives appended text; the open page stays put.
  rerender(
    <MessageCard
      message={message({ content_bytes: 120000, status: "completed" })}
    />,
  );
  expect(screen.getByText("第二页正文")).toBeVisible();
  expect(fetcher).toHaveBeenCalledTimes(2);
  await user.click(screen.getByRole("button", { name: "查看最新全文" }));
  expect(await screen.findByText("最新快照首页")).toBeVisible();
  expect(fetcher.mock.calls[2][0]).toBe(
    "/api/v1/runs/run/messages/message/content?limit=8",
  );
  expect(screen.getByText("第 1 页")).toBeVisible();
  expect(screen.queryByText("第二页正文")).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "查看最新全文" }),
  ).not.toBeInTheDocument();
});

it("bounds the retained cursor window while keeping absolute pages", () => {
  let stack = rememberCursor({ base: 0, items: [""] }, 0, "");
  for (let page = 1; page <= 100; page++)
    stack = rememberCursor(stack, page, `cursor-${page}`);
  expect(stack.items.length).toBeLessThanOrEqual(64);
  expect(stack.items.at(-1)).toBe("cursor-100");
  expect(stack.base).toBe(100 - stack.items.length + 1);
  // Jumping before the retained window resets it to that absolute page.
  expect(rememberCursor(stack, 10, "cursor-10")).toEqual({
    base: 10,
    items: ["cursor-10"],
  });
});

it("separates an empty reply still generating from one that ended empty", () => {
  const empty = { content: "", content_truncated: false, content_bytes: 0 };
  const { rerender } = render(
    <MessageCard message={message({ ...empty, status: "processing" })} />,
  );
  expect(screen.getByText("正在准备回复…")).toBeVisible();
  for (const status of ["interrupted", "canceled", "failed", "completed"]) {
    rerender(<MessageCard message={message({ ...empty, status })} />);
    expect(screen.queryByText("正在准备回复…")).not.toBeInTheDocument();
    expect(screen.getByText("本次回复没有正文。")).toBeVisible();
  }
});

it("marks content as still generating instead of presenting the preview as complete", () => {
  render(
    <MessageCard
      message={message({ status: "processing", content_bytes: 70000 })}
    />,
  );
  expect(screen.getByText("生成中")).toBeVisible();
  expect(screen.getByText("正在生成 · 已生成 70000 字节")).toBeVisible();
});

it("renders known @ mentions with the real profile and leaves unknown text alone", () => {
  const { container } = render(
    <MessageCard
      message={message({
        content: "请 @ragdoll 复核，@nobody 不需要。",
        content_bytes: 30,
        content_truncated: false,
      })}
      members={[
        {
          id: "agent",
          handle: "ragdoll",
          display_name: "布偶猫",
          aliases: ["布布"],
          role_description: "研究资料并核对证据。",
        },
      ]}
    />,
  );
  const mention = container.querySelector('span[tabindex="0"]');
  expect(mention).toHaveTextContent("@ragdoll");
  expect(screen.getByText(/@nobody/)).toBeVisible();
  expect(container.querySelectorAll('span[tabindex="0"]')).toHaveLength(1);
});

it("renders inline body image and hides strip when mentioned via markdown syntax even without separate sources prop", () => {
  const visualSources: Source[] = [
    {
      id: "vsrc-mentioned",
      workspace_id: "ws",
      thread_id: "th",
      run_id: "run",
      kind: "image",
      title: "screenshot.png",
      url: "",
      path: "/repo/worktree/captures/screenshot.png",
      start_line: 0,
      end_line: 0,
      sha256: "",
      content: "",
      truncated: false,
      captured_at: "2026-11-30T00:00:00Z",
      media_type: "image/png",
    },
  ];
  render(
    <MessageCard
      message={message({
        content: "验收截图如下：\n\n![验收截图](captures/screenshot.png)",
        content_truncated: false,
        content_bytes: 50,
      })}
      visualSources={visualSources}
      onOpenMedia={() => {}}
    />,
  );
  const inlineImg = screen.getByAltText("验收截图");
  expect(inlineImg).toHaveAttribute(
    "src",
    "/api/v1/sources/vsrc-mentioned/original?inline=1",
  );
  expect(screen.queryByTestId("visual-evidence-strip")).not.toBeInTheDocument();
});

it("keeps unrendered plain-text image in strip when onOpenMedia is absent", () => {
  const visualSources: Source[] = [
    {
      id: "vsrc-no-handler",
      workspace_id: "ws",
      thread_id: "th",
      run_id: "run",
      kind: "image",
      title: "result.png",
      url: "",
      path: "captures/result.png",
      start_line: 0,
      end_line: 0,
      sha256: "",
      content: "",
      truncated: false,
      captured_at: "2026-11-30T00:00:00Z",
      media_type: "image/png",
    },
  ];
  render(
    <MessageCard
      message={message({
        content: "如图 captures/result.png 所示。",
        content_truncated: false,
        content_bytes: 30,
      })}
      visualSources={visualSources}
    />,
  );
  const strip = screen.getByTestId("visual-evidence-strip");
  expect(strip.querySelector("img")).toHaveAttribute(
    "src",
    "/api/v1/sources/vsrc-no-handler/original?inline=1",
  );
});

it("inlines backtick paths and preview source IDs while keeping code-block and link-only images in strip", () => {
  const sBacktick: Source = {
    id: "vsrc-bt",
    workspace_id: "ws",
    thread_id: "th",
    run_id: "run",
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
  const sFence: Source = {
    ...sBacktick,
    id: "vsrc-fence",
    title: "fence.png",
    path: "captures/fence.png",
  };
  const sLink: Source = {
    ...sBacktick,
    id: "vsrc-link",
    title: "link.png",
    path: "captures/link.png",
  };
  const { container } = render(
    <MessageCard
      message={message({
        content: [
          "反引号 `captures/backtick_shot.png` 与预览 `src-preview-1` 均内联展示。",
          "",
          "链接 [查看](captures/link.png) 不吞图。",
          "",
          "```",
          "captures/fence.png",
          "```",
        ].join("\n"),
        content_truncated: false,
        content_bytes: 120,
      })}
      visualSources={[sBacktick, sPreview, sFence, sLink]}
      onOpenMedia={() => {}}
    />,
  );
  const strip = screen.getByTestId("visual-evidence-strip");
  const stripSrcs = [...strip.querySelectorAll("img")].map((img) =>
    img.getAttribute("src"),
  );
  expect(stripSrcs).toEqual([
    "/api/v1/sources/vsrc-fence/original?inline=1",
    "/api/v1/sources/vsrc-link/original?inline=1",
  ]);
  // All 4 images exist exactly once across body + strip (zero lost, zero duplicated).
  const allSrcs = [...container.querySelectorAll("img")].map((img) =>
    img.getAttribute("src"),
  );
  expect(allSrcs).toEqual([
    "/api/v1/sources/vsrc-bt/original?inline=1",
    "/api/v1/sources/src-preview-1/original?inline=1",
    "/api/v1/sources/vsrc-fence/original?inline=1",
    "/api/v1/sources/vsrc-link/original?inline=1",
  ]);
});

it("shows visual sources strip for images not mentioned in the body", () => {
  const visualSources: Source[] = [
    {
      id: "vsrc-unmentioned",
      workspace_id: "ws",
      thread_id: "th",
      run_id: "run",
      kind: "image",
      title: "unrelated.png",
      url: "",
      path: "captures/unrelated.png",
      start_line: 0,
      end_line: 0,
      sha256: "",
      content: "",
      truncated: false,
      captured_at: "2026-11-30T00:00:00Z",
      media_type: "image/png",
    },
  ];
  render(
    <MessageCard
      message={message({
        content: "正文没有提及该图片。",
        content_truncated: false,
        content_bytes: 20,
      })}
      visualSources={visualSources}
      onOpenMedia={() => {}}
    />,
  );
  expect(screen.getByTestId("visual-evidence-strip")).toBeInTheDocument();
});

it("shows only unmentioned images in strip when body mentions some without duplicating", () => {
  const mentioned: Source = {
    id: "vsrc-a",
    workspace_id: "ws",
    thread_id: "th",
    run_id: "run",
    kind: "image",
    title: "a.png",
    url: "",
    path: "/repo/captures/a.png",
    start_line: 0,
    end_line: 0,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-11-30T00:00:00Z",
    media_type: "image/png",
  };
  const unmentioned: Source = {
    ...mentioned,
    id: "vsrc-b",
    title: "b.png",
    path: "/repo/captures/b.png",
  };
  const { container } = render(
    <MessageCard
      message={message({
        content:
          "见 ![A图](captures/a.png)，再次提及 captures/a.png；B图未提及。",
        content_truncated: false,
        content_bytes: 40,
      })}
      visualSources={[mentioned, unmentioned]}
      onOpenMedia={() => {}}
    />,
  );
  const strip = screen.getByTestId("visual-evidence-strip");
  expect(strip).toBeInTheDocument();
  // Only b.png appears in strip; a.png rendered once inline in body.
  const stripImgs = strip.querySelectorAll("img");
  expect(stripImgs).toHaveLength(1);
  expect(stripImgs[0]).toHaveAttribute(
    "src",
    "/api/v1/sources/vsrc-b/original?inline=1",
  );
  const allImgs = container.querySelectorAll("img");
  expect(allImgs).toHaveLength(2);
  expect(allImgs[0]).toHaveAttribute(
    "src",
    "/api/v1/sources/vsrc-a/original?inline=1",
  );
});

it("shows a member step's tool activity above its reply but never on the user message", () => {
  const activity = <div data-testid="activity">读取 1 个文件</div>;
  const { rerender } = render(
    <MessageCard message={message()} activity={activity} />,
  );
  const slot = screen.getByTestId("activity");
  expect(slot).toBeVisible();
  // The activity sits before the reply body, inside the member message.
  expect(slot.nextElementSibling).toHaveTextContent("消息预览");

  rerender(
    <MessageCard
      message={message({ role: "user", agent_name: "你" })}
      activity={activity}
    />,
  );
  expect(screen.queryByTestId("activity")).not.toBeInTheDocument();
  expect(screen.getByText("消息预览")).toBeVisible();
});

it("renders corner audience badges for private, sealed blind, and unsealed blind messages while leaving public messages clean", () => {
  const members = [
    { id: "cat-a", handle: "ragdoll", display_name: "布偶猫" },
    { id: "referee", handle: "referee", display_name: "裁判" },
  ];
  const { rerender } = render(
    <MessageCard
      message={message({ audience: "public", content: "公共讨论" })}
      members={members}
    />,
  );
  expect(screen.queryByTestId("audience-badge")).not.toBeInTheDocument();

  rerender(
    <MessageCard
      message={message({
        audience: "private",
        visible_to: ["cat-a", "referee"],
        content: "第 1 晚查验结果",
      })}
      members={members}
    />,
  );
  expect(screen.getByTestId("audience-badge")).toHaveTextContent(
    "私密 · 仅 布偶猫、裁判 可见",
  );

  rerender(
    <MessageCard
      message={message({
        audience: "blind",
        visible_to: ["cat-a"],
        blind_batch_id: "blind:run:root",
        content: "独立研究草稿",
      })}
      members={members}
    />,
  );
  expect(screen.getByTestId("audience-badge")).toHaveTextContent("盲研暂封中");

  rerender(
    <MessageCard
      message={message({
        audience: "blind",
        visible_to: ["cat-a"],
        blind_batch_id: "blind:run:root",
        unsealed_at: "2026-12-09T06:00:00Z",
        content: "独立研究结论",
      })}
      members={members}
    />,
  );
  expect(screen.getByTestId("audience-badge")).toHaveTextContent("盲研已解封");
});

it("hydrates known internal refs in assistant replies but leaves user messages untouched", async () => {
  const user = userEvent.setup();
  const srcID = "550e8400-e29b-41d4-a716-446655440601";
  const artID = "660e8400-e29b-41d4-a716-446655440602";
  const memberID = "770e8400-e29b-41d4-a716-446655440603";
  const stepID = "990e8400-e29b-41d4-a716-446655440604";
  const src: Source = {
    id: srcID,
    workspace_id: "ws",
    thread_id: "thread",
    run_id: "run",
    kind: "file",
    title: "src/index.ts",
    url: "",
    path: "src/index.ts",
    start_line: 1,
    end_line: 20,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-12-01T00:00:00Z",
  };
  const art: Artifact = {
    id: artID,
    version: 3,
    revision: 1,
    thread_id: "thread",
    run_id: "run",
    step_id: stepID,
    type: "note",
    title: "设计纪要",
    body: "内容",
    findings: [],
    source_ids: [srcID],
    limitations: [],
    feedback: "unreviewed",
    feedback_at: "",
    created_at: "2026-12-01T00:00:00Z",
  };
  const member = {
    id: memberID,
    handle: "ragdoll",
    display_name: "布偶猫",
  };
  const step: Pick<Step, "id" | "agent_name" | "role"> = {
    id: stepID,
    agent_name: "布偶猫",
    role: "reviewer",
  };
  const onOpenSource = vi.fn();
  const onOpenArtifact = vi.fn();

  const { rerender } = render(
    <MessageCard
      message={message({
        content: `依据 source_id=${srcID}、${artID}@v3 与 task_id=${stepID}。`,
        content_truncated: false,
      })}
      members={[member]}
      sources={[src]}
      artifacts={[art]}
      steps={[step]}
      onOpenSource={onOpenSource}
      onOpenArtifact={onOpenArtifact}
    />,
  );

  await user.click(screen.getByRole("button", { name: "index.ts" }));
  expect(onOpenSource).toHaveBeenCalledWith(srcID);
  await user.click(screen.getByRole("button", { name: "设计纪要 · v3" }));
  expect(onOpenArtifact).toHaveBeenCalledWith(art);
  expect(screen.getByText("布偶猫 · 复核")).toBeVisible();

  rerender(
    <MessageCard
      message={message({
        role: "user",
        agent_name: "你",
        content: `请 @ragdoll 检查 ${srcID} 和 ${memberID}`,
        content_truncated: false,
      })}
      members={[member]}
      sources={[src]}
      artifacts={[art]}
      steps={[step]}
      onOpenSource={onOpenSource}
      onOpenArtifact={onOpenArtifact}
    />,
  );

  expect(screen.getByText("@ragdoll")).toBeVisible();
  expect(screen.queryByRole("button", { name: "index.ts" })).toBeNull();
  expect(screen.getByText(new RegExp(srcID))).toBeVisible();
  expect(screen.getByText(new RegExp(memberID))).toBeVisible();
});

it("renders unmentioned video sources as playable video cards in the visual evidence strip", () => {
  const onOpenMedia = vi.fn();
  const pauseSpy = vi
    .spyOn(HTMLMediaElement.prototype, "pause")
    .mockImplementation(() => {});
  const videoSource: Source = {
    id: "vsrc-video-1",
    workspace_id: "ws",
    thread_id: "th",
    run_id: "run",
    kind: "video",
    title: "checkout_demo.mp4",
    url: "",
    path: "outputs/checkout_demo.mp4",
    start_line: 0,
    end_line: 0,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-12-01T00:00:00Z",
    media_type: "video/mp4",
  };

  render(
    <MessageCard
      message={message({
        content: "录屏验收完成。",
        content_truncated: false,
        content_bytes: 20,
      })}
      visualSources={[videoSource]}
      onOpenMedia={onOpenMedia}
    />,
  );

  const strip = screen.getByTestId("visual-evidence-strip");
  const video = strip.querySelector("video");
  expect(video).not.toBeNull();
  expect(video).toHaveAttribute("controls");
  expect(video).toHaveAttribute(
    "src",
    "/api/v1/sources/vsrc-video-1/original?inline=1",
  );
  fireEvent.click(screen.getByRole("button", { name: "放大播放视频" }));
  expect(pauseSpy).toHaveBeenCalledTimes(1);
  expect(onOpenMedia).toHaveBeenCalledWith(
    expect.objectContaining({
      kind: "video",
      src: "/api/v1/sources/vsrc-video-1/original?inline=1",
      sourceId: "vsrc-video-1",
    }),
  );
  pauseSpy.mockRestore();
});

it("reads the full paged user prompt for copy and edit, preserving privacy and plan mode", async () => {
  const user = userEvent.setup();
  const copy = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
  const original = message({
    role: "user",
    audience: "private",
    visible_to: ["a"],
  });
  const edit = vi.fn();
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) =>
      Response.json(
        url.includes("cursor-2")
          ? page({ content: "第二页", has_more: false })
          : page(),
      ),
    ),
  );
  render(<MessageCard message={original} readOnly onEditMessage={edit} />);
  await user.click(screen.getByRole("button", { name: "复制消息" }));
  await waitFor(() => expect(copy).toHaveBeenCalledWith("第一页正文第二页"));
  await user.click(screen.getByRole("button", { name: "重新编辑" }));
  await waitFor(() =>
    expect(edit).toHaveBeenCalledWith(original, "第一页正文第二页", true),
  );
});

it("renders the final long response immediately even when a streaming preview is pending", () => {
  const text = "旧".repeat(4200);
  const view = (content: string, status: string) => (
    <MessageCard
      message={message({ content, content_truncated: false, status })}
    />
  );
  const { rerender } = render(view(text, "processing"));
  rerender(view(text + "刷新", "processing"));
  expect(screen.queryByText(/刷新$/)).toBeNull();
  rerender(view(text + "刷新完成", "completed"));
  expect(screen.getByText(/刷新完成$/)).toBeVisible();
});

it("keeps publishing a long preview across uninterrupted bursts", () => {
  vi.useFakeTimers();
  try {
    const text = "草".repeat(4300);
    const view = (i: number) => (
      <MessageCard
        message={message({
          content: text + i,
          content_truncated: false,
          status: "processing",
        })}
      />
    );
    const { rerender } = render(view(0));
    for (let i = 1; i <= 32; i++) {
      rerender(view(i));
      act(() => {
        vi.advanceTimersByTime(16);
      });
    }
    act(() => {
      vi.advanceTimersByTime(150);
    });
    expect(screen.getByText(/草32$/)).toBeVisible();
  } finally {
    vi.useRealTimers();
  }
});
