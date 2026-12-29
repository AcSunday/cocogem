import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { UsageReport } from "../../api/client";
import { setLanguage } from "../../lib/i18n";
import { UsagePage } from "./UsagePage";

const sampleReport: UsageReport = {
  range: "7d",
  granularity: "day",
  totals: {
    input_tokens: 1500,
    output_tokens: 500,
    cache_read_tokens: 8000,
    cache_creation_tokens: 500,
    total_tokens: 10500,
    reported_cost_usd: 0.0245,
    attempts_total: 4,
    attempts_known: 3,
    attempts_unknown: 1,
    attempts_with_cost: 2,
    attempts_failed: 1,
  },
  series: [
    {
      key: "2026-11-21",
      label: "11-21",
      input_tokens: 500,
      output_tokens: 200,
      cache_read_tokens: 3000,
      cache_creation_tokens: 0,
      total_tokens: 3700,
      reported_cost_usd: 0.01,
      attempts: 1,
    },
    {
      key: "2026-11-22",
      label: "11-22",
      input_tokens: 1000,
      output_tokens: 300,
      cache_read_tokens: 5000,
      cache_creation_tokens: 500,
      total_tokens: 6800,
      reported_cost_usd: 0.0145,
      attempts: 3,
    },
  ],
  by_model: [
    {
      key: "claude:claude-sonnet-4-6",
      label: "claude-sonnet-4-6",
      secondary: "claude",
      input_tokens: 1000,
      output_tokens: 300,
      cache_read_tokens: 6000,
      cache_creation_tokens: 500,
      total_tokens: 7800,
      reported_cost_usd: 0.0245,
      attempts: 3,
      attempts_known: 2,
      attempts_with_cost: 2,
    },
    {
      key: "codex:gpt-5.4",
      label: "gpt-5.4",
      secondary: "codex",
      input_tokens: 500,
      output_tokens: 200,
      cache_read_tokens: 2000,
      cache_creation_tokens: 0,
      total_tokens: 2700,
      reported_cost_usd: 0,
      attempts: 1,
      attempts_known: 1,
      attempts_with_cost: 0,
    },
  ],
  by_executor: [
    {
      key: "claude",
      label: "claude",
      input_tokens: 1000,
      output_tokens: 300,
      cache_read_tokens: 6000,
      cache_creation_tokens: 500,
      total_tokens: 7800,
      reported_cost_usd: 0.0245,
      attempts: 3,
      attempts_known: 2,
      attempts_with_cost: 2,
    },
  ],
  by_agent: [
    {
      key: "ag-1",
      label: "Architect",
      input_tokens: 1500,
      output_tokens: 500,
      cache_read_tokens: 8000,
      cache_creation_tokens: 500,
      total_tokens: 10500,
      reported_cost_usd: 0.0245,
      attempts: 4,
      attempts_known: 3,
      attempts_with_cost: 2,
    },
  ],
  by_workspace: [
    {
      key: "ws-1",
      label: "Alpha",
      input_tokens: 1500,
      output_tokens: 500,
      cache_read_tokens: 8000,
      cache_creation_tokens: 500,
      total_tokens: 10500,
      reported_cost_usd: 0.0245,
      attempts: 4,
      attempts_known: 3,
      attempts_with_cost: 2,
    },
  ],
  top_targets: [
    {
      workspace_id: "ws-1",
      workspace_name: "Alpha",
      thread_id: "th-1",
      task_id: "task-1",
      title: "Build usage dashboard",
      input_tokens: 1000,
      output_tokens: 300,
      cache_read_tokens: 6000,
      cache_creation_tokens: 500,
      total_tokens: 7800,
      reported_cost_usd: 0.0245,
      attempts: 3,
      attempts_with_cost: 2,
      last_at: "2026-11-22T02:00:00Z",
    },
    {
      workspace_id: "ws-1",
      workspace_name: "Alpha",
      thread_id: "th-2",
      title: "Quick chat",
      input_tokens: 500,
      output_tokens: 200,
      cache_read_tokens: 2000,
      cache_creation_tokens: 0,
      total_tokens: 2700,
      reported_cost_usd: 0,
      attempts: 1,
      attempts_with_cost: 0,
      last_at: "2026-11-21T02:00:00Z",
    },
    {
      workspace_id: "ws-1",
      workspace_name: "Alpha",
      thread_id: "th-3",
      title: "Deleted thread",
      deleted: true,
      input_tokens: 0,
      output_tokens: 0,
      cache_read_tokens: 0,
      cache_creation_tokens: 0,
      total_tokens: 0,
      reported_cost_usd: 0,
      attempts: 1,
      attempts_with_cost: 0,
      last_at: "2026-11-21T01:00:00Z",
    },
  ],
  recent: [
    {
      attempt_id: "att-1",
      run_id: "run-1",
      workspace_id: "ws-1",
      workspace_name: "Alpha",
      thread_id: "th-1",
      task_id: "task-1",
      title: "Build usage dashboard",
      agent_id: "ag-1",
      agent_name: "Architect",
      executor: "claude",
      model: "claude-sonnet-4-6",
      status: "succeeded",
      usage_known: true,
      usage_completeness: "known",
      input_tokens: 1000,
      output_tokens: 300,
      cache_read_tokens: 6000,
      cache_creation_tokens: 500,
      total_tokens: 7800,
      reported_cost_usd: 0.0245,
      cost_known: true,
      started_at: "2026-11-22T02:00:00Z",
    },
    {
      attempt_id: "att-2",
      run_id: "run-2",
      workspace_id: "ws-1",
      workspace_name: "Alpha",
      thread_id: "th-2",
      title: "Quick chat",
      agent_id: "ag-1",
      agent_name: "Architect",
      executor: "codex",
      model: "gpt-5.4",
      status: "failed",
      usage_known: false,
      usage_completeness: "unknown",
      input_tokens: 0,
      output_tokens: 0,
      cache_read_tokens: 0,
      cache_creation_tokens: 0,
      total_tokens: 0,
      started_at: "2026-11-22T01:00:00Z",
    },
  ],
  workspaces: { "ws-1": "Alpha" },
  members: { "ag-1": "Architect" },
  executors: ["claude", "codex"],
};

describe("UsagePage", () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    setLanguage("zh-CN");
    fetchMock.mockReset();
    fetchMock.mockImplementation(
      async () =>
        new Response(JSON.stringify(sampleReport), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
    );
    vi.stubGlobal("fetch", fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    setLanguage("zh-CN");
  });

  it("folds goal-level outcomes and leaves unknown quality and cost unscored", async () => {
    const task_outcomes: NonNullable<UsageReport["task_outcomes"]> = {
      started: 10,
      delivered: 7,
      intervened: 3,
      autonomous: 5,
      reworked: 2,
      auto_acceptance_scheduled: 6,
      auto_accepted: 5,
      auto_merge_goals: 3,
      auto_merged: 2,
      checked: 0,
      missed: 0,
      decisions: 6,
      decision_samples: 4,
      decision_active_ms: 5200,
      duration_samples: 5,
      median_duration_ms: 3600000,
      attempts_total: 15,
      attempts_known: 12,
      total_tokens: 1400,
      attempts_with_cost: 0,
      reported_cost_usd: 0,
      attempts_estimated: 8,
      estimated_cost_usd: 0.25,
    };
    fetchMock.mockResolvedValueOnce(
      Response.json({ ...sampleReport, task_outcomes }),
    );
    render(<UsagePage onOpenThread={vi.fn()} onOpenTask={vi.fn()} />);
    const summary = await screen.findByText(
      "任务成效 · 启动 10 项，已交付 7 项",
    );
    expect(screen.getByText("自主完成")).not.toBeVisible();
    fireEvent.click(summary);
    const panel = within(summary.closest("details")!);
    expect(panel.getByText("自主完成").nextElementSibling).toHaveTextContent(
      "50% · 5/10",
    );
    expect(
      panel.getByText("自动合并完成").nextElementSibling,
    ).toHaveTextContent("66.7% · 2/3");
    expect(
      panel.getByText("复查发现遗漏").nextElementSibling,
    ).toHaveTextContent("—");
    expect(
      panel.getByText("决策互动总时长").nextElementSibling,
    ).toHaveTextContent("5.20s · 4/6");
    expect(panel.getByText("已报告费用").nextElementSibling).toHaveTextContent(
      "—",
    );
    expect(
      panel.getByText("另计估算费用").nextElementSibling,
    ).toHaveTextContent("$0.250 · 8/15");
    act(() => setLanguage("en"));
    expect(
      panel.getByText("Human intervention").nextElementSibling,
    ).toHaveTextContent("30% · 3/10");
  });

  it("separates shared quota from unknown accounts, even with no recent attempts", async () => {
    const observation = {
      source: "adapter",
      observed_at: "2026-12-16T05:00:00Z",
      extra_paid_limit_usd: 0,
      subscription_known: true,
      waiting_tasks: 2,
    };
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          ...sampleReport,
          totals: { ...sampleReport.totals, attempts_total: 0 },
          resource_quotas: [
            { ...observation, provider: "first", remaining: 4 },
            {
              ...observation,
              provider: "second",
              subscription_known: false,
              waiting_tasks: 1,
            },
          ],
        }),
      ),
    );
    render(<UsagePage onOpenThread={vi.fn()} onOpenTask={vi.fn()} />);
    const summary = await screen.findByText("当前有 3 个任务等待额度恢复");
    fireEvent.click(summary);
    expect(screen.getByText(/first · 2 个任务 · 剩余额度 4/)).toBeVisible();
    expect(screen.getByText(/second · 1 个任务 · 订阅归属未知/)).toBeVisible();
    expect(screen.getAllByText(/恢复时间暂时未知/)).toHaveLength(2);
  });

  it("uses global member IDs for portraits and follows profile changes without fetching usage again", async () => {
    const image = "data:image/png;base64,AAAA";
    const page = (avatar?: string) => (
      <UsagePage
        globalAgents={[
          { id: "ag-2", avatar: "cat:orange" },
          { id: "ag-1", avatar },
        ]}
        onOpenThread={() => {}}
        onOpenTask={() => {}}
      />
    );
    const { rerender } = render(page());
    fireEvent.click(screen.getByRole("tab", { name: "按成员" }));
    const member = (await screen.findByTitle("Architect")).parentElement!;
    expect(member.querySelector("img")).toBeNull();
    rerender(page("cat:maine"));
    expect(member.querySelector("img")).toHaveAttribute(
      "src",
      expect.stringContaining("portrait-maine"),
    );
    rerender(page(image));
    expect(member.querySelector("img")).toHaveAttribute("src", image);
    rerender(page());
    expect(member.querySelector("img")).toBeNull();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("renders KPIs, cache hit ratio, unreported coverage, native cost and navigates on click", async () => {
    const onOpenThread = vi.fn();
    const onOpenTask = vi.fn();
    render(<UsagePage onOpenThread={onOpenThread} onOpenTask={onOpenTask} />);

    expect(await screen.findByTitle("10,500")).toHaveTextContent("10.5K");
    expect(screen.getByText("读取 8.00K")).toBeInTheDocument();
    expect(screen.getByText("80%")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "按模型" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByText(/1 次未上报/)).toBeInTheDocument();
    expect(screen.getAllByText("$0.025").length).toBeGreaterThan(0);
    expect(screen.getByText("未上报用量")).toBeInTheDocument();

    const targets = within(
      screen.getByRole("group", { name: "高消耗会话与任务" }),
    );
    const top = targets.getByRole("button", { name: /Build usage dashboard/ });
    expect(top).toHaveTextContent("3 次执行 · 缓存 80%");
    const recent = screen
      .getByText(/Architect · claude-sonnet/)
      .closest("details")!;
    expect(recent.open).toBe(false);
    fireEvent.click(recent.querySelector("summary")!);
    expect(recent.open).toBe(true);
    fireEvent.click(
      within(recent).getByRole("button", { name: /Build usage dashboard/ }),
    );
    expect(onOpenTask).toHaveBeenCalledWith("ws-1", "task-1");
    onOpenTask.mockClear();

    // Clicking a task target opens task detail; clicking a thread target opens thread.
    fireEvent.click(top);
    expect(onOpenTask).toHaveBeenCalledWith("ws-1", "task-1");

    fireEvent.click(targets.getByRole("button", { name: /Quick chat/ }));
    expect(onOpenThread).toHaveBeenCalledWith("ws-1", "th-2");

    // Trashed thread target is rendered disabled.
    const trashed = screen.getByRole("button", { name: /Deleted thread/ });
    expect(trashed).toBeDisabled();
  });

  it("shows attempts in batches of ten, keeps expanded details, and resets on filter changes", async () => {
    const recent = Array.from({ length: 23 }, (_, index) => ({
      ...sampleReport.recent[0],
      attempt_id: "attempt-" + index,
      agent_name: "Member " + index,
    }));
    fetchMock.mockImplementation(async () =>
      Response.json({ ...sampleReport, recent }),
    );
    render(<UsagePage onOpenThread={() => {}} onOpenTask={() => {}} />);
    const list = await screen.findByRole("list", { name: "最近执行明细" });
    const rows = () => within(list).getAllByRole("listitem");
    const more = () => screen.getByRole("button", { name: "展示更多" });
    expect(rows()).toHaveLength(10);
    expect(screen.getByText("最近 10 条")).toBeVisible();
    const first = rows()[0].querySelector("details")!;
    fireEvent.click(first.querySelector("summary")!);
    fireEvent.click(more());
    expect(rows()).toHaveLength(20);
    expect(first.open).toBe(true);
    fireEvent.click(more());
    expect(rows()).toHaveLength(23);
    expect(screen.getByText("最近 23 条")).toBeVisible();
    expect(rows().at(-1)).toHaveTextContent("Member 22");
    expect(screen.queryByRole("button", { name: "展示更多" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "收起" }));
    expect(rows()).toHaveLength(10);
    fireEvent.click(more());
    expect(fetchMock).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("tab", { name: "今天" }));
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    expect(await screen.findByText("最近 10 条")).toBeVisible();
  });

  it("queries the backend with updated range and filters", async () => {
    render(<UsagePage onOpenThread={() => {}} onOpenTask={() => {}} />);
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole("tab", { name: "今天" }));
    await waitFor(() =>
      expect(fetchMock.mock.calls.at(-1)?.[0]).toContain("range=today"),
    );

    const controls = screen.getByRole("group", { name: "筛选与统计口径" });
    expect(controls.closest("details")).toBeNull();
    const selectors = within(controls).getAllByRole("combobox");
    expect(selectors).toHaveLength(3);
    for (const select of selectors) expect(select).toBeVisible();
    const reset = within(controls).getByRole("button", { name: "重置筛选" });
    expect(reset).toBeDisabled();
    fireEvent.click(screen.getByLabelText("按项目筛选"));
    fireEvent.click(screen.getByRole("option", { name: "Alpha" }));
    fireEvent.click(screen.getByLabelText("按成员筛选"));
    fireEvent.click(screen.getByRole("option", { name: "Architect" }));
    fireEvent.click(screen.getByLabelText("按 CLI 筛选"));
    fireEvent.click(screen.getByRole("option", { name: "Codex" }));
    const query = () =>
      new URL(fetchMock.mock.calls.at(-1)?.[0], "http://localhost")
        .searchParams;
    await waitFor(() => expect(query().get("executor")).toBe("codex"));
    expect(query().get("agent_id")).toBe("ag-1");
    expect(query().get("workspace_id")).toBe("ws-1");
    const combined = query().toString();
    const refresh = within(controls).getByRole("button", { name: "刷新" });
    await waitFor(() => expect(refresh).toBeEnabled());
    const requests = fetchMock.mock.calls.length;
    fireEvent.click(refresh);
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(requests + 1));
    expect(query().toString()).toBe(combined);
    expect(reset).toBeEnabled();
    fireEvent.click(reset);
    await waitFor(() => expect(query().has("executor")).toBe(false));
    expect(query().has("workspace_id")).toBe(false);
    expect(query().has("agent_id")).toBe(false);
    expect(query().get("range")).toBe("today");
    expect(reset).toBeDisabled();

    // Switch breakdown tab to Member.
    fireEvent.click(screen.getByRole("tab", { name: "按成员" }));
    expect(screen.getAllByText("Architect").length).toBeGreaterThan(0);
  });

  it("keeps the latest range when an earlier report arrives after it", async () => {
    let resolvePrevious!: (response: Response) => void;
    const previous = new Promise<Response>((resolve) => {
      resolvePrevious = resolve;
    });
    fetchMock
      .mockReturnValueOnce(previous)
      .mockResolvedValueOnce(
        Response.json({ ...sampleReport, range: "today", granularity: "hour" }),
      );
    render(<UsagePage onOpenThread={() => {}} onOpenTask={() => {}} />);
    fireEvent.click(screen.getByRole("tab", { name: "今天" }));
    expect(
      await screen.findByRole("heading", { name: "今日分时消耗趋势" }),
    ).toBeVisible();
    await act(async () => resolvePrevious(Response.json(sampleReport)));
    expect(
      screen.getByRole("heading", { name: "今日分时消耗趋势" }),
    ).toBeVisible();
  });

  it("shows honest no-cost message and English copy when no CLI reported USD", async () => {
    setLanguage("en");
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          ...sampleReport,
          totals: {
            ...sampleReport.totals,
            reported_cost_usd: 0,
            attempts_with_cost: 0,
            attempts_estimated: 0,
            estimated_cost_usd: 0,
          },
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );
    render(<UsagePage onOpenThread={() => {}} onOpenTask={() => {}} />);
    await waitFor(() =>
      expect(
        screen.getByText(/Model not in pricing table/),
      ).toBeInTheDocument(),
    );
  });

  it("renders estimated cost with ~ marker when native cost is absent and alongside reported cost when mixed", async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          ...sampleReport,
          totals: {
            ...sampleReport.totals,
            reported_cost_usd: 0,
            attempts_with_cost: 0,
            attempts_estimated: 2,
            estimated_cost_usd: 0.014,
          },
          by_model: [
            {
              ...sampleReport.by_model[0],
              attempts_with_cost: 2,
              reported_cost_usd: 0.0245,
              attempts_estimated: 1,
              estimated_cost_usd: 0.004,
            },
            {
              ...sampleReport.by_model[1],
              attempts_with_cost: 0,
              reported_cost_usd: 0,
              attempts_estimated: 1,
              estimated_cost_usd: 0.01,
            },
          ],
          top_targets: [
            {
              ...sampleReport.top_targets[0],
              attempts_with_cost: 2,
              reported_cost_usd: 0.0245,
              estimated_cost_usd: 0.004,
            },
            {
              ...sampleReport.top_targets[1],
              attempts_with_cost: 0,
              reported_cost_usd: 0,
              estimated_cost_usd: 0.01,
            },
          ],
          recent: [
            {
              ...sampleReport.recent[1],
              usage_known: true,
              usage_completeness: "known",
              input_tokens: 400,
              output_tokens: 100,
              total_tokens: 500,
              cost_known: false,
              estimated_cost_usd: 0.01,
            },
          ],
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );
    render(<UsagePage onOpenThread={() => {}} onOpenTask={() => {}} />);
    await waitFor(() =>
      expect(screen.getByText("~$0.014")).toBeInTheDocument(),
    );
    fireEvent.click(screen.getByRole("tab", { name: "按模型" }));
    expect(screen.getByText(/~\$0\.014 定价估算/)).toBeInTheDocument();
    expect(screen.getByText("+~$0.0040")).toBeInTheDocument();
    const targets = within(
      screen.getByRole("group", { name: "高消耗会话与任务" }),
    );
    expect(
      targets.getByRole("button", { name: /Build usage dashboard/ }),
    ).toHaveAttribute(
      "title",
      "Alpha · Build usage dashboard · $0.025 + ~$0.0040",
    );
    expect(targets.getByRole("button", { name: /Quick chat/ })).toHaveAttribute(
      "title",
      "Alpha · Quick chat · ~$0.010",
    );
    expect(
      screen.getByText(/Architect · gpt-5.4/).closest("summary"),
    ).toHaveTextContent("500 · ~$0.010");
  });

  it("explains native-first with pricing-table estimate fallback in both ZH and EN subtitles", async () => {
    const { rerender } = render(
      <UsagePage onOpenThread={() => {}} onOpenTask={() => {}} />,
    );
    await waitFor(() =>
      expect(screen.getByText(/优先采用 CLI 实报/)).toBeInTheDocument(),
    );
    expect(screen.getByText(/按模型定价表估算/)).toBeInTheDocument();
    expect(
      screen.queryByText(/仅当 CLI 原生回报费用时展示金额/),
    ).not.toBeInTheDocument();

    setLanguage("en");
    rerender(<UsagePage onOpenThread={() => {}} onOpenTask={() => {}} />);
    await waitFor(() =>
      expect(
        screen.getByText(/Costs use CLI reports when available/i),
      ).toBeInTheDocument(),
    );
    expect(screen.getByText(/pricing-table estimates/i)).toBeInTheDocument();
    expect(
      screen.queryByText(/shown only when reported natively/i),
    ).not.toBeInTheDocument();
  });

  it("shows estimated_cost_usd in UsageChart hover readout (ZH and EN, standalone and mixed)", async () => {
    const chartReport: UsageReport = {
      ...sampleReport,
      series: [
        {
          ...sampleReport.series[0],
          reported_cost_usd: 0,
          estimated_cost_usd: 0.0045,
        },
        {
          ...sampleReport.series[1],
          reported_cost_usd: 0.0145,
          estimated_cost_usd: 0.008,
        },
      ],
    };
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify(chartReport), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );

    const { rerender } = render(
      <UsagePage onOpenThread={() => {}} onOpenTask={() => {}} />,
    );
    const first = await screen.findByRole("button", { name: /2026-11-21/ });
    const second = screen.getByRole("button", { name: /2026-11-22/ });

    // Bar 0: estimated cost only (no reported cost).
    fireEvent.mouseEnter(first);
    expect(screen.getByText(/估算费用/)).toBeInTheDocument();
    expect(screen.getByText("~$0.0045")).toBeInTheDocument();
    expect(screen.queryByText(/实报费用/)).not.toBeInTheDocument();

    // Bar 1: mixed reported + estimated cost.
    fireEvent.mouseLeave(first);
    fireEvent.focus(second);
    expect(screen.getByText(/实报费用/)).toBeInTheDocument();
    expect(screen.getByText("$0.015")).toBeInTheDocument();
    expect(screen.getByText(/估算费用/)).toBeInTheDocument();
    expect(screen.getByText("~$0.0080")).toBeInTheDocument();
    fireEvent.keyDown(second, { key: "Enter" });
    fireEvent.blur(second);
    expect(screen.getByText("~$0.0080")).toBeInTheDocument();

    // English copy for chart readout.
    setLanguage("en");
    rerender(<UsagePage onOpenThread={() => {}} onOpenTask={() => {}} />);
    expect(screen.getByText(/Reported:/)).toBeInTheDocument();
    expect(screen.getByText(/Estimated:/)).toBeInTheDocument();
    expect(screen.getByText("~$0.0080")).toBeInTheDocument();
    fireEvent.keyDown(second, { key: "Escape" });
    expect(screen.queryByText("~$0.0080")).not.toBeInTheDocument();
  });
});
