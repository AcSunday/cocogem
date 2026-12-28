import { mkdir } from "node:fs/promises";
import { expect, test, type Page } from "@playwright/test";
import { closeSettings, openSettings } from "./helpers";
import setup from "./setup";

const PASSWORD = "ui-rest-password";
const SHOTS = "/tmp/cocogem-supervision";
const STREAM_FIRST = "流式第一段：可见的阶段性正文。";
const STREAM_SECOND = "流式第二段：持续追加的正文。";
let baseURL = "";
let cleanup: (() => Promise<void>) | undefined;

test.beforeAll(async () => {
  const previous = process.env.COCOGEM_TEST_BASE;
  cleanup = await setup();
  baseURL = process.env.COCOGEM_TEST_BASE!;
  process.env.COCOGEM_TEST_BASE = previous;
  await mkdir(SHOTS, { recursive: true });
});
test.afterAll(async () => cleanup?.());

/** Resolves a theme token the same way the browser would paint it. */
async function themeColor(page: Page, token: string) {
  return page.evaluate((name) => {
    const probe = document.createElement("div");
    probe.style.backgroundColor = `var(${name})`;
    document.body.append(probe);
    const color = getComputedStyle(probe).backgroundColor;
    probe.remove();
    return color;
  }, token);
}

async function authenticate(page: Page) {
  const status = await (
    await page.request.get(`${baseURL}/auth/status`)
  ).json();
  const path = status.initialized ? "/auth/login" : "/auth/setup";
  const response = await page.request.post(`${baseURL}${path}`, {
    data: { password: PASSWORD },
  });
  if (!response.ok())
    throw new Error(`authentication failed: ${response.status()}`);
  const system = await (
    await page.request.get(`${baseURL}/api/v1/system`)
  ).json();
  await page.goto(baseURL);
  return system.csrf_token as string;
}

async function api(
  page: Page,
  csrf: string,
  method: string,
  path: string,
  data?: unknown,
) {
  const response = await page.request.fetch(`${baseURL}${path}`, {
    method,
    headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf },
    data: data === undefined ? undefined : JSON.stringify(data),
  });
  if (!response.ok())
    throw new Error(
      `${method} ${path}: ${response.status()} ${await response.text()}`,
    );
  return response.json();
}

test("run status, stop control, mentions, trash lifecycle and settings screenshots", async ({
  page,
}) => {
  test.setTimeout(180000);
  const csrf = await authenticate(page);
  await expect(
    page.getByRole("heading", { name: "把问题交给一个团队。" }),
  ).toBeVisible();
  const directories = await api(page, csrf, "GET", "/api/v1/directories");
  const workspace = await api(page, csrf, "POST", "/api/v1/workspaces", {
    name: "UI 剩余验收",
    description: "",
    root: directories.items[0].path,
  });
  const members = await api(
    page,
    csrf,
    "GET",
    `/api/v1/workspaces/${workspace.id}/agents`,
  );
  expect(members.items.length).toBeGreaterThan(1);
  const ids = members.items.map((member: { id: string }) => member.id);
  const member = members.items[0];
  const mentionMember = members.items[1];
  const thread = await api(
    page,
    csrf,
    "POST",
    `/api/v1/workspaces/${workspace.id}/threads`,
    {
      title: "UI 状态验收",
      agent_ids: ids,
      coordinator_id: member.id,
    },
  );
  await page.goto(`${baseURL}/w/${workspace.id}/t/${thread.id}`);
  await expect(
    page.getByRole("heading", { name: "UI 状态验收", exact: true }),
  ).toBeVisible();

  const sidebar = page.getByRole("complementary", { name: "会话导航" });
  // Re-selecting the current conversation must not clear its loaded content.
  await sidebar
    .getByRole("button", { name: "UI 状态验收", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "UI 状态验收", exact: true }),
  ).toBeVisible();
  await sidebar
    .getByRole("button", { name: "UI 状态验收", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "UI 状态验收", exact: true }),
  ).toBeVisible();
  const wsGroup = sidebar.locator(`[data-workspace-group="${workspace.id}"]`);
  const wsActions = wsGroup.locator(
    `[data-testid="ws-menu-btn-${workspace.id}"]`,
  );
  const newThread = wsGroup.locator(
    `[data-testid="ws-new-thread-${workspace.id}"]`,
  );
  const search = sidebar.getByLabel("搜索会话");

  // Workspace group header displays Count -> ··· actions -> + clean draft button.
  await expect(
    wsGroup.locator(`[data-testid="ws-thread-count-${workspace.id}"]`),
  ).toHaveText(/^\d+$/);
  await expect(wsActions).toBeVisible();
  await expect(newThread).toBeEnabled();
  await expect(newThread).toHaveAttribute("title", "新建会话");
  await page.screenshot({ path: `${SHOTS}/final-sidebar-desktop.png` });

  // Topbar exposes the five Prism deck tabs.
  for (const name of ["总览", "会话", "任务", "研发室", "洞察"]) {
    await expect(page.getByRole("tab", { name, exact: true })).toBeVisible();
  }

  await search.fill("不存在的会话标题");
  await expect(
    sidebar.getByRole("button", { name: "UI 状态验收", exact: true }),
  ).toHaveCount(0);
  await search.clear();
  await expect(
    sidebar.getByRole("button", { name: "UI 状态验收", exact: true }),
  ).toBeVisible();

  const input = page.getByLabel("输入问题");
  const send = page.getByRole("button", { name: "发送", exact: true });
  await input.fill(`请 @${mentionMember.handle} 复核协作成本。`);
  await page.mouse.move(1, 1);
  const sendColor = await send.evaluate(
    (element) => getComputedStyle(element).backgroundColor,
  );
  await send.click();
  await expect(page.getByTestId("run-status")).toHaveText("已完成", {
    timeout: 30000,
  });

  // The run summary opens from the pill itself, not from its full-width row.
  const footerWrap = page.locator('[class*="run-footer-badge-wrap"]').first();
  const footerBadge = page
    .getByRole("button", { name: "查看协作摘要详情" })
    .first();
  const footerPopover = page.locator('[class*="run-footer-popover"]').first();
  await footerWrap.hover({ position: { x: 4, y: 12 } });
  await expect(footerPopover).toBeHidden();
  await footerBadge.hover();
  await expect(footerPopover).toBeVisible();
  await page.mouse.move(1, 1);
  await expect(footerPopover).toBeHidden();

  // Real render data resolves the @ text to the member's avatar and profile.
  const mention = page
    .getByText(`@${mentionMember.handle}`, { exact: true })
    .first();
  await mention.focus();
  const tooltip = page.getByRole("tooltip");
  await expect(tooltip).toContainText(mentionMember.display_name);
  await expect(tooltip).toContainText(`@${mentionMember.handle}`);
  // The card is fixed to the viewport and hits above the top bar, so its
  // top-left corner must not be covered by another surface.
  const box = await tooltip.boundingBox();
  expect(box).not.toBeNull();
  const viewport = page.viewportSize()!;
  expect(box!.x).toBeGreaterThanOrEqual(8);
  expect(box!.y).toBeGreaterThanOrEqual(8);
  expect(box!.x + box!.width).toBeLessThanOrEqual(viewport.width - 8);
  expect(
    await page.evaluate(
      ({ x, y }) => {
        const tip = document.querySelector('[role="tooltip"]');
        const hit = document.elementFromPoint(x, y);
        return !!tip && !!hit && tip.contains(hit);
      },
      { x: box!.x + 4, y: box!.y + 4 },
    ),
  ).toBe(true);
  await page.keyboard.press("Escape");
  await page.screenshot({ path: `${SHOTS}/ui-rest-conversation-light.png` });

  await input.fill("等待取消：请保持运行直到我停止。");
  await send.click();
  const stop = page.getByRole("button", { name: "停止协作" });
  await expect(stop).toBeVisible({ timeout: 15000 });
  await expect(
    sidebar.getByRole("status", { name: "运行状态：执行中" }),
  ).toBeVisible({ timeout: 15000 });
  await page.mouse.move(1, 1);
  await expect
    .poll(() =>
      stop.evaluate((element) => getComputedStyle(element).backgroundColor),
    )
    .toBe("rgb(20, 26, 36)");
  await expect(stop.locator("rect")).toHaveAttribute("fill", "currentColor");
  await stop.click();
  await expect(page.getByTestId("run-status")).toHaveText("已停止", {
    timeout: 30000,
  });
  await expect(
    sidebar.getByRole("status", { name: "运行状态：执行中" }),
  ).toHaveCount(0, { timeout: 30000 });

  // Service tab restores install/connection diagnostics and the lock entry.
  const settings = await openSettings(page);
  await settings.getByRole("button", { name: "服务", exact: true }).click();
  await settings.getByRole("button", { name: "查看服务运行说明" }).hover();
  await expect(page.getByRole("tooltip")).toContainText(/已安装不代表模型连通/);
  await page.mouse.move(1, 1);
  await expect(settings.getByText(/连接未验证/).first()).toBeVisible();
  await expect(
    settings.getByRole("button", { name: "锁定工作空间" }),
  ).toBeVisible();
  const verifyControls = [
    settings.getByRole("combobox", { name: "验证 CLI" }),
    settings.getByRole("textbox", { name: "验证模型" }),
    settings.getByRole("button", { name: "验证连接", exact: true }),
  ];
  for (const control of verifyControls) await expect(control).toBeVisible();
  const rects = await Promise.all(
    verifyControls.map((control) => control.boundingBox()),
  );
  for (const rect of rects.slice(1)) {
    expect(rect!.y).toBeCloseTo(rects[0]!.y, 0);
    expect(rect!.height).toBeCloseTo(rects[0]!.height, 0);
  }
  await page.screenshot({
    path: `${SHOTS}/ui-rest-settings-service-light.png`,
  });
  await closeSettings(page, "总览");
  const appearanceSettings = await openSettings(page);
  await appearanceSettings
    .getByRole("button", { name: "深色", exact: true })
    .click();
  await closeSettings(page, "会话");

  // Capture the final dark sidebar state too.
  await page.mouse.move(1, 1);
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.screenshot({
    path: `${SHOTS}/final-sidebar-desktop-dark.png`,
    animations: "disabled",
  });

  // Seed one soft-deleted conversation, verify the trash labels, then save a
  // retention change that preserves the existing collaboration defaults.
  const doomed = await api(
    page,
    csrf,
    "POST",
    `/api/v1/workspaces/${workspace.id}/threads`,
    {
      title: "回收站验收",
      agent_ids: ids,
      coordinator_id: member.id,
    },
  );
  const batchDoomed = await api(
    page,
    csrf,
    "POST",
    `/api/v1/workspaces/${workspace.id}/threads`,
    {
      title: "回收站批量",
      agent_ids: ids,
      coordinator_id: member.id,
    },
  );
  await api(page, csrf, "DELETE", `/api/v1/threads/${doomed.id}`);
  await api(page, csrf, "DELETE", `/api/v1/threads/${batchDoomed.id}`);
  const before = await api(page, csrf, "GET", "/api/v1/settings");
  await openSettings(page);
  await settings.getByRole("button", { name: "回收站", exact: true }).click();
  await expect(settings.getByText("回收站验收")).toBeVisible();
  await expect(settings.getByText("回收站批量")).toBeVisible();
  await expect(
    settings.getByText("UI 剩余验收", { exact: true }).first(),
  ).toBeVisible();
  await expect(settings.getByText(/删除于 /).first()).toBeVisible();
  await expect(settings.getByText(/计划于 .* 自动清理/).first()).toBeVisible();
  await page.screenshot({
    path: `${SHOTS}/ui-rest-settings-trash-dark.png`,
  });
  const saved = page.waitForResponse(
    (response) =>
      response.url().endsWith("/api/v1/settings") &&
      response.request().method() === "PATCH",
  );
  await settings.getByLabel("回收站保留天数").fill("45");
  await settings.getByRole("button", { name: "保存保留周期" }).click();
  const request = (await saved).request();
  expect(request.headers()["if-match"]).toBe(String(before.revision));
  const body = request.postDataJSON();
  expect(body).toEqual({
    retention_days: 45,
  });
  await expect(
    settings.getByText("保留周期已保存，回收站中的清理时间已同步更新。"),
  ).toBeVisible();

  // Restoring a selected entry keeps settings open and refreshes the sidebar.
  await settings
    .getByRole("checkbox", { name: "选择会话：回收站验收" })
    .check();
  await settings.getByRole("button", { name: "恢复所选" }).click();
  await expect(settings.getByText("已恢复 1 个会话。")).toBeVisible();
  await expect(settings.getByText("回收站批量")).toBeVisible();
  await expect(settings).toBeVisible();
  await closeSettings(page, "会话");
  await expect(
    sidebar.getByRole("button", { name: "回收站验收", exact: true }),
  ).toBeVisible();

  // Deleting from the sidebar moves the conversation to the trash immediately.
  await sidebar
    .getByRole("button", { name: "回收站验收", exact: true })
    .hover();
  await page.getByRole("button", { name: "更多会话操作：回收站验收" }).click();
  await page.getByRole("menuitem", { name: "删除" }).click();
  await expect(page.getByRole("dialog", { name: "删除会话" })).toHaveCount(0);
  await expect(
    sidebar.getByRole("button", { name: "回收站验收", exact: true }),
  ).toHaveCount(0);

  // Select all restores every trashed conversation without closing settings.
  await openSettings(page);
  await settings.getByRole("button", { name: "回收站", exact: true }).click();
  await expect(settings.getByText("回收站验收")).toBeVisible();
  await expect(settings.getByText("回收站批量")).toBeVisible();
  await settings.getByRole("checkbox", { name: "全选" }).check();
  await expect(settings.getByText("已选 2 项")).toBeVisible();
  await settings.getByRole("button", { name: "恢复所选" }).click();
  await expect(settings.getByText("已恢复 2 个会话。")).toBeVisible();
  await expect(settings.getByText("回收站为空。")).toBeVisible();
  await expect(settings).toBeVisible();
  await closeSettings(page, "会话");
  await expect(
    sidebar.getByRole("button", { name: "回收站验收", exact: true }),
  ).toBeVisible();
  await expect(
    sidebar.getByRole("button", { name: "回收站批量", exact: true }),
  ).toBeVisible();

  // Move both back to the trash, then purge them only after the explicit
  // destructive confirmation.
  for (const title of ["回收站验收", "回收站批量"]) {
    await sidebar.getByRole("button", { name: title, exact: true }).hover();
    await page.getByRole("button", { name: `更多会话操作：${title}` }).click();
    await page.getByRole("menuitem", { name: "删除" }).click();
    await expect(
      sidebar.getByRole("button", { name: title, exact: true }),
    ).toHaveCount(0);
  }
  await openSettings(page);
  await settings.getByRole("button", { name: "回收站", exact: true }).click();
  await settings.getByRole("checkbox", { name: "全选" }).check();
  await expect(settings.getByText("已选 2 项")).toBeVisible();
  await settings.getByRole("button", { name: "永久删除所选" }).click();
  await expect(
    settings.getByRole("alertdialog", { name: "确认永久删除 2 个会话" }),
  ).toContainText("无法恢复");
  await settings.getByRole("button", { name: "确认永久删除" }).click();
  await expect(settings.getByText("回收站为空。")).toBeVisible();

  // The shortcut stays reachable without any horizontal rail.
  await page.setViewportSize({ width: 390, height: 844 });
  await settings.getByRole("button", { name: "返回设置" }).click();
  const serviceLink = settings.getByRole("button", {
    name: "服务",
    exact: true,
  });
  await serviceLink.scrollIntoViewIfNeeded();
  expect(
    await serviceLink.evaluate((tab) => {
      const box = tab.getBoundingClientRect();
      return box.width > 0 && box.left >= 0 && box.right <= innerWidth;
    }),
  ).toBe(true);
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
  await settings.getByRole("button", { name: "服务", exact: true }).click();
  await page.screenshot({ path: `${SHOTS}/ui-rest-settings-mobile.png` });
  const settingsBox = await settings.boundingBox();
  expect(settingsBox).not.toBeNull();
  expect(settingsBox!.x).toBeGreaterThanOrEqual(0);
  expect(settingsBox!.x + settingsBox!.width).toBeLessThanOrEqual(390);

  // The phone drawer keeps every top control inside the viewport.
  await closeSettings(page, "会话");
  await page.getByRole("button", { name: "展开会话栏", exact: true }).click();
  await expect(sidebar).toBeVisible();
  await expect(sidebar).toHaveCSS(
    "transform",
    /^(none|matrix\(1, 0, 0, 1, 0, 0\))$/,
  );
  const sidebarBox = await sidebar.boundingBox();
  expect(sidebarBox).not.toBeNull();
  expect(sidebarBox!.x).toBeGreaterThanOrEqual(0);
  expect(sidebarBox!.x + sidebarBox!.width).toBeLessThanOrEqual(390);
  for (const control of [wsActions, newThread, search]) {
    const box = await control.boundingBox();
    expect(box).not.toBeNull();
    expect(box!.x).toBeGreaterThanOrEqual(0);
    expect(box!.x + box!.width).toBeLessThanOrEqual(390);
  }
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);

  // Mobile keeps only duration and usage in the summary pill; tapping it
  // reveals the full details.
  await sidebar
    .getByRole("button", { name: "收起会话栏", exact: true })
    .click();
  const mobileFooterBadge = page
    .getByRole("button", { name: "查看协作摘要详情" })
    .last();
  await mobileFooterBadge.scrollIntoViewIfNeeded();
  await expect(
    mobileFooterBadge.locator('[class*="run-footer-identity"]'),
  ).toBeHidden();
  await expect(mobileFooterBadge).toContainText("秒");
  await expect(mobileFooterBadge).toContainText("用量");
  await page.screenshot({
    path: `${SHOTS}/ui-rest-conversation-mobile.png`,
    fullPage: false,
  });
  await mobileFooterBadge.click();
  const mobileFooterPopover = page
    .locator('[class*="run-footer-popover"]')
    .last();
  await expect(mobileFooterPopover).toBeVisible();
  await expect(mobileFooterPopover).toContainText("状态：已停止");
  await mobileFooterPopover.evaluate((node) =>
    Promise.all(node.getAnimations().map((animation) => animation.finished)),
  );
  const detailsBox = await mobileFooterPopover.boundingBox();
  expect(detailsBox).not.toBeNull();
  expect(detailsBox!.y).toBeGreaterThanOrEqual(0);
  expect(detailsBox!.y + detailsBox!.height).toBeLessThanOrEqual(844);
  expect(
    await page.evaluate(
      ({ x, y }) =>
        !!document
          .elementFromPoint(x, y)
          ?.closest('[class*="run-footer-popover"]'),
      { x: detailsBox!.x + 12, y: detailsBox!.y + 12 },
    ),
  ).toBe(true);
  await page.screenshot({
    path: `${SHOTS}/ui-rest-conversation-mobile-details.png`,
    fullPage: false,
  });
  await page.mouse.click(380, 300);
  await expect(mobileFooterPopover).toBeHidden();
});

test("streams staged assistant text while the run is active", async ({
  page,
}) => {
  test.setTimeout(120000);
  const csrf = await authenticate(page);
  const directories = await api(page, csrf, "GET", "/api/v1/directories");
  const workspace = await api(page, csrf, "POST", "/api/v1/workspaces", {
    name: "UI 流式验收",
    description: "",
    root: directories.items[0].path,
  });
  const members = await api(
    page,
    csrf,
    "GET",
    `/api/v1/workspaces/${workspace.id}/agents`,
  );
  const member = members.items[0];
  const thread = await api(
    page,
    csrf,
    "POST",
    `/api/v1/workspaces/${workspace.id}/threads`,
    {
      title: "流式界面验收",
      agent_ids: [member.id],
      coordinator_id: member.id,
    },
  );
  await page.goto(`${baseURL}/w/${workspace.id}/t/${thread.id}`);
  await expect(
    page.getByRole("heading", { name: "流式界面验收", exact: true }),
  ).toBeVisible();
  await expect(page.getByLabel("输入问题")).toBeVisible();

  // Sample the DOM in-page so the first 400ms frame cannot slip between
  // Playwright assertions; the text itself is persisted by the real fixture.
  await page.evaluate(
    ({ firstText, secondText }) => {
      const samples: {
        at: number;
        first: boolean;
        second: boolean;
        status: string;
      }[] = [];
      const sample = () => {
        // Task details can repeat the text inside a collapsed <details>; only
        // the rendered message cards count as user-visible stream progress.
        const text = [
          ...document.querySelectorAll(
            '[data-testid="conversation-timeline"] article',
          ),
        ]
          .map((element) => (element as HTMLElement).innerText)
          .join("\n");
        samples.push({
          at: Math.round(performance.now()),
          first: text.includes(firstText),
          second: text.includes(secondText),
          status:
            document
              .querySelector('[data-testid="run-status"]')
              ?.textContent?.trim() ?? "",
        });
      };
      const observer = new MutationObserver(sample);
      observer.observe(document.body, {
        subtree: true,
        childList: true,
        characterData: true,
        attributes: true,
      });
      Object.assign(window, {
        __streamSamples: samples,
        __streamObserver: observer,
      });
      sample();
    },
    { firstText: STREAM_FIRST, secondText: STREAM_SECOND },
  );

  await page
    .getByLabel("输入问题")
    .fill(`流式界面验收：请 @${member.handle} 分段输出阶段正文。`);
  await page.getByRole("button", { name: "发送", exact: true }).click();

  // The task detail under the collapsed process repeats the text; the message
  // card is the visible delivery and must receive both staged parts itself.
  const streamedMessage = page
    .getByRole("article")
    .filter({ hasText: STREAM_FIRST })
    .last();
  await expect(streamedMessage).toBeVisible({ timeout: 20000 });
  await expect(streamedMessage).toContainText(STREAM_SECOND, {
    timeout: 20000,
  });
  await expect(page.getByTestId("run-status")).toHaveText("已完成", {
    timeout: 30000,
  });

  const samples = await page.evaluate(() => {
    const state = window as unknown as {
      __streamSamples?: {
        at: number;
        first: boolean;
        second: boolean;
        status: string;
      }[];
      __streamObserver?: MutationObserver;
    };
    state.__streamObserver?.disconnect();
    return state.__streamSamples ?? [];
  });
  const firstOnly = samples.filter((sample) => sample.first && !sample.second);
  const secondSeen = samples.find((sample) => sample.second);
  expect(firstOnly.length).toBeGreaterThan(0);
  expect(secondSeen).toBeDefined();
  expect(firstOnly[0].at).toBeLessThan(secondSeen!.at);
  expect(firstOnly.some((sample) => sample.status === "执行中")).toBe(true);
  expect(
    samples.some((sample) => sample.second && sample.status === "执行中"),
  ).toBe(true);

  // The delivered message keeps both staged parts in order.
  const finalMessage = page
    .getByRole("article")
    .filter({ hasText: STREAM_FIRST })
    .last();
  await expect(finalMessage).toContainText(STREAM_FIRST);
  await expect(finalMessage).toContainText(STREAM_SECOND);
  const finalText = await finalMessage.innerText();
  expect(finalText.indexOf(STREAM_FIRST)).toBeGreaterThanOrEqual(0);
  expect(finalText.indexOf(STREAM_SECOND)).toBeGreaterThan(
    finalText.indexOf(STREAM_FIRST),
  );
});
