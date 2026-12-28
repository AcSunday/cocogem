import {
  act,
  cleanup,
  render,
  renderHook,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { ToolPermissionRequest } from "../../api/client";
import {
  PermissionDecision,
  resetDecisionKeys,
  resetDecisionState,
  submitPermissionDecision,
  usePermissionRequests,
} from "./PermissionDecision";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  resetDecisionKeys();
  resetDecisionState();
});

const permission = (
  id: string,
  overrides: Partial<ToolPermissionRequest> = {},
): ToolPermissionRequest => ({
  id,
  thread_id: "thread-a",
  workspace_id: "ws",
  run_id: "run",
  step_id: "step",
  attempt_id: "attempt",
  member_id: "member",
  tool_call_id: `call-${id}`,
  origin: "host",
  action: "write",
  tool_name: "write_file",
  normalized_resource_scope: "/project/a.md",
  arguments_digest: "digest",
  reason: "reason",
  permission_epoch: 1,
  status: "pending",
  request_id: "",
  revision: 1,
  created_at: "2026-11-08T00:00:00Z",
  ...overrides,
});

/**
 * The queue is served by the REAL `threadPermissionRequests` client function, so
 * stub `fetch` (the layer below `api`) to control per-thread responses. A `api`
 * mock would bypass that function entirely.
 */
function stubServer(
  routes: Record<string, () => Promise<ToolPermissionRequest[]>>,
) {
  const fetch = vi.fn(async (path: string) => {
    for (const [needle, load] of Object.entries(routes))
      if (path.includes(needle)) return Response.json({ items: await load() });
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

it("closing a single request keeps it pending and lets it be reopened", async () => {
  stubServer({ "thread-a": async () => [permission("one")] });
  const { result } = renderHook(() => usePermissionRequests("thread-a"));
  await waitFor(() => expect(result.current.current?.id).toBe("one"));
  act(() => result.current.dismiss());
  // No active card and no decision; the request is still pending.
  expect(result.current.deferred).toBe(true);
  expect(result.current.pending.map((item) => item.id)).toEqual(["one"]);
  act(() => result.current.review("one", document.createElement("button")));
  expect(result.current.current?.id).toBe("one");
});

it("closing every one of several requests shows no active card", async () => {
  stubServer({
    "thread-a": async () => [permission("one"), permission("two")],
  });
  const { result } = renderHook(() => usePermissionRequests("thread-a"));
  await waitFor(() => expect(result.current.pending).toHaveLength(2));
  expect(result.current.current?.id).toBe("one");
  act(() => result.current.dismiss());
  // The second one is not promoted automatically; it stays pending but hidden.
  expect(result.current.deferred).toBe(true);
  expect(result.current.pending.map((item) => item.id)).toEqual(["one", "two"]);
  act(() => result.current.review("one", document.createElement("button")));
  expect(result.current.current?.id).toBe("one");
});

it("a late response for the previous thread never fills the new queue", async () => {
  let releaseA!: (value: ToolPermissionRequest[]) => void;
  const pendingA = new Promise<ToolPermissionRequest[]>(
    (resolve) => (releaseA = resolve),
  );
  stubServer({
    "thread-a": () => pendingA,
    "thread-b": async () => [permission("b", { thread_id: "thread-b" })],
  });
  const { result, rerender } = renderHook(
    ({ threadID }: { threadID: string }) => usePermissionRequests(threadID),
    { initialProps: { threadID: "thread-a" } },
  );
  // Switch to B while A's read is still in flight.
  rerender({ threadID: "thread-b" });
  // The A queue is cleared synchronously before B loads.
  await waitFor(() => expect(result.current.current?.id).toBe("b"));
  // Now A resolves late; it must be ignored.
  await act(async () => {
    releaseA([permission("a")]);
    await Promise.resolve();
    await Promise.resolve();
  });
  expect(result.current.pending.map((item) => item.id)).toEqual(["b"]);
  expect(result.current.current?.id).toBe("b");
});

it("an empty thread switch clears the old queue instead of keeping it", async () => {
  stubServer({ "thread-a": async () => [permission("a")] });
  const { result, rerender } = renderHook(
    ({ threadID }: { threadID: string }) => usePermissionRequests(threadID),
    { initialProps: { threadID: "thread-a" } },
  );
  await waitFor(() => expect(result.current.current?.id).toBe("a"));
  rerender({ threadID: "" });
  // No thread: nothing from A may remain visible or decidable.
  expect(result.current.pending).toEqual([]);
  expect(result.current.current).toBeUndefined();
});

it("only pending items reach the queue", async () => {
  stubServer({
    "thread-a": async () => [
      permission("pending"),
      permission("done", { status: "denied" }),
      permission("expired", { status: "expired" }),
    ],
  });
  const { result } = renderHook(() => usePermissionRequests("thread-a"));
  await waitFor(() =>
    expect(result.current.pending.map((item) => item.id)).toEqual(["pending"]),
  );
});

it("a decided request cannot be replayed with a different choice", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json(
        { error: { message: "permission request was already decided" } },
        { status: 409 },
      ),
    ),
  );
  await expect(
    submitPermissionDecision(permission("decided"), "deny"),
  ).rejects.toThrow(/已过期、已决定或与先前的选择冲突/);
});

it("renders a sensitive-path request as a one-shot risk acknowledgement", () => {
  const request: ToolPermissionRequest = {
    id: "sensitive",
    request_id: "",
    thread_id: "thread",
    workspace_id: "ws",
    run_id: "run",
    step_id: "step",
    attempt_id: "attempt",
    member_id: "member",
    member_name: "布偶猫",
    tool_call_id: "call",
    origin: "native",
    adapter: "claude",
    action: "read",
    tool_name: "Read",
    normalized_resource_scope: "/Users/someone/.ssh/id_ed25519",
    arguments_digest: "digest",
    reason: "读取凭据",
    permission_epoch: 1,
    risk: "sensitive_path",
    status: "pending",
    revision: 1,
    created_at: "",
  };
  render(
    <PermissionDecision
      prompt={{
        requestID: "sensitive",
        label: "高敏凭据读取",
        target: "",
        activityKey: "s",
        toolCallID: "call",
        memberID: "member",
        memberName: "布偶猫",
        toolName: "Read",
        scope: "/Users/someone/.ssh/id_ed25519",
        reason: "读取凭据",
      }}
      request={request}
      onDecide={vi.fn()}
    />,
  );
  expect(screen.getByRole("alert")).toHaveTextContent(
    "这是高敏凭据路径，只能「仅本次允许」",
  );
  expect(screen.getByRole("button", { name: "本会话持续允许" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "仅本次允许" })).toBeEnabled();
});

it("pins an exact permission opened from Notify without deciding it", async () => {
  const fetch = stubServer({
    "thread-a": async () => [permission("one"), permission("two")],
  });
  const focus = { id: "two" };
  const { result, rerender } = renderHook(
    ({ target }) => usePermissionRequests("thread-a", undefined, target),
    { initialProps: { target: focus } },
  );
  await waitFor(() => expect(result.current.current?.id).toBe("two"));
  expect(result.current.deferred).toBe(false);
  expect(result.current.reviewRequested).toBe(true);
  act(() => result.current.dismiss());
  expect(result.current.deferred).toBe(true);
  rerender({ target: { id: "two" } });
  await waitFor(() => expect(result.current.current?.id).toBe("two"));
  expect(result.current.deferred).toBe(false);
  expect(result.current.pending).toHaveLength(2);
  rerender({ target: { id: "expired" } });
  await waitFor(() => expect(result.current.pending).toHaveLength(2));
  expect(result.current.reviewRequested).toBe(false);
  expect(result.current.deferred).toBe(true);
  expect(
    fetch.mock.calls.every(([url]) => url.includes("permission-requests")),
  ).toBe(true);
});
