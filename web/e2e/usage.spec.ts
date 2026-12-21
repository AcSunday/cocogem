import { expect, test } from "@playwright/test";
import setup from "./setup";

let baseURL = "";
let cleanup: (() => Promise<void>) | undefined;

test.beforeAll(async () => {
  const previous = process.env.COCOGEM_TEST_BASE;
  cleanup = await setup();
  baseURL = process.env.COCOGEM_TEST_BASE!;
  process.env.COCOGEM_TEST_BASE = previous;
});

test.afterAll(async () => cleanup?.());

test("token usage is reachable from navigation and opens a usage target", async ({
  page,
}) => {
  test.setTimeout(120000);
  const status = await (
    await page.request.get(baseURL + "/auth/status")
  ).json();
  const auth = await (
    await page.request.post(
      baseURL + (status.initialized ? "/auth/login" : "/auth/setup"),
      { data: { password: "usage-e2e-password" } },
    )
  ).json();
  const headers = { "X-CSRF-Token": auth.csrf_token };

  const workspace = await (
    await page.request.post(baseURL + "/api/v1/workspaces", {
      headers,
      data: { name: "用量测试项目" },
    })
  ).json();
  const thread = await (
    await page.request.post(
      `${baseURL}/api/v1/workspaces/${workspace.id}/threads`,
      { headers, data: { title: "统计 Token 会话" } },
    )
  ).json();

  await page.goto(`${baseURL}/w/${workspace.id}/t/${thread.id}`);
  const composer = page.locator("#composer-input");
  await expect(composer).toBeVisible();
  await composer.fill("帮我快速验证 Token 消耗统计。");
  await composer.press("Enter");
  await expect(page.getByTestId("run-status")).toHaveText("已完成", {
    timeout: 30000,
  });

  const trace = page.getByRole("button", { name: "运行轨迹" });
  const dialog = page.getByRole("dialog", { name: "运行轨迹" });
  await trace.focus();
  await trace.press("Enter");
  await expect(dialog.getByText("成员与执行尝试")).toBeVisible();
  await dialog
    .getByText(/^尝试 1 ·/)
    .first()
    .click();
  await expect(dialog.getByText(/^请求摘要/).first()).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(trace).toBeFocused();
  await page.setViewportSize({ width: 390, height: 844 });
  await trace.click();
  await dialog
    .getByText(/^尝试 1 ·/)
    .first()
    .click();
  await expect(dialog.getByText(/^请求摘要/).first()).toBeVisible();
  expect(
    await dialog.evaluate((node) => {
      const bounds = node.getBoundingClientRect();
      return (
        bounds.left >= 0 &&
        bounds.right <= innerWidth &&
        Array.from(node.querySelectorAll("section")).every(
          (section) => section.scrollWidth <= section.clientWidth,
        )
      );
    }),
  ).toBe(true);
  await dialog.getByRole("button", { name: "关闭窗口" }).click();
  await page.setViewportSize({ width: 1280, height: 720 });

  // Switch to Token Usage view via far-left rail button.
  const rail = page.getByRole("navigation", { name: "项目视图" });
  const usageBtn = rail.getByRole("button", { name: "Tokens 用量" });
  await usageBtn.click();

  await expect(page).toHaveURL(/\?view=usage$/);
  await expect(usageBtn).toHaveAttribute("aria-current", "page");
  await expect(
    page.getByRole("navigation", { name: "会话列表" }),
  ).toBeVisible();

  const dashboard = page.getByRole("region", { name: "Tokens 用量统计" });
  await expect(dashboard).toBeVisible();
  await expect(dashboard.getByText("总 Tokens")).toBeVisible();
  await expect(dashboard.getByText("缓存读取命中")).toBeVisible();
  await expect(dashboard.getByRole("tab", { name: "按成员" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect(dashboard.getByText("统计 Token 会话").first()).toBeVisible();

  // Reloading preserves ?view=usage.
  await page.reload();
  await expect(page).toHaveURL(/\?view=usage$/);
  await expect(
    page.getByRole("region", { name: "Tokens 用量统计" }),
  ).toBeVisible();

  // Switching time range and breakdown tabs works cleanly.
  await page.getByRole("button", { name: "今天", exact: true }).click();
  await expect(page.getByText("今日分时消耗趋势")).toBeVisible();
  await page.getByRole("tab", { name: "按项目", exact: true }).click();
  await expect(
    dashboard.locator("span", { hasText: "用量测试项目" }).first(),
  ).toBeVisible();
  await page.setViewportSize({ width: 430, height: 932 });
  const trend = dashboard.getByRole("group", { name: "Tokens 消耗趋势图" });
  const ticks = await trend
    .locator("text[text-anchor=end]")
    .evaluateAll((labels) =>
      labels.map((label) => ({
        text: label.textContent,
        left: (label as SVGTextElement).getBBox().x,
      })),
    );
  expect(ticks.length).toBeGreaterThan(1);
  expect(new Set(ticks.map((tick) => tick.text)).size).toBe(ticks.length);
  expect(ticks.every((tick) => tick.left >= 0)).toBeTruthy();
  const bar = trend.getByRole("button").last();
  await bar.focus();
  await bar.press("Enter");
  await expect(bar).toHaveAttribute("aria-pressed", "true");
  await bar.press("Escape");
  await expect(bar).toHaveAttribute("aria-pressed", "false");
  expect(
    await dashboard.evaluate(
      (element) => element.scrollWidth <= element.clientWidth,
    ),
  ).toBeTruthy();

  // Clicking the top conversation navigates directly to the thread.
  await dashboard
    .getByRole("button", { name: /统计 Token 会话/ })
    .first()
    .click();
  await expect(page).toHaveURL(
    new RegExp(`/w/${workspace.id}/t/${thread.id}$`),
  );
});
