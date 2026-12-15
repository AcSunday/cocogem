import { useState } from "react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type {
  Agent,
  Event,
  Message,
  Run,
  Step,
  ThreadView,
} from "../../api/client";
import {
  GOD_PERSPECTIVE,
  visibleInPerspective,
  type Perspective,
} from "../../lib/visibility";
import { ConversationTimeline } from "./ConversationTimeline";
import { PerspectiveDock } from "./PerspectiveDock";

afterEach(cleanup);

const agents: Agent[] = [
  {
    id: "cat-a",
    workspace_id: "ws",
    display_name: "布偶猫",
    handle: "ragdoll",
    aliases: [],
    role_description: "",
    executor: "claude",
    model: "default",
    disabled: false,
    revision: 1,
  },
  {
    id: "cat-b",
    workspace_id: "ws",
    display_name: "缅因猫",
    handle: "mainecoon",
    aliases: [],
    role_description: "",
    executor: "claude",
    model: "default",
    disabled: false,
    revision: 1,
  },
  {
    id: "referee",
    workspace_id: "ws",
    display_name: "裁判",
    handle: "referee",
    aliases: [],
    role_description: "",
    executor: "claude",
    model: "default",
    disabled: false,
    revision: 1,
  },
];

function makeRun(id: string): Run {
  return {
    id,
    workspace_id: "ws",
    thread_id: "th",
    agents,
    status: "succeeded",
    created_at: "2026-12-09T05:00:00Z",
    finished_at: "2026-12-09T05:01:00Z",
    error: "",
    routing: {
      usage_known: false,
      model_call: false,
      input_tokens: 0,
      output_tokens: 0,
    },
  } as unknown as Run;
}

function makeMessage(
  overrides: Partial<Message> & Pick<Message, "id" | "run_id" | "content">,
): Message {
  return {
    thread_id: "th",
    step_id: "",
    role: "assistant",
    agent_id: "cat-a",
    agent_name: "布偶猫",
    status: "completed",
    content_bytes: overrides.content.length,
    content_truncated: false,
    audience: "public",
    created_at: "2026-12-09T05:00:10Z",
    ...overrides,
  };
}

function makeStep(
  overrides: Partial<Step> &
    Pick<Step, "id" | "run_id" | "agent_id" | "agent_name">,
): Step {
  return {
    role: "responder",
    instruction: "",
    status: "succeeded",
    attempt_count: 1,
    audience: "public",
    ...overrides,
  } as Step;
}

it("updates an expanded handoff when a referenced message in another turn changes", async () => {
  const runs = [makeRun("author"), makeRun("review")];
  const noop = () => {};
  const props = {
    runs,
    turns: runs.map((root) => ({ root, runs: [root] })),
    threadID: "th",
    workspaceID: "ws",
    agents,
    artifacts: [],
    stepsByRun: {
      review: [
        makeStep({
          id: "review-step",
          run_id: "review",
          agent_id: "cat-b",
          agent_name: "复核",
          context_refs: ["upstream"],
        }),
      ],
    },
    attemptsByRun: {},
    events: [],
    busy: false,
    active: false,
    connection: "",
    pendingPermissionCount: 0,
    messageCursor: "",
    messagePaging: false,
    onBrowseMessages: noop,
    onConvertToTask: noop,
    onRefreshThread: noop,
    onNavigateTask: noop,
    onSetModal: noop,
    onOpenArtifact: noop,
    onOpenSource: noop,
    onRetry: noop,
    onResume: noop,
  };
  const timeline = (content: string) => (
    <ConversationTimeline
      {...props}
      messages={[makeMessage({ id: "upstream", run_id: "author", content })]}
    />
  );
  const { rerender } = render(timeline("初稿正文"));
  await userEvent.click(
    screen.getByRole("list", { name: "协作任务" }).querySelector("summary")!,
  );
  const quote = await screen.findByText("初稿正文", {
    selector: "blockquote p",
  });
  expect(quote).toBeVisible();
  rerender(timeline("更新正文"));
  expect(
    screen.getByText("更新正文", { selector: "blockquote p" }),
  ).toBeVisible();
  expect(screen.queryByText("初稿正文")).toBeNull();
});

function TimelineHarness({
  events = [],
  pendingPermissionCount = 0,
}: {
  events?: Event[];
  pendingPermissionCount?: number;
} = {}) {
  const [perspective, setPerspective] = useState<Perspective>(GOD_PERSPECTIVE);
  const runPublic = events.length
    ? { ...makeRun("run-pub"), status: "running" }
    : makeRun("run-pub");
  const runPrivate = makeRun("run-priv");
  const runBlind = makeRun("run-blind");
  const runs = [runPublic, runPrivate, runBlind];

  const messages: Message[] = [
    makeMessage({
      id: "m-pub-user",
      run_id: "run-pub",
      role: "user",
      agent_id: "",
      agent_name: "你",
      content: "天亮了，请大家公开发言。",
      audience: "public",
    }),
    makeMessage({
      id: "m-pub-reply",
      run_id: "run-pub",
      agent_id: "referee",
      agent_name: "裁判",
      content: "所有人都可以看到这条公聊消息。",
      audience: "public",
    }),
    makeMessage({
      id: "m-priv-user",
      run_id: "run-priv",
      role: "user",
      agent_id: "",
      agent_name: "你",
      content: "布偶猫请单独查验 2 号身份。",
      audience: "private",
      visible_to: ["cat-a", "referee"],
    }),
    makeMessage({
      id: "m-priv-reply",
      run_id: "run-priv",
      agent_id: "cat-a",
      agent_name: "布偶猫",
      content: "私密查验结论：2 号是狼猫。",
      audience: "private",
      visible_to: ["cat-a", "referee"],
    }),
    makeMessage({
      id: "m-blind-sealed",
      run_id: "run-blind",
      agent_id: "cat-b",
      agent_name: "缅因猫",
      content: "盲研暂封草稿：仅缅因猫可见。",
      audience: "blind",
      visible_to: ["cat-b"],
      blind_batch_id: "blind:run-blind:sealed",
    }),
    makeMessage({
      id: "m-blind-unsealed",
      run_id: "run-blind",
      agent_id: "cat-a",
      agent_name: "布偶猫",
      content: "盲研已解封结论：全员可读。",
      audience: "blind",
      visible_to: ["cat-a"],
      blind_batch_id: "blind:run-blind:done",
      unsealed_at: "2026-12-09T05:05:00Z",
    }),
  ];

  const stepsByRun: Record<string, Step[]> = {
    "run-pub": [
      makeStep({
        id: "s-pub",
        run_id: "run-pub",
        agent_id: "referee",
        agent_name: "裁判",
      }),
    ],
    "run-priv": [
      makeStep({
        id: "s-priv",
        run_id: "run-priv",
        agent_id: "cat-a",
        agent_name: "布偶猫",
        audience: "private",
        visible_to: ["cat-a", "referee"],
      }),
    ],
    "run-blind": [
      makeStep({
        id: "s-blind-b",
        run_id: "run-blind",
        agent_id: "cat-b",
        agent_name: "缅因猫",
        audience: "blind",
        visible_to: ["cat-b"],
        blind_batch_id: "blind:run-blind:sealed",
      }),
      makeStep({
        id: "s-blind-a",
        run_id: "run-blind",
        agent_id: "cat-a",
        agent_name: "布偶猫",
        audience: "blind",
        visible_to: ["cat-a"],
        blind_batch_id: "blind:run-blind:done",
        unsealed_at: "2026-12-09T05:05:00Z",
      }),
    ],
  };

  const view = {
    thread: {
      id: "th",
      workspace_id: "ws",
      title: "狼人杀对局",
      agent_ids: agents.map((a) => a.id),
      coordinator_id: "referee",
      revision: 1,
      updated_at: "2026-12-09T05:05:00Z",
    },
    runs,
    messages: { items: messages, next_cursor: "" },
    sources: [],
    artifacts: [],
  } as unknown as ThreadView;

  const hiddenCount =
    perspective.kind === "god"
      ? 0
      : messages.reduce(
          (n, m) => n + (visibleInPerspective(m, perspective) ? 0 : 1),
          0,
        );

  return (
    <div>
      <ConversationTimeline
        view={view}
        runs={runs}
        turns={runs.map((root) => ({ root, runs: [root] }))}
        threadID="th"
        workspaceID="ws"
        agents={agents}
        perspective={perspective}
        artifacts={[]}
        messages={messages}
        stepsByRun={stepsByRun}
        attemptsByRun={{}}
        connection=""
        inspectedRun={events.length ? runPublic : undefined}
        events={events}
        busy={false}
        active={false}
        pendingPermissionCount={pendingPermissionCount}
        messageCursor=""
        messagePaging={false}
        onBrowseMessages={() => {}}
        onConvertToTask={() => {}}
        onRefreshThread={() => {}}
        onNavigateTask={() => {}}
        onSetModal={() => {}}
        onOpenArtifact={() => {}}
        onOpenSource={() => {}}
        onRetry={() => {}}
        onResume={() => {}}
      />
      <PerspectiveDock
        perspective={perspective}
        members={agents}
        hiddenCount={hiddenCount}
        onChange={setPerspective}
        onScrollTop={vi.fn()}
        onScrollBottom={vi.fn()}
      />
    </div>
  );
}

it("shows all messages in God view and projects private/blind visibility via the floating PerspectiveDock", async () => {
  const user = userEvent.setup();
  render(<TimelineHarness />);

  // Default God view displays public, private, sealed blind, and unsealed blind messages on one timeline.
  expect(screen.getByText("所有人都可以看到这条公聊消息。")).toBeVisible();
  expect(screen.getByText("私密查验结论：2 号是狼猫。")).toBeVisible();
  expect(screen.getByText("盲研暂封草稿：仅缅因猫可见。")).toBeVisible();
  expect(screen.getByText("盲研已解封结论：全员可读。")).toBeVisible();
  expect(screen.getByTestId("perspective-dock")).toHaveTextContent("视角");

  // Open the floating dock and select Public only (3 hidden).
  await user.click(
    screen.getByRole("button", { name: "切换查看视角或跳转位置" }),
  );
  await user.click(screen.getByRole("radio", { name: "仅看公开" }));
  expect(screen.getByTestId("perspective-dock")).toHaveTextContent(
    "仅看公开 · 隐藏 3 条",
  );
  expect(screen.getByText("所有人都可以看到这条公聊消息。")).toBeVisible();
  expect(screen.getByText("盲研已解封结论：全员可读。")).toBeVisible();
  expect(
    screen.queryByText("私密查验结论：2 号是狼猫。"),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByText("盲研暂封草稿：仅缅因猫可见。"),
  ).not.toBeInTheDocument();

  // Member cat-a sees public, its own private [cat-a, referee] messages, and unsealed blind, but NOT cat-b's sealed blind (1 hidden).
  await user.click(screen.getByRole("radio", { name: "布偶猫 视角" }));
  expect(screen.getByTestId("perspective-dock")).toHaveTextContent(
    "布偶猫 视角 · 隐藏 1 条",
  );
  expect(screen.getByText("私密查验结论：2 号是狼猫。")).toBeVisible();
  expect(screen.getByText("盲研已解封结论：全员可读。")).toBeVisible();
  expect(
    screen.queryByText("盲研暂封草稿：仅缅因猫可见。"),
  ).not.toBeInTheDocument();

  // Member cat-b sees public, its own sealed blind, and unsealed blind, but NOT cat-a's private turn (2 hidden).
  await user.click(screen.getByRole("radio", { name: "缅因猫 视角" }));
  expect(screen.getByTestId("perspective-dock")).toHaveTextContent(
    "缅因猫 视角 · 隐藏 2 条",
  );
  expect(screen.getByText("盲研暂封草稿：仅缅因猫可见。")).toBeVisible();
  expect(
    screen.queryByText("私密查验结论：2 号是狼猫。"),
  ).not.toBeInTheDocument();

  // One-click reset button on the floating pill restores God view.
  await user.click(screen.getByRole("button", { name: "返回上帝视角" }));
  expect(screen.getByTestId("perspective-dock")).toHaveTextContent("视角");
  expect(screen.getByText("私密查验结论：2 号是狼猫。")).toBeVisible();
  expect(screen.getByText("盲研暂封草稿：仅缅因猫可见。")).toBeVisible();
});

it("keeps pending calls in history without duplicating the composer queue", () => {
  const events = ["first", "second", "stale"].map((id, index): Event => ({
    schema_version: 1,
    run_id: "run-pub",
    seq: index + 1,
    type: "tool_started",
    occurred_at: "",
    step_id: "s-pub",
    agent_id: "referee",
    data: {
      tool_call_id: `call-${id}`,
      name: "write_file",
      status: "awaiting_permission",
      permission_request_id: id,
      normalized_resource_scope: `/example/${id}.txt`,
    },
  }));
  render(<TimelineHarness events={events} pendingPermissionCount={2} />);
  expect(screen.getByTestId("tool-activity")).toHaveTextContent("等待授权");
  expect(screen.queryByLabelText("等待授权的操作")).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /去处理授权/ })).toBeNull();
});
