import { expect, test, type Page } from "@playwright/test";
import { startBrowserFixture } from "./setup";

let base = "";
let cleanup: (() => Promise<void>) | undefined;
test.beforeAll(async () => {
  const previous = process.env.COCOGEM_TEST_BASE;
  cleanup = await startBrowserFixture();
  base = process.env.COCOGEM_TEST_BASE!;
  process.env.COCOGEM_TEST_BASE = previous;
});
test.afterAll(async () => cleanup?.());

async function expectNoOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

test("better-over-time page, explicit chat receipt, L1 collapsible citation, one-off skip, and phone layout", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const { initialized } = await (
    await page.request.get(`${base}/auth/status`)
  ).json();
  const auth = await (
    await page.request.post(
      `${base}${initialized ? "/auth/login" : "/auth/setup"}`,
      { data: { password: "learning-e2e-password" } },
    )
  ).json();
  const headers = { "X-CSRF-Token": auth.csrf_token };
  const post = async (path: string, data: unknown) => {
    const res = await page.request.post(`${base}/api/v1/${path}`, {
      headers,
      data,
    });
    expect(res.ok(), await res.text()).toBe(true);
    return res.json();
  };
  const ws = await post("workspaces", { name: "越用越好验收" });
  const { items: members } = await (
    await page.request.get(`${base}/api/v1/workspaces/${ws.id}/agents`)
  ).json();
  const firstThread = await post(`workspaces/${ws.id}/threads`, {
    title: "教习惯对话",
    agent_ids: members.map((m: { id: string }) => m.id),
    coordinator_id: members[0].id,
  });

  // Teach an explicit global habit in chat -> wait for background learner -> L1 receipt appears automatically.
  await page.goto(`${base}/w/${ws.id}/t/${firstThread.id}`);
  await page.getByLabel("输入问题").fill("以后每次汇报都先给 3 行结论再展开");
  await page.getByRole("button", { name: "发送", exact: true }).click();
  await expect(page.getByText(/已记住习惯：/)).toBeVisible({ timeout: 20000 });
  await expect(
    page.getByRole("button", { name: "改为仅本项目" }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "撤销" })).toBeVisible();
  await expectNoOverflow(page);

  // One-off request must NOT create a permanent habit.
  const oneOffThread = await post(`workspaces/${ws.id}/threads`, {
    title: "临时要求",
    agent_ids: members.map((m: { id: string }) => m.id),
    coordinator_id: members[0].id,
  });
  await page.goto(`${base}/w/${ws.id}/t/${oneOffThread.id}`);
  await page.getByLabel("输入问题").fill("这次先用英文输出");
  await page.getByRole("button", { name: "发送", exact: true }).click();
  await expect(page.getByTestId("run-status")).toHaveText("已完成", {
    timeout: 20000,
  });
  await page.waitForTimeout(800);
  const ovAfterOneOff = await (
    await page.request.get(
      `${base}/api/v1/learning/overview?workspace_id=${ws.id}`,
    )
  ).json();
  expect(ovAfterOneOff.habits.length).toBe(1);

  // Follow-up in a new thread uses the habit and renders L1 collapsible citation.
  const reuseThread = await post(`workspaces/${ws.id}/threads`, {
    title: "复用习惯对话",
    agent_ids: members.map((m: { id: string }) => m.id),
    coordinator_id: members[0].id,
  });
  await page.goto(`${base}/w/${ws.id}/t/${reuseThread.id}`);
  await page.getByLabel("输入问题").fill("请帮我导出 CSV 报表并汇报");
  await page.getByRole("button", { name: "发送", exact: true }).click();
  await expect(page.getByTestId("run-status")).toHaveText("已完成", {
    timeout: 20000,
  });
  const citToggle = page.getByRole("button", { name: /参考了 \d+ 条习惯/ });
  await expect(citToggle).toBeVisible({ timeout: 15000 });
  await citToggle.click();
  await expect(page.getByText(/已采用|已带上/).first()).toBeVisible();
  await expect(
    page.getByRole("button", { name: "查看来源对话" }).first(),
  ).toBeVisible();
  await expectNoOverflow(page);

  // Desktop 「越用越好」 page: memory cards, inline creation, facts and search.
  await page.goto(`${base}/w/${ws.id}?view=learning`);
  await expect(page.getByRole("region", { name: "越用越好" })).toBeVisible();
  await expect(page.getByText(/先给 3 行结论/).first()).toBeVisible();
  await expectNoOverflow(page);

  await page.getByRole("button", { name: "新增一条习惯" }).click();
  const kind = page.getByRole("combobox", { name: "类型", exact: true });
  await expect(kind).toHaveText(/习惯/);
  await kind.click();
  await page.getByRole("option", { name: /事实/ }).click();
  await expect(page.getByLabel("要点")).toBeVisible();
  await kind.click();
  await page.getByRole("option", { name: /习惯/ }).click();
  await page.getByLabel("一句话习惯").fill("交付 CSV 前检查 UTF-8 BOM");
  await page.getByRole("button", { name: "保存" }).click();
  await expect(
    page.getByText("交付 CSV 前检查 UTF-8 BOM").first(),
  ).toBeVisible();

  await page.getByRole("tab", { name: "事实 Facts" }).click();
  await page.getByRole("button", { name: "新增一条事实" }).click();
  await page.getByLabel("要点").fill("这个仓库使用 pnpm");
  await page.getByRole("button", { name: "保存" }).click();
  await expect(page.getByText("这个仓库使用 pnpm")).toBeVisible();
  await page.getByLabel("搜索习惯或事实").fill("pnpm");
  await page.getByRole("button", { name: "搜索" }).click();
  await expect(page.getByText("这个仓库使用 pnpm")).toBeVisible();
  await expectNoOverflow(page);

  // A temporary revocation is reversible across reloads and stays searchable.
  const toggle = page.getByRole("button", {
    name: "启用记忆 这个仓库使用 pnpm",
  });
  await expect(toggle).toHaveAttribute("aria-pressed", "true");
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-pressed", "false");
  await page.reload();
  await expect(toggle).toHaveAttribute("aria-pressed", "false");
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-pressed", "true");
  await page.reload();
  await expect(toggle).toHaveAttribute("aria-pressed", "true");

  // Phone viewport: zero horizontal overflow on both tabs.
  await page.setViewportSize({ width: 390, height: 844 });
  await expectNoOverflow(page);
  await page.getByRole("tab", { name: "习惯 Habits" }).click();
  await expect(page.getByRole("region", { name: "越用越好" })).toBeVisible();
  await expectNoOverflow(page);
});
