import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { setLanguage } from "../../lib/i18n";
import { LearningCitation, LearningReceipts } from "./LearningCitation";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  localStorage.clear();
  setLanguage("zh-CN");
});

it("renders nothing when citations array is empty", () => {
  const { container } = render(<LearningCitation citations={[]} />);
  expect(container.firstChild).toBeNull();
});

it("distinguishes applied, presented, and unknown citation states honestly", async () => {
  const onOpenThread = vi.fn();
  const fetcher = vi.fn(async () => Response.json({ id: "h1", status: "dormant" }));
  vi.stubGlobal("fetch", fetcher);

  const user = userEvent.setup();
  render(
    <LearningCitation
      fallbackWorkspaceID="ws-1"
      onOpenThread={onOpenThread}
      citations={[
        {
          entry_id: "h1",
          type: "habit",
          scope: "global",
          title: "先给 3 行结论",
          state: "applied",
          source_workspace_id: "ws-src",
          source_thread_id: "th-src",
        },
        {
          entry_id: "h2",
          type: "habit",
          scope: "skill",
          title: "检查 UTF-8 BOM",
          state: "presented",
        },
        {
          entry_id: "f1",
          type: "fact",
          scope: "project",
          title: "旧版历史记忆",
          state: "unknown",
        },
      ]}
    />,
  );

  const toggle = screen.getByRole("button", { name: /参考了 3 条习惯与记忆/ });
  expect(toggle).toHaveAttribute("aria-expanded", "false");
  await user.click(toggle);
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByText("已采用")).toBeVisible();
  expect(screen.getByText("已带上")).toBeVisible();
  expect(screen.getByText("历史未知")).toBeVisible();

  await user.click(screen.getByRole("button", { name: "查看来源对话" }));
  expect(onOpenThread).toHaveBeenCalledWith("ws-src", "th-src");
});

it("supports scoping to current project and undoing from chat light receipt", async () => {
  const onChanged = vi.fn();
  const fetcher = vi.fn(async () => Response.json({ id: "h1", scope: "project" }));
  vi.stubGlobal("fetch", fetcher);

  const user = userEvent.setup();
  render(
    <LearningReceipts
      workspaceID="ws-1"
      onChanged={onChanged}
      receipts={[
        {
          entry_id: "h1",
          title: "交付 CSV 先检查 BOM",
          scope: "global",
          action: "created",
        },
      ]}
    />,
  );

  expect(screen.getByText("已记住习惯：交付 CSV 先检查 BOM")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "改为仅本项目" }));
  await waitFor(() =>
    expect(fetcher).toHaveBeenCalledWith(
      "/api/v1/learning/entries/h1",
      expect.objectContaining({ method: "PATCH" }),
    ),
  );
  expect(onChanged).toHaveBeenCalled();
});
