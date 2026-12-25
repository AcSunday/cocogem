import { expect, test, type Page } from "@playwright/test";
import { openSettings } from "./helpers";
import setup from "./setup";

let baseURL = "";
let cleanup: (() => Promise<void>) | undefined;
test.beforeAll(async () => {
  const previous = process.env.COCOGEM_TEST_BASE;
  cleanup = await setup();
  baseURL = process.env.COCOGEM_TEST_BASE!;
  process.env.COCOGEM_TEST_BASE = previous;
});
test.afterAll(async () => await cleanup?.());

async function signIn(page: Page) {
  const status = await (await page.request.get(`${baseURL}/auth/status`)).json();
  const auth = await (
    await page.request.post(
      `${baseURL}${status.initialized ? "/auth/login" : "/auth/setup"}`,
      { data: { password: "prism-ui-e2e-password" } },
    )
  ).json();
  await page.context().addCookies((await page.request.storageState()).cookies);
  return { "X-CSRF-Token": auth.csrf_token as string };
}

test("Prism home cat petting fires ephemeral toast without entering notifications, portal workspace menu is unoccluded, conversation unread & controls persist", async ({
  page,
}) => {
  const headers = await signIn(page);
  const ws = await (
    await page.request.post(`${baseURL}/api/v1/workspaces`, {
      headers,
      data: { name: "棱镜验收空间" },
    })
  ).json();
  // Create the unread-test thread FIRST so it stays second in the list
  // (the newer thread is auto-selected when opening the Conversations tab).
  const th = await (
    await page.request.post(`${baseURL}/api/v1/workspaces/${ws.id}/threads`, {
      headers,
      data: { title: "未读持久化验证" },
    })
  ).json();
  const th1 = await (
    await page.request.post(`${baseURL}/api/v1/workspaces/${ws.id}/threads`, {
      headers,
      data: { title: "当前打开会话" },
    })
  ).json();
  expect(th1.id).toBeTruthy();

  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${baseURL}/w/${ws.id}`);

  // 1. Home renders 5 transparent cat avatars & petting fires ephemeral top-right toast without creating a persistent notification.
  await expect(page.locator('img[src*="portrait-"]')).toHaveCount(5);
  await page.getByRole("button", { name: "奶牛猫" }).click();
  const toastStack = page.getByTestId("toast-stack");
  await expect(toastStack).toBeVisible();
  await expect(toastStack).toContainText("摸了摸奶牛猫");
  await expect(toastStack).toContainText("呼噜呼噜，好感度与专注力 +1");

  await page.getByTestId("notif-bell-btn").click();
  const drawer = page.getByTestId("notification-drawer");
  await expect(drawer).toBeVisible();
  await expect(drawer).not.toContainText("摸了摸奶牛猫");
  await page.getByRole("button", { name: "关闭通知中心" }).click();

  // 2. Portal WorkspaceMenu renders directly in document.body above composer with zero occlusion.
  await page.getByRole("button", { name: "选择工作空间" }).click();
  const menu = page.getByTestId("workspace-menu-popover");
  await expect(menu).toBeVisible();
  expect(
    await menu.evaluate((node) => node.parentElement === document.body),
  ).toBe(true);
  await page.getByRole("button", { name: "关闭工作空间菜单" }).click();

  // 3. Conversation sidebar: Count -> ··· -> +, clean empty draft, single toggle, persisted unread dot.
  await page.getByRole("tab", { name: "会话", exact: true }).click();
  await expect(
    page.getByTestId("conv-sidebar-collapse-btn"),
  ).toBeVisible();
  await expect(page.getByTestId("conv-sidebar-expand-btn")).toHaveCount(0);

  const count = page.getByTestId(`ws-thread-count-${ws.id}`);
  const wsMenuBtn = page.getByTestId(`ws-menu-btn-${ws.id}`);
  const newBtn = page.getByTestId(`ws-new-thread-${ws.id}`);
  const [cb, mb, nb] = await Promise.all([
    count.boundingBox(),
    wsMenuBtn.boundingBox(),
    newBtn.boundingBox(),
  ]);
  expect(cb!.x).toBeLessThan(mb!.x);
  expect(mb!.x).toBeLessThan(nb!.x);

  // Clicking + opens clean draft focused on composer with zero modals.
  await newBtn.click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.locator("#composer-input")).toBeFocused();

  // Mark thread unread and verify persistence across reload.
  await page
    .getByRole("button", { name: `更多会话操作：${th.title}` })
    .click();
  await page.getByRole("menuitem", { name: "标为未读" }).click();
  await expect(page.getByTestId(`thread-unread-dot-${th.id}`)).toBeVisible();

  await page.reload();
  await page.getByRole("tab", { name: "会话", exact: true }).click();
  // Select the other thread if th was auto-selected so th stays unread until manual action.
  const other = page.getByRole("button", { name: "当前打开会话", exact: true });
  await expect(other).toBeVisible();
  if (!(await page.getByTestId(`thread-unread-dot-${th.id}`).isVisible())) {
    await other.click();
    await page
      .getByRole("button", { name: `更多会话操作：${th.title}` })
      .click();
    await page.getByRole("menuitem", { name: "标为未读" }).click();
    await page.reload();
    await page.getByRole("tab", { name: "会话", exact: true }).click();
  }
  await expect(page.getByTestId(`thread-unread-dot-${th.id}`)).toBeVisible();

  await page
    .getByRole("button", { name: `更多会话操作：${th.title}` })
    .click();
  await page.getByRole("menuitem", { name: "标为已读" }).click();
  await expect(page.getByTestId(`thread-unread-dot-${th.id}`)).toHaveCount(0);

  // 4. Insights unified tabs: Usage -> Learning summary bar -> in-page Settings.
  await page.getByRole("tab", { name: "洞察", exact: true }).click();
  await expect(
    page.getByRole("region", { name: "Tokens 用量统计" }),
  ).toBeVisible();
  await page.getByRole("tab", { name: "越用越好", exact: true }).click();
  await expect(page.getByLabel("记忆总览统计")).toBeVisible();
  const settings = await openSettings(page);
  await expect(settings.getByRole("tab", { name: "外观" })).toBeVisible();
});
