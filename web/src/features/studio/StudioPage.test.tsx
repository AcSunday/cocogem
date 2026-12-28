import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { CAT_PRESETS } from "../../lib/cats";
import { StudioPage } from "./StudioPage";
import { StudioCommand } from "./StudioCommand";
import { StudioScene } from "./StudioScene";
import { ROOM } from "./studioLayout";
import { settledMotion } from "./studioMotion";
import type { StudioSnapshot, Workspace } from "../../api/client";

const snapshot: StudioSnapshot = {
  workspace_id: "ws-1",
  workspace_name: "猫猫研究室",
  updated_at: "2026-11-22T12:00:00Z",
  threads: [
    {
      id: "th-1",
      title: "Fix auth token refresh race",
      status: "running",
      active_run_id: "run-1",
      pending_permissions: 1,
      updated_at: "2026-11-22T12:00:00Z",
    },
  ],
  agents: [
    {
      agent_id: "ag-1",
      display_name: "布偶猫",
      handle: "ragdoll",
      avatar: "cat:ragdoll",
      executor: "claude",
      model: "default",
      enabled: true,
      state: "researching",
      station: "research",
      thread_id: "th-1",
      thread_title: "Fix auth token refresh race",
      run_id: "run-1",
      step_id: "step-1",
      role: "research",
      activity_summary: "Inspecting refresh mutex",
    },
    {
      agent_id: "ag-2",
      display_name: "缅因猫",
      handle: "maine",
      avatar: "cat:maine",
      executor: "codex",
      model: "default",
      enabled: true,
      state: "waiting_permission",
      station: "gate",
      thread_id: "th-1",
      thread_title: "Fix auth token refresh race",
      run_id: "run-1",
      step_id: "step-2",
      role: "review",
      activity_summary: "git commit -m fix",
    },
    {
      agent_id: "ag-3",
      display_name: "橘猫",
      handle: "orange",
      avatar: "cat:orange",
      executor: "claude",
      model: "default",
      enabled: true,
      state: "idle",
      station: "idle",
      activity_summary: "",
    },
  ],
  relays: [
    {
      from_agent_id: "ag-1",
      to_agent_id: "ag-2",
      thread_id: "th-1",
      run_id: "run-1",
      step_id: "step-2",
      role: "review",
      status: "running",
    },
  ],
  pending_permissions: [
    {
      thread_title: "Fix auth token refresh race",
      agent_name: "缅因猫",
      request: {
        id: "perm-1",
        thread_id: "th-1",
        workspace_id: "ws-1",
        run_id: "run-1",
        step_id: "step-2",
        attempt_id: "att-1",
        member_id: "ag-2",
        member_name: "缅因猫",
        tool_call_id: "call-1",
        origin: "host",
        action: "execute",
        tool_name: "run_command",
        normalized_resource_scope: "/tmp/repo",
        arguments_digest: "abc",
        reason: "commit fix",
        operation_summary: "git commit -m fix",
        permission_epoch: 1,
        status: "pending",
        request_id: "req-1",
        revision: 1,
        created_at: "2026-11-22T12:00:00Z",
      },
    },
  ],
  artifacts: [
    {
      id: "art-1",
      version: 2,
      thread_id: "th-1",
      thread_title: "Fix auth token refresh race",
      run_id: "run-1",
      type: "report",
      title: "Auth Audit Report",
      created_at: "2026-11-22T12:00:00Z",
    },
  ],
};

const workspaces: Workspace[] = [
  {
    id: "ws-1",
    name: "猫猫研究室",
    description: "",
    root: "/tmp/repo",
    skill_ids: [],
    revision: 1,
    created_at: "2026-11-22T10:00:00Z",
  },
];

// jsdom lacks modal dialog methods. The browser suite exercises the native dialog.
const dialogPrototype = HTMLDialogElement.prototype;
const originalShowModal = dialogPrototype.showModal;
const originalClose = dialogPrototype.close;

function stubStudioFetch(data: StudioSnapshot = snapshot) {
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    if (url === "/api/v1/workspaces/ws-1/studio") {
      return Response.json(data);
    }
    if (
      url === "/api/v1/permission-requests/perm-1/decisions" &&
      init?.method === "POST"
    ) {
      return Response.json({
        ...data.pending_permissions[0].request,
        status: "allowed_once",
      });
    }
    return Response.json({});
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function stubReducedMotion(matches: boolean) {
  vi.stubGlobal(
    "matchMedia",
    vi.fn(() => ({
      matches,
      media: "(prefers-reduced-motion: reduce)",
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })),
  );
}

afterEach(() => {
  vi.useRealTimers();
  cleanup();
  vi.unstubAllGlobals();
  dialogPrototype.showModal = originalShowModal;
  dialogPrototype.close = originalClose;
});

it("sends a bare @ in Studio and still completes an explicit choice", async () => {
  const send = vi.fn(async () => true);
  render(
    <StudioCommand
      agents={snapshot.agents}
      sending={false}
      error=""
      onDismissError={vi.fn()}
      onSend={send}
    />,
  );
  const input = screen.getByLabelText("猫猫研发室指令输入框");
  const user = userEvent.setup();
  await user.type(input, "@{Enter}");
  expect(send).toHaveBeenCalledWith("@");
  await user.type(input, "@{ArrowUp}{Enter}");
  expect(input).toHaveValue("@orange ");
  await user.clear(input);
  await user.type(input, "@{Tab}");
  expect(input).toHaveValue("@ragdoll ");
  expect(send).toHaveBeenCalledOnce();
});

describe("StudioPage", () => {
  it("opens an accepted gem, reviews a gate request and dispatches a command", async () => {
    dialogPrototype.showModal = function () {
      this.open = true;
    };
    dialogPrototype.close = function () {
      this.open = false;
    };
    const fetchMock = stubStudioFetch();
    const onDispatch = vi.fn(async () => "th-2");
    const onOpenThread = vi.fn();

    render(
      <StudioPage
        workspaces={workspaces}
        workspaceID="ws-1"
        onWorkspace={vi.fn()}
        onOpenThread={onOpenThread}
        onDispatch={onDispatch}
      />,
    );

    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: /Auth Audit Report/ }),
    );
    expect(screen.getByText("Auth Audit Report")).toBeInTheDocument();
    expect(screen.getByText("git commit -m fix")).toBeInTheDocument();

    const scene = screen.getByRole("region", { name: "研发室场景" });
    const gatekeeper = within(scene).getByRole("button", { name: "缅因猫" });
    expect(gatekeeper).toHaveAttribute("data-pose", "alert");

    await user.click(screen.getByRole("button", { name: "审批" }));
    const approval = screen.getByRole("dialog", { name: "门禁审批" });
    expect(approval).toBeVisible();
    await user.click(screen.getByRole("button", { name: "仅本次允许" }));
    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        "/api/v1/permission-requests/perm-1/decisions",
        expect.objectContaining({ method: "POST" }),
      ),
    );

    const input = screen.getByLabelText("猫猫研发室指令输入框");
    await user.type(input, "@ragdoll 检查最新提交");
    await user.click(screen.getByRole("button", { name: "发送指令" }));
    await waitFor(() =>
      expect(onDispatch).toHaveBeenCalledWith(
        "@ragdoll 检查最新提交",
        undefined,
      ),
    );
  });

  it("shows happy pose and heart burst when petting, triggers combo on 3+ rapid pets, and moves idle cats via action chips", async () => {
    stubReducedMotion(true);
    stubStudioFetch();

    render(
      <StudioPage
        workspaces={workspaces}
        workspaceID="ws-1"
        onWorkspace={vi.fn()}
        onOpenThread={vi.fn()}
        onDispatch={vi.fn(async () => undefined)}
      />,
    );

    const user = userEvent.setup();
    const scene = screen.getByRole("region", { name: "研发室场景" });
    const ragdoll = await within(scene).findByRole("button", {
      name: "布偶猫",
    });
    expect(ragdoll).toHaveAttribute("data-seat", "deskRight");
    expect(ragdoll).toHaveAttribute("data-pose", "work");

    const deskProp = scene.querySelector('[data-prop="podULBench"]');
    expect(deskProp).toHaveAttribute("data-monitor", "active");
    expect(deskProp?.querySelector('[data-seat="deskRight"]')).toHaveAttribute(
      "data-monitor",
      "active",
    );
    expect(deskProp?.querySelector('[data-seat="desk"]')).toBeNull();

    await user.click(ragdoll);
    expect(ragdoll).toHaveAttribute("data-pose", "happy");
    expect(ragdoll).toHaveAttribute("data-seat", "deskRight");
    expect(screen.getByTestId("pet-hearts-ag-1").children).toHaveLength(3);

    expect(screen.queryByTestId("studio-status")).toBeNull();
    await user.click(screen.getByRole("button", { name: "展开研发室浮窗" }));
    await user.click(screen.getByRole("button", { name: "摸一摸" }));
    await user.click(screen.getByRole("button", { name: "摸一摸" }));
    expect(screen.getByTestId("pet-hearts-ag-1").children).toHaveLength(5);
    expect(screen.getByText("♥♥ 超开心~")).toBeInTheDocument();

    const orange = within(scene).getByRole("button", { name: "橘猫" });
    await user.click(orange);
    await user.click(screen.getByRole("button", { name: "展开研发室浮窗" }));
    await user.click(screen.getByRole("button", { name: "玩毛线" }));
    await waitFor(() => expect(orange).toHaveAttribute("data-pose", "play"));

    await user.click(screen.getByRole("button", { name: "打个盹" }));
    await waitFor(() => expect(orange).toHaveAttribute("data-pose", "nap"));

    await user.click(screen.getByRole("button", { name: "画白板" }));
    await waitFor(() => expect(orange).toHaveAttribute("data-pose", "board"));
  });

  it("clears a completed cat's celebration pose after 2400ms even when cats re-render mid-celebration", () => {
    vi.useFakeTimers();

    const completedAgent = {
      ...snapshot.agents[0],
      display_name: "煤球",
      state: "completed",
      station: "review",
      run_id: "run-99",
      step_id: "step-99",
    };
    const baseProps = {
      dustPuffs: [],
      expanded: false,
      relays: [],
      artifacts: [],
      permissionCount: 0,
      selectedAgentID: "",
      selectedArtifactID: "",
      reducedMotion: false,
      reactions: {},
      onSelectAgent: vi.fn(),
      onSelectArtifact: vi.fn(),
      onReviewPermission: vi.fn(),
      onSpotSelect: vi.fn(() => false),
    };

    const { rerender } = render(
      <StudioScene
        {...baseProps}
        cats={[
          {
            agent: completedAgent,
            cat: CAT_PRESETS[0],
            motion: settledMotion(ROOM.review),
          },
        ]}
      />,
    );

    const meiqiu = screen.getByRole("button", { name: "煤球" });
    expect(meiqiu).toHaveAttribute("data-pose", "happy");

    // Simulate rAF / 3s poll re-renders producing new `cats` arrays before the 2400ms timeout fires.
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    rerender(
      <StudioScene
        {...baseProps}
        cats={[
          {
            agent: { ...completedAgent },
            cat: CAT_PRESETS[0],
            motion: settledMotion(ROOM.review),
          },
        ]}
      />,
    );
    expect(meiqiu).toHaveAttribute("data-pose", "happy");

    act(() => {
      vi.advanceTimersByTime(1500);
    });
    expect(meiqiu).toHaveAttribute("data-pose", "work");
  });
});
