import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { Settings, System } from "../../api/client";
import { InsightsPage } from "./InsightsPage";

vi.mock("../../api/client", async () => {
  const actual =
    await vi.importActual<typeof import("../../api/client")>(
      "../../api/client",
    );
  return {
    ...actual,
    usageReport: vi.fn().mockResolvedValue({
      range: "7d",
      granularity: "day",
      totals: {
        input_tokens: 400,
        output_tokens: 200,
        cache_read_tokens: 600,
        cache_creation_tokens: 0,
        total_tokens: 1200,
        attempts_total: 2,
        attempts_known: 2,
        attempts_unknown: 0,
        attempts_failed: 0,
        attempts_with_cost: 0,
        reported_cost_usd: 0,
      },
      series: [
        {
          key: "2026-12-25",
          label: "12/25",
          input_tokens: 400,
          output_tokens: 200,
          cache_read_tokens: 600,
          cache_creation_tokens: 0,
          total_tokens: 1200,
          attempts: 2,
          reported_cost_usd: 0,
        },
      ],
      by_model: [],
      by_executor: [],
      by_agent: [],
      by_workspace: [],
      top_targets: [],
      recent: [],
      executors: [],
      workspaces: {},
      members: {},
    }),
  };
});

vi.mock("../../api/learning", async () => {
  const actual =
    await vi.importActual<typeof import("../../api/learning")>(
      "../../api/learning",
    );
  return {
    ...actual,
    getLearningOverview: vi.fn().mockResolvedValue({
      status: { state: "idle", label: "空闲", parse_errors: [] },
      recent: [],
      habits: [
        {
          id: "h1",
          type: "habit",
          scope: "global",
          title: "简洁汇报",
          body: "直接给结论",
          status: "active",
          stats_known: true,
          presented_count: 10,
          applied_count: 8,
          created_at: "2026-12-25T00:00:00Z",
        },
      ],
      facts: [
        {
          id: "f1",
          type: "fact",
          scope: "project",
          title: "构建命令",
          body: "make build",
          status: "active",
          stats_known: true,
          presented_count: 10,
          applied_count: 7,
          created_at: "2026-12-25T00:00:00Z",
        },
      ],
      superseded: [],
    }),
  };
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

const system: System = {
  models: ["default"],
  executors: [],
  roots: ["/repo"],
  model_status: "configured",
  search_status: "not_configured",
  verified: {},
  csrf_token: "test",
  limits: {},
};

const settings: Settings = {
  revision: 1,
  default_coordinator_id: "",
  auto_apply_on_accept: true,
  auto_commit_on_accept: true,
  skill_ids: null,
};

it("shows cache hit rate on usage chart hover, learning summary bar, and independent settings pages", async () => {
  const user = userEvent.setup();
  const onTab = vi.fn();
  const baseProps = {
    workspaceID: "ws1",
    agents: [],
    globalAgents: [],
    system,
    setSystem: () => {},
    lock: async () => {},
    settings,
    saveSettings: async () => settings,
    appearance: "dark" as const,
    onAppearance: () => {},
    onOpenThread: () => {},
    onOpenTask: () => {},
  };

  const view = render(
    <InsightsPage {...baseProps} tab="usage" onTab={onTab} />,
  );

  // Focus/hover chart bar to reveal cache hit rate % (600 / (400 + 600) = 60%).
  const bar = await screen.findByRole("button", { name: /2026-12-25/ });
  await user.hover(bar);
  const hitRateLabel = screen.getByText(/缓存命中率:/);
  expect(hitRateLabel).toBeVisible();
  expect(hitRateLabel.closest("span")).toHaveTextContent("60%");

  await user.click(screen.getByRole("tab", { name: /越用越好/ }));
  expect(onTab).toHaveBeenCalledWith("learning");

  view.rerender(<InsightsPage {...baseProps} tab="learning" onTab={onTab} />);
  const summary = await screen.findByLabelText("记忆总览统计");
  expect(summary).toHaveTextContent("记忆总数");
  expect(summary).toHaveTextContent("2");
  expect(summary).toHaveTextContent("生效条目");
  expect(summary).toHaveTextContent("采用次数");
  expect(summary).toHaveTextContent("15");
  expect(summary).toHaveTextContent("使用率");
  expect(summary).toHaveTextContent("75.0%");

  view.rerender(<InsightsPage {...baseProps} tab="settings" onTab={onTab} />);
  expect(screen.getByRole("heading", { name: "外观与语言" })).toBeVisible();
  expect(screen.queryByRole("slider")).not.toBeInTheDocument();
  const menu = screen.getByRole("navigation", { name: "设置快捷入口" });
  expect(menu.querySelectorAll("button")).toHaveLength(5);
  await user.click(screen.getByRole("button", { name: "协作" }));
  expect(screen.getAllByRole("slider")).toHaveLength(7);
  expect(screen.queryByRole("heading", { name: "外观与语言" })).toBeNull();
  expect(screen.queryByRole("navigation", { name: "设置快捷入口" })).toBeNull();
  expect(screen.queryByRole("tablist", { name: "设置分类" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "返回设置" }));
  expect(
    screen.getByRole("button", { name: "协作" }),
  ).toHaveFocus();
  expect(screen.queryByRole("slider")).toBeNull();
});
