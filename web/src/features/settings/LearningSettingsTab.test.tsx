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

it("defaults to unlimited daily budget, exposes explicit cap switch inline, and keeps embeddings in Advanced", async () => {
  const patches: unknown[] = [];
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    if (
      url.endsWith("/api/v1/learning/settings") &&
      (!init?.method || init.method === "GET")
    ) {
      return Response.json({
        learner_agent_id: "",
        daily_token_limit: 0,
        embedding: {
          enabled: false,
          endpoint: "",
          model: "",
          has_api_key: false,
        },
      });
    }
    if (url.endsWith("/api/v1/learning/settings") && init?.method === "PATCH") {
      const body = JSON.parse(String(init.body));
      patches.push(body);
      return Response.json({
        auto_learning_disabled: body.auto_learning_disabled,
        learner_agent_id: body.learner_agent_id ?? "",
        daily_token_limit: body.daily_token_limit ?? 0,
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

  expect(
    await screen.findByRole("radiogroup", { name: "每日 Token 上限" }),
  ).toBeVisible();
  expect(screen.getByRole("radio", { name: /不限制（默认）/ })).toBeChecked();
  expect(screen.queryByLabelText("每日上限（Tokens）")).not.toBeInTheDocument();
  expect(screen.getByLabelText("负责学习的成员")).toBeVisible();

  const automatic = screen.getByRole("switch", { name: "自动学习" });
  expect(automatic).toBeChecked();
  await user.click(automatic);

  // Switching to explicit cap reveals the inline number input and saves it.
  await user.click(screen.getByRole("radio", { name: /限制每日上限/ }));
  const input = screen.getByLabelText("每日上限（Tokens）");
  expect(input).toHaveValue(2_000_000);
  await user.clear(input);
  await user.type(input, "3500000");
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() =>
    expect(patches[0]).toMatchObject({
      daily_token_limit: 3_500_000,
      auto_learning_disabled: true,
    }),
  );

  expect(automatic).not.toBeChecked();
  await user.click(automatic);
  // Switching back to Unlimited clears daily_token_limit to 0.
  await user.click(screen.getByRole("radio", { name: /不限制（默认）/ }));
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() =>
    expect(patches[1]).toMatchObject({
      daily_token_limit: 0,
      auto_learning_disabled: false,
    }),
  );

  const summary = screen.getByText(/高级（外部语义检索与索引维护）/);
  await user.click(summary);
  await user.type(
    screen.getByLabelText("接口地址"),
    "http://127.0.0.1:1/v1/embeddings",
  );
  await user.type(screen.getByLabelText("模型名"), "bge-m3");
  await user.click(screen.getByRole("button", { name: "测试连接" }));

  await waitFor(() =>
    expect(screen.getByText(/未连上，已自动使用本地关键词检索/)).toBeVisible(),
  );
});
