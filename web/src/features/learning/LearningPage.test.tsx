import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { setLanguage } from "../../lib/i18n";
import { LearningPage } from "./LearningPage";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  localStorage.clear();
  setLanguage("zh-CN");
});

const overviewFixture = () => ({
  status: {
    state: "idle",
    label: "空闲",
    quota_paused: false,
    budget_paused: false,
    embedding_active: false,
    pending_jobs: 0,
    today_tokens_used: 1200,
    daily_token_limit: 300000,
    skill_habit_counts: { "file-delivery": 1 },
    parse_errors: [],
  },
  recent: [
    {
      id: "h-recent",
      type: "habit",
      scope: "skill",
      skill_id: "file-delivery",
      status: "active",
      title: "交付 CSV 前检查 UTF-8 BOM",
      body: "避免 Excel 中文乱码",
      created_at: "2026-12-20T08:00:00Z",
      source_workspace_id: "ws-origin",
      source_thread_id: "th-origin",
      stats_known: true,
      presented_count: 6,
      applied_count: 4,
      recurrence_count: 0,
    },
    {
      id: "h-unknown",
      type: "habit",
      scope: "global",
      status: "active",
      title: "汇报先给 3 行结论",
      body: "先列重点再展开",
      created_at: "2026-12-19T08:00:00Z",
      stats_known: false,
      presented_count: null,
      applied_count: null,
      recurrence_count: 0,
    },
  ],
  habits: [
    {
      id: "h-unknown",
      type: "habit",
      scope: "global",
      status: "active",
      pinned: false,
      title: "汇报先给 3 行结论",
      body: "先列重点再展开",
      stats_known: false,
      presented_count: null,
      applied_count: null,
      recurrence_count: 0,
    },
    {
      id: "h-recent",
      type: "habit",
      scope: "skill",
      skill_id: "file-delivery",
      status: "needs_review",
      pinned: false,
      title: "交付 CSV 前检查 UTF-8 BOM",
      body: "避免 Excel 中文乱码",
      stats_known: true,
      presented_count: 6,
      applied_count: 4,
      recurrence_count: 2,
    },
  ],
  facts: [
    {
      id: "f-1",
      type: "fact",
      scope: "project",
      workspace_id: "ws-1",
      status: "pull_only",
      title: "本仓库使用 pnpm 安装依赖",
      body: "不要使用 npm install",
      stats_known: true,
      presented_count: 1,
      applied_count: 1,
    },
  ],
  superseded: [
    {
      id: "h-old",
      type: "habit",
      scope: "global",
      status: "retired",
      superseded_by: "h-unknown",
      title: "先写长背景再给结论",
    },
  ],
});

it("renders recent habits with honest stats, source jump, replacement restore, and warning", async () => {
  const onOpenThread = vi.fn();
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.includes("/api/v1/learning/overview")) {
      return Response.json(overviewFixture());
    }
    if (url.includes("/restore") && init?.method === "POST") {
      return Response.json({
        id: "h-old",
        status: "active",
        type: "habit",
        scope: "global",
        title: "先写长背景再给结论",
      });
    }
    if (url.includes("/revoke") && init?.method === "POST") {
      return Response.json({
        id: "h-recent",
        status: "dormant",
        type: "habit",
        scope: "skill",
        title: "交付 CSV 前检查 UTF-8 BOM",
      });
    }
    return Response.json({});
  });
  vi.stubGlobal("fetch", fetcher);

  const user = userEvent.setup();
  render(
    <LearningPage
      workspaceID="ws-1"
      skills={[
        {
          id: "file-delivery",
          name: "file-delivery",
          description: "",
          version: "v1",
        },
      ]}
      onOpenThread={onOpenThread}
      onOpenSettings={vi.fn()}
    />,
  );

  await expect(
    screen.findByRole("region", { name: "越用越好" }),
  ).resolves.toBeVisible();
  expect(screen.getByText("空闲")).toBeVisible();
  expect(screen.getByText("已带上 6")).toBeVisible();
  expect(screen.getByText("已采用 4")).toBeVisible();
  expect(screen.getByText("纠正 2 次")).toBeVisible();
  // Honest unknown stats must NOT render "0 次".
  expect(screen.getAllByText("历史记录暂无引用统计")[0]).toBeVisible();
  expect(screen.queryByText(/已带上 0/)).not.toBeInTheDocument();
  expect(screen.getByText(/已替换旧习惯：汇报先给 3 行结论/)).toBeVisible();
  expect(screen.getByText(/可能没用：之后又被纠正 2 次/)).toBeVisible();

  await user.click(screen.getByRole("button", { name: "来自 12/20 的对话" }));
  expect(onOpenThread).toHaveBeenCalledWith("ws-origin", "th-origin");

  await user.click(screen.getByRole("button", { name: "恢复旧版" }));
  await waitFor(() =>
    expect(fetcher).toHaveBeenCalledWith(
      "/api/v1/learning/entries/h-old/restore",
      expect.objectContaining({ method: "POST" }),
    ),
  );
});

it("switches to Remembered Info tab and searches facts", async () => {
  const fetcher = vi.fn(async (url: string) => {
    if (url.includes("/api/v1/learning/overview")) {
      return Response.json(overviewFixture());
    }
    return Response.json({});
  });
  vi.stubGlobal("fetch", fetcher);

  const user = userEvent.setup();
  render(<LearningPage workspaceID="ws-1" onOpenSettings={vi.fn()} />);

  await screen.findByRole("tab", { name: "事实 Facts" });
  await user.click(screen.getByRole("tab", { name: "事实 Facts" }));
  expect(await screen.findByText("本仓库使用 pnpm 安装依赖")).toBeVisible();
  expect(screen.getByText("按需检索")).toBeVisible();

  await user.type(screen.getByLabelText("搜索习惯或事实"), "pnpm");
  await user.click(screen.getByRole("button", { name: "搜索" }));
  await waitFor(() =>
    expect(fetcher).toHaveBeenCalledWith(
      "/api/v1/learning/overview?workspace_id=ws-1&q=pnpm",
      expect.anything(),
    ),
  );
});

it("shows isolated parse error diagnostics only when present", async () => {
  const fixture = overviewFixture();
  fixture.status.parse_errors = [
    { path: "habits/global/broken.md", error: "invalid yaml" },
  ] as never;
  const fetcher = vi.fn(async () => Response.json(fixture));
  vi.stubGlobal("fetch", fetcher);

  render(<LearningPage workspaceID="ws-1" onOpenSettings={vi.fn()} />);
  expect(
    await screen.findByText(/有 1 个本地文件格式异常（已隔离跳过）/),
  ).toBeVisible();
});

it("limits the first render without hiding matches from memory search", async () => {
  const snapshot = overviewFixture();
  snapshot.facts = Array.from({ length: 45 }, (_, i) => ({
    ...snapshot.facts[0],
    id: "id-" + i,
    title: "事实编号" + i,
  }));
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json(snapshot)),
  );
  const user = userEvent.setup();
  render(<LearningPage workspaceID="ws-1" onOpenSettings={vi.fn()} />);
  await user.click(await screen.findByRole("tab", { name: "事实 Facts" }));
  expect(
    await screen.findByRole("button", { name: "显示更多记忆" }),
  ).toBeVisible();
  expect(screen.queryByText("事实编号44")).toBeNull();
  await user.type(screen.getByLabelText("搜索习惯或事实"), "编号44");
  expect(await screen.findByText("事实编号44")).toBeVisible();
});
