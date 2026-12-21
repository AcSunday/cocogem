import { act, cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { Settings } from "../../api/client";
import { ConversationGrants } from "./PermissionDecision";
import { CollaborationBudget, PermissionSettings } from "./PermissionSettings";

/**
 * The grant list is loaded by the real `threadPermissionGrants` client, so the
 * test stubs `fetch` (the layer below `api`) instead of mocking `api`.
 */
const fetch = vi.fn<typeof globalThis.fetch>(
  async () => Response.json({ items: [] }) as Response,
);
vi.stubGlobal("fetch", fetch);

afterEach(() => {
  cleanup();
  fetch.mockReset();
  fetch.mockImplementation(async () => Response.json({ items: [] }) as Response);
});

const settings = {
  revision: 4,
  default_coordinator_id: "",
  retention_days: 7,
  collaboration_budget: {
    policy_version: 2,
    rework_rounds: 5,
    max_handoffs: 50,
    auto_continuations: 20,
    parallel_branches: 4,
    writer_branches: 2,
    fix_rounds: 3,
    no_progress_failures: 2,
  },
  execution_mode: "workspace_autonomous",
  permission_epoch: 9,
  skill_ids: null,
} satisfies Settings;

it("describes a permission change in plain language, never internal epochs", () => {
  const { container } = render(
    <PermissionSettings
      settings={settings}
      onExecutionMode={vi.fn(async () => {})}
      threadID="thread"
    />,
  );
  const text = container.textContent ?? "";
  // No runtime internals reach the page.
  for (const internal of ["epoch", "代次", "permission_epoch", "Grant", "授权代次"])
    expect(text).not.toContain(internal);
  // The plain consequence is stated instead.
  expect(text).toContain("本会话已保存的持续授权会失效");
  // The two user-facing two-tier mode names remain.
  expect(screen.getByText("沙箱自主")).toBeVisible();
  expect(screen.getByText("完全访问")).toBeVisible();
});

it("labels a grant from an earlier boundary as expired by the switch", async () => {
  fetch.mockImplementation(async () =>
    Response.json({
      items: [
        {
          id: "grant-old",
          thread_id: "thread",
          action: "write",
          tool_matcher: "write_file",
          normalized_resource_scope: "/project/a.md",
          // An earlier boundary than the current settings record.
          permission_epoch: 3,
          source_request_id: "r1",
          status: "active",
          created_at: "2026-11-08T00:00:00Z",
        },
      ],
    }),
  );
  const { container } = render(
    <PermissionSettings
      settings={settings}
      onExecutionMode={vi.fn(async () => {})}
      threadID="thread"
    />,
  );
  expect(await screen.findByText(/已随权限切换失效/, { exact: false })).toBeVisible();
  const text = container.textContent ?? "";
  expect(text).not.toContain("epoch");
  expect(text).not.toContain("代次");
});

const conversationGrant = (thread: string) => ({
  id: `grant-${thread}`,
  thread_id: thread,
  action: "write",
  tool_matcher: `fixture-${thread}`,
  normalized_resource_scope: `/fixture/${thread}`,
  permission_epoch: 1,
  source_request_id: `request-${thread}`,
  status: "active",
  created_at: "2026-11-08T00:00:00Z",
});

it("a late previous-thread grant response never replaces the current thread", async () => {
  const releaseA: { fn?: () => void } = {};
  const heldA = new Promise<void>((resolve) => (releaseA.fn = resolve));
  fetch.mockImplementation(async (input) => {
    const path = String(input);
    if (path.includes("thread-a")) {
      await heldA;
      return Response.json({ items: [conversationGrant("a")] });
    }
    // Thread B answers immediately, before A is released.
    return Response.json({ items: [conversationGrant("b")] });
  });
  const { rerender } = render(
    <ConversationGrants threadID="thread-a" threadTitle="Conversation A" />,
  );
  rerender(<ConversationGrants threadID="thread-b" threadTitle="Conversation B" />);
  expect(await screen.findByText(/fixture-b/)).toBeVisible();
  // The held A response resolves after B is on screen.
  await act(async () => {
    releaseA.fn?.();
    await Promise.resolve();
    await Promise.resolve();
  });
  // The list stays B's; A's grant is not shown (and so cannot be revoked).
  expect(screen.getByText(/fixture-b/)).toBeVisible();
  expect(screen.queryByText(/fixture-a/)).not.toBeInTheDocument();
  expect(screen.getByText("会话「Conversation B」")).toBeVisible();
  const revokePaths = fetch.mock.calls
    .map((call) => String(call[0]))
    .filter((path) => path.includes("/revoke"));
  expect(revokePaths).toEqual([]);
});

it("refuses to revoke a grant that belongs to another conversation", async () => {
  // Defensive: even if a foreign row reached the list, the revoke is pinned to
  // the displayed thread instead of silently revoking the wrong conversation.
  fetch.mockImplementation(async () =>
    Response.json({ items: [conversationGrant("thread-a")] }),
  );
  render(<ConversationGrants threadID="thread-b" threadTitle="Conversation B" />);
  const revoke = await screen.findByRole("button", { name: "撤销" });
  await userEvent.click(revoke);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "授权记录与当前会话不一致",
  );
  expect(
    fetch.mock.calls.map((call) => String(call[0])).some((path) =>
      path.includes("/revoke"),
    ),
  ).toBe(false);
});

it("saves 7-field collaboration budget with unlimited toggles and v2 policy_version", async () => {
  const save = vi.fn(async () => {});
  const user = userEvent.setup();
  render(<CollaborationBudget settings={settings} save={save} />);

  // Toggle rework_rounds to unlimited (0) and restore defaults check.
  const reworkToggle = screen.getByLabelText("评审打回返工轮数不限制");
  await user.click(reworkToggle);
  expect(screen.getByLabelText("评审打回返工轮数（轮）")).toBeDisabled();

  const handoffToggle = screen.getByLabelText("单轮协作交接总数不限制");
  await user.click(handoffToggle);
  await user.click(screen.getByRole("button", { name: "保存协作预算" }));

  expect(save).toHaveBeenCalledWith({
    policy_version: 2,
    rework_rounds: 0,
    max_handoffs: 0,
    auto_continuations: 20,
    parallel_branches: 4,
    writer_branches: 2,
    fix_rounds: 3,
    no_progress_failures: 2,
  });

  // Restore recommended defaults resets all 7 fields to new defaults.
  await user.click(screen.getByRole("button", { name: "恢复推荐默认值" }));
  await user.click(screen.getByRole("button", { name: "保存协作预算" }));
  expect(save).toHaveBeenLastCalledWith({
    policy_version: 2,
    rework_rounds: 2,
    max_handoffs: 80,
    auto_continuations: 150,
    parallel_branches: 8,
    writer_branches: 4,
    fix_rounds: 8,
    no_progress_failures: 4,
  });
});
