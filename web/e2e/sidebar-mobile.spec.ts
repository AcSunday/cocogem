import { waitForEntry } from "./helpers";
import { expect, test, type Page } from "@playwright/test";
import { mkdir } from "node:fs/promises";
import setup from "./setup";

const SHOTS = "/tmp/cocogem-supervision";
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

async function createConversation(page: Page, name: string) {
  const status = await (
    await page.request.get(`${baseURL}/auth/status`)
  ).json();
  const auth = await (
    await page.request.post(
      `${baseURL}${status.initialized ? "/auth/login" : "/auth/setup"}`,
      {
        data: { password: "sidebar-mobile-password" },
      },
    )
  ).json();
  const headers = {
    "Content-Type": "application/json",
    "X-CSRF-Token": auth.csrf_token,
  };
  const directories = await (
    await page.request.get(`${baseURL}/api/v1/directories`)
  ).json();
  const workspace = await (
    await page.request.post(`${baseURL}/api/v1/workspaces`, {
      headers,
      data: {
        name,
        description: "",
        root: directories.items[0].path,
      },
    })
  ).json();
  const members = await (
    await page.request.get(
      `${baseURL}/api/v1/workspaces/${workspace.id}/agents`,
    )
  ).json();
  const member = members.items[0];
  const thread = await (
    await page.request.post(
      `${baseURL}/api/v1/workspaces/${workspace.id}/threads`,
      {
        headers,
        data: {
          title: "移动侧栏会话",
          agent_ids: [member.id],
          coordinator_id: member.id,
        },
      },
    )
  ).json();

  return baseURL + "/w/" + workspace.id + "/t/" + thread.id;
}

test("the mobile drawer shows a tappable new-conversation + control", async ({
  page,
}) => {
  const url = await createConversation(page, "移动侧栏验收");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(url);
  const singleMember = page.getByRole("group", {
    name: "会话成员",
    exact: true,
  });
  await expect(
    singleMember.getByRole("button", { name: /^只看 / }),
  ).toHaveCount(1);
  await expect(singleMember.getByText(/位成员/)).toHaveCount(0);
  const sidebar = page.getByRole("complementary", { name: "会话导航" });
  const expand = page.getByRole("button", { name: "展开会话栏" });
  await expand.click();
  const add = sidebar.locator('[data-testid^="ws-new-thread-"]').first();
  await expect(add).toBeVisible();
  await waitForEntry(add);
  const box = await add.boundingBox();
  expect(box).not.toBeNull();
  // The icon target must stay at least 24x24 inside the open drawer.
  expect(box!.width).toBeGreaterThanOrEqual(24);
  expect(box!.height).toBeGreaterThanOrEqual(24);
  expect(box!.x).toBeGreaterThanOrEqual(0);
  expect(box!.x + box!.width).toBeLessThanOrEqual(390);
  await page.screenshot({ path: `${SHOTS}/sidebar-mobile-drawer.png` });
});

test("tablet navigation starts unobstructed and closes after selecting a conversation", async ({
  page,
}) => {
  const url = await createConversation(page, "平板侧栏验收");
  await page.setViewportSize({ width: 768, height: 1024 });
  await page.goto(url);
  const expand = page.getByRole("button", { name: "展开会话栏" });
  const sidebar = page.getByRole("complementary", { name: "会话导航" });
  await expect(expand).toBeVisible();
  await expand.click();
  await sidebar
    .getByRole("region", { name: "平板侧栏验收" })
    .getByRole("button", { name: "移动侧栏会话", exact: true })
    .click();
  await expect(sidebar).toBeHidden();
  await expect(expand).toBeVisible();
  for (const width of [768, 375]) {
    await page.setViewportSize({ width, height: 844 });
    const trigger = page.getByRole("button", {
      name: "切换查看视角或跳转位置",
    });
    await trigger.focus();
    await trigger.press("ArrowDown");
    const panel = page.getByRole("dialog", { name: "视角与定位菜单" });
    await expect(panel.getByRole("radio", { checked: true })).toBeFocused();
    await expect(panel).toBeInViewport({ ratio: 1 });
    const header = trigger.locator("xpath=ancestor::header");
    expect(
      await header.evaluate((node) => node.scrollWidth - node.clientWidth),
    ).toBeLessThanOrEqual(1);
    await page.keyboard.press("Escape");
    await expect(trigger).toBeFocused();
  }
  const tasks = page.getByRole("tab", { name: "任务", exact: true });
  await tasks.click();
  await expect(tasks).toHaveAttribute("aria-selected", "true");
});
