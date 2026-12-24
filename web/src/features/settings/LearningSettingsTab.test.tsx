import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { setLanguage } from "../../lib/i18n";
import { LearningSettingsTab } from "./LearningSettingsTab";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  localStorage.clear();
  setLanguage("zh-CN");
});

it("exposes only intensity and member controls by default, folding budget and embedding into Advanced", async () => {
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith("/api/v1/learning/settings") && (!init?.method || init.method === "GET")) {
      return Response.json({
        intensity: "standard",
        learner_agent_id: "",
        custom_daily_token_limit: 0,
        embedding: {
          enabled: false,
          endpoint: "",
          model: "",
          has_api_key: false,
        },
      });
    }
    if (url.endsWith("/api/v1/learning/embedding/test")) {
      return Response.json({
        ok: false,
        latency_ms: 12,
        error: "connection refused",
      });
    }
    return Response.json({});
  });
  vi.stubGlobal("fetch", fetcher);

  const user = userEvent.setup();
  render(
    <LearningSettingsTab
      agents={[
        {
          id: "a1",
          handle: "ginger",
          display_name: "橘猫",
          executor: "claude",
          model: "default",
          capabilities: [],
          disabled: false,
          role: "responder",
          revision: 1,
          workspace_id: "",
        } as never,
      ]}
    />,
  );

  expect(await screen.findByRole("radiogroup", { name: "学习力度" })).toBeVisible();
  expect(screen.getByLabelText("负责学习的成员")).toBeVisible();

  const summary = screen.getByText(/高级（预算上限与外部语义检索）/);
  await user.click(summary);
  await user.type(screen.getByLabelText("接口地址"), "http://127.0.0.1:1/v1/embeddings");
  await user.type(screen.getByLabelText("模型名"), "bge-m3");
  await user.click(screen.getByRole("button", { name: "测试连接" }));

  await waitFor(() =>
    expect(screen.getByText(/未连上，已自动使用本地关键词检索/)).toBeVisible(),
  );
});
