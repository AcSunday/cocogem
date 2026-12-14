import { expect, test, type Locator, type Page } from "@playwright/test";
import { mkdir } from "node:fs/promises";
import type { Agent } from "../src/api/client";
import setup from "./setup";

const OUT = process.env.PRISM_OUT ?? "test-results/prism";
let baseURL = "";
let cleanup: (() => Promise<void>) | undefined;
test.beforeAll(async () => {
  const previous = process.env.COCOGEM_TEST_BASE;
  cleanup = await setup();
  baseURL = process.env.COCOGEM_TEST_BASE!;
  process.env.COCOGEM_TEST_BASE = previous;
});
test.afterAll(async () => await cleanup?.());

async function auth(page: Page) {
  const status = await (
    await page.request.get(baseURL + "/auth/status")
  ).json();
  const r = await page.request.post(
    baseURL + (status.initialized ? "/auth/login" : "/auth/setup"),
    {
      data: { password: "prism-capture-password" },
    },
  );
  expect(r.ok()).toBe(true);
  const session = await r.json();
  await page.context().addCookies((await page.request.storageState()).cookies);
  return { "X-CSRF-Token": session.csrf_token as string };
}
async function verticalGap(above: Locator, below: Locator) {
  for (const locator of [above, below]) {
    await locator.evaluate((node) =>
      Promise.all(node.getAnimations().map((effect) => effect.finished)),
    );
  }
  const top = (await above.boundingBox())!;
  return (await below.boundingBox())!.y - top.y - top.height;
}

async function shot(page: Page, name: string) {
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
  for (const mode of ["light", "dark"]) {
    await page.evaluate((value) => {
      document.documentElement.dataset.appearance = value;
    }, mode);
    await expect(page.locator("html")).toHaveCSS("color-scheme", mode);
    const width = await page.evaluate(
      () => document.documentElement.scrollWidth,
    );
    expect(width, name).toBeLessThanOrEqual(page.viewportSize()!.width);
    const suffix = mode === "dark" ? "-dark" : "";
    await page.screenshot({
      path: `${OUT}/${name}${suffix}.png`,
      animations: "disabled",
    });
  }
}

test("Prism desktop and phone layouts", async ({ page }) => {
  test.setTimeout(300000);
  await mkdir(OUT, { recursive: true });
  const headers = await auth(page);
  const ws = await (
    await page.request.post(baseURL + "/api/v1/workspaces", {
      headers,
      data: {
        name: "猫猫研究室",
        description: "研究多 Agent 协作的接力与质疑机制。",
      },
    })
  ).json();
  for (const [title, goal] of [
    ["整理资料与需求", "整理任务交互的需求，保留用户约束并形成验收条目。"],
    ["复核执行边界", "复核项目内自主的边界说明与授权记录。"],
    ["交付设计记录", "交付一份可以核对的设计记录。"],
  ] as const)
    await page.request.post(`${baseURL}/api/v1/workspaces/${ws.id}/tasks`, {
      headers,
      data: { request_id: crypto.randomUUID(), title, goal },
    });

  const desktop = { width: 1440, height: 900 };
  const mobile = { width: 430, height: 932 };
  await page.setViewportSize(desktop);

  await page.goto(`${baseURL}/w/${ws.id}`);
  await expect(page.getByRole("region", { name: "项目摘要" })).toBeVisible();
  await expect(page.getByText(/可以描述你需要的分工/)).toHaveCount(0);
  // The isolated browser server provides Claude for every member.
  const home = page.locator("main[data-view=home]");
  await expect(home.locator('img[src*="portrait-"]')).toHaveCount(5);
  await expect(home.locator("[data-cli]")).toHaveCount(0);
  const stack = page.getByRole("button", { name: "成员 5", exact: true });
  await expect(stack.locator("[data-cli]")).toHaveCount(0);
  const summary = home.getByRole("region", { name: "项目摘要" });
  const firstCard = home.getByRole("button", { name: /比较自己实现/ });
  const lastCard = home.getByRole("button", { name: /分析示例仓库/ });
  const blocks = home
    .locator("[data-composer]")
    .or(firstCard)
    .or(lastCard)
    .or(summary);
  for (const width of [960, desktop.width]) {
    await page.setViewportSize({ ...desktop, width });
    const [input, left, right, panel] = await blocks.evaluateAll((nodes) =>
      nodes.map((node) => {
        const { x, width } = node.getBoundingClientRect();
        return { x, width };
      }),
    );
    expect(panel.x).toBeCloseTo(input.x, 0);
    expect(panel.width).toBeCloseTo(input.width, 0);
    expect(panel.x).toBeCloseTo(left.x, 0);
    expect(panel.x + panel.width).toBeCloseTo(right.x + right.width, 0);
  }
  await shot(page, "web-home");

  const goal = "权限审批浏览器验收：读取项目外文件并交付审批结果。";
  const task = (
    await (
      await page.request.post(`${baseURL}/api/v1/workspaces/${ws.id}/tasks`, {
        headers,
        data: { request_id: crypto.randomUUID(), title: "验证接力边界", goal },
      })
    ).json()
  ).task;
  await page.request.post(`${baseURL}/api/v1/tasks/${task.id}/start`, {
    headers,
    data: { request_id: crypto.randomUUID() },
  });
  const detail = await (
    await page.request.get(`${baseURL}/api/v1/tasks/${task.id}`)
  ).json();
  const threadURL = `${baseURL}/w/${ws.id}/t/${detail.task.thread_id}`;
  await page.goto(threadURL);
  await page
    .getByRole("button", { name: "仅本次允许" })
    .first()
    .waitFor({ timeout: 30000 });
  const panelToggle = page.getByRole("button", {
    name: /打开协作面板|收起协作面板/,
  });
  if (await panelToggle.count()) {
    const label = await panelToggle.first().getAttribute("aria-label");
    if (label?.includes("打开")) await panelToggle.first().click();
  }
  await shot(page, "web-conversation");

  await page.setViewportSize(mobile);
  await page.goto(threadURL);
  const review = page.getByRole("button", { name: "处理", exact: true });
  await expect(review).toBeVisible();
  const composer = page.locator("[data-composer]");
  const bar = page.getByRole("region", { name: "需要你授权" });
  expect(await verticalGap(bar, composer)).toBeCloseTo(10, 0);
  await shot(page, "app-conversation");
  await review.click();
  await expect(page.getByRole("dialog", { name: "待处理授权" })).toBeVisible();
  await shot(page, "app-permission");
  await page.keyboard.press("Escape");
  await page.setViewportSize(desktop);
  await page.goto(threadURL);
  await page.getByRole("button", { name: "仅本次允许" }).first().click();
  await expect(page.getByRole("button", { name: "仅本次允许" })).toHaveCount(0);

  await page.goto(`${baseURL}/w/${ws.id}?view=tasks`);
  await page.getByRole("heading", { name: "任务清单" }).first().waitFor();
  await expect(
    page
      .getByTestId("conversation-timeline")
      .getByText("整理资料与需求", { exact: true }),
  ).toBeVisible();
  await shot(page, "web-tasks");

  await page
    .getByTestId("conversation-timeline")
    .getByRole("button", { name: "验证接力边界", exact: true })
    .click();
  await page
    .getByRole("button", { name: "去验收", exact: true })
    .first()
    .waitFor({ timeout: 30000 });
  for (const name of ["关联会话", "预算"]) {
    const fact = page
      .locator("dl > div")
      .filter({ has: page.getByText(name, { exact: true }) });
    const insets = await fact.evaluate((row) => {
      const { top, bottom } = row.getBoundingClientRect();
      const cell = row.querySelector("dd")!.getBoundingClientRect();
      return [cell.top - top, bottom - cell.bottom];
    });
    expect(Math.min(...insets)).toBeGreaterThanOrEqual(8);
  }
  await shot(page, "web-task-detail");

  await page.goto(`${baseURL}/w/${ws.id}?view=usage`);
  await expect(
    page.getByRole("heading", { name: "最近执行明细" }),
  ).toBeVisible();
  const portrait = page
    .getByRole("region", { name: "Tokens 用量统计" })
    .locator("img")
    .first();
  await expect(portrait).toBeVisible();
  await portrait.evaluate((img: HTMLImageElement) => img.decode());
  await shot(page, "web-usage");

  await page.setViewportSize(mobile);
  await page.goto(`${baseURL}/w/${ws.id}`);
  await page.getByLabel("输入问题").waitFor();
  await expect(
    page.getByRole("button", { name: /验证接力边界/ }).first(),
  ).toBeVisible();
  const logo = page.locator('h1 img[src="/favicon.svg"]');
  await expect(logo).toBeVisible();
  const nav = page.getByRole("navigation", { name: "项目视图" });
  expect(await verticalGap(composer, nav)).toBeCloseTo(12, 0);
  const dock = (await composer.boundingBox())!;
  expect(dock.height).toBeCloseTo(52, 0);
  expect(dock.width).toBeCloseTo((await nav.boundingBox())!.width, 0);
  await expect(page.locator('main[data-view="home"]')).toHaveCSS(
    "overflow-y",
    "visible",
  );
  await expect(page.locator("[data-phone-home]")).toHaveCSS(
    "overflow-y",
    "auto",
  );
  const rowAvatar = page
    .locator("[data-phone-home] button")
    .filter({ hasText: "验证接力边界" })
    .locator("img");
  await expect(rowAvatar).toHaveCSS("width", "36px");
  await expect(rowAvatar).toHaveCSS("height", "36px");
  await shot(page, "app-home");
  const input = page.getByLabel("输入问题");
  const plan = composer.getByRole("button", { name: "仅规划" });
  await expect(plan).toBeHidden();
  await input.click();
  await expect(input).toBeFocused();
  await expect(plan).toBeVisible();
  await expect(
    composer.getByRole("combobox", { name: "权限模式" }),
  ).toBeVisible();
  await shot(page, "app-home-editing");
  await input.fill("保留草稿");
  await input.blur();
  await expect(plan).toBeVisible();
  await input.fill("");
  await input.blur();
  await expect(plan).toBeHidden();
  await composer.locator('input[type="file"]').setInputFiles({
    name: "notes.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("Notes"),
  });
  await expect(plan).toBeVisible();
  await composer.getByRole("button", { name: "移除资料 notes.txt" }).click();
  await expect(plan).toBeHidden();
  await page.goto(`${baseURL}/w/${ws.id}?view=tasks`);
  await expect(
    page
      .getByTestId("conversation-timeline")
      .getByText("整理资料与需求", { exact: true }),
  ).toBeVisible();
  await shot(page, "app-tasks");
  const toSelect = page.locator("[data-task-title]").first();
  await toSelect.hover();
  await page.mouse.down();
  await expect(page.getByText("已选 1 项")).toBeVisible();
  await page.mouse.up();
  await expect(page.getByRole("checkbox").first()).toBeChecked();
  await shot(page, "app-selection");
  await page.getByRole("button", { name: "退出选择" }).click();
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page
    .getByTestId("conversation-timeline")
    .getByRole("button", { name: "验证接力边界", exact: true })
    .click();
  const title = page.getByRole("heading", {
    name: "验证接力边界",
    exact: true,
  });
  await expect(title).toBeVisible();
  await expect(
    page.getByText("任务清单", { exact: true }).filter({ visible: true }),
  ).toHaveCount(0);
  expect(await title.evaluate((node) => node.getAnimations().length)).toBe(0);
  await expect(
    page.getByRole("button", { name: "去验收", exact: true }).first(),
  ).toBeVisible();
  await shot(page, "app-task-detail");

  // Exercise the same UI with a mixed roster without changing any runner.
  const rosterURL = `${baseURL}/api/v1/workspaces/${ws.id}/agents`;
  const { items }: { items: Agent[] } = await (
    await page.request.get(rosterURL)
  ).json();
  const examples = [
    { executor: "claude", badge: "C", title: "周报数据核对" },
    { executor: "codex", badge: "X", title: "协作流程复盘" },
    { executor: "agy", badge: "A", title: task.title },
    { executor: "opencode", badge: "O", title: "任务清单布局" },
    { executor: "pi", badge: "π", title: "工作区成员配置" },
  ];
  expect(items).toHaveLength(examples.length);
  const mixed = items.map((agent, index) => ({
    ...agent,
    executor: examples[index].executor,
  }));
  await page.route(rosterURL, (route) =>
    route.fulfill({ json: { items: mixed } }),
  );
  await page.setViewportSize(desktop);
  await page.goto(`${baseURL}/w/${ws.id}`);
  await expect(page.getByRole("region", { name: "项目摘要" })).toBeVisible();
  await expect(stack.locator("[data-cli]")).toHaveCount(0);
  const crewBadges = home.locator("[data-cli]");
  await expect(crewBadges).toHaveCount(5);
  expect(
    await crewBadges.evaluateAll((nodes) =>
      nodes.map((node) => node.getAttribute("data-cli")),
    ),
  ).toEqual(examples.map(({ badge }) => badge));
  await shot(page, "web-home-mixed");

  for (const [index, { title }] of examples.entries()) {
    if (title === task.title) continue;
    const coordinator = mixed[index].id;
    const result = await page.request.post(
      `${baseURL}/api/v1/workspaces/${ws.id}/threads`,
      {
        headers,
        data: { title, agent_ids: [coordinator], coordinator_id: coordinator },
      },
    );
    expect(result.ok()).toBeTruthy();
  }
  await page.setViewportSize(mobile);
  await page.goto(`${baseURL}/w/${ws.id}`);
  for (const { title, badge } of examples) {
    const row = home.getByRole("button").filter({ hasText: title });
    await expect(row.locator("[data-cli]")).toHaveAttribute("data-cli", badge);
  }
  await expect(stack.locator("[data-cli]")).toHaveCount(0);
  await shot(page, "app-home-mixed");
  const rows = home.locator("[data-phone-home] button").filter({
    has: page.locator("strong"),
  });
  await expect(rows.getByRole("status")).toHaveCount(1);
  for (const width of [mobile.width, 360]) {
    await page.setViewportSize({ ...mobile, width });
    const positions = await rows.evaluateAll((buttons) =>
      buttons.map((button) => {
        const row = button.getBoundingClientRect();
        const title = button.querySelector("strong")!.getBoundingClientRect();
        return { height: row.height, titleTop: title.top - row.top };
      }),
    );
    expect(positions).toHaveLength(examples.length);
    for (const position of positions) {
      expect(position).toEqual(positions[0]);
      expect(position.titleTop).toBeLessThanOrEqual(14);
    }
  }
});
