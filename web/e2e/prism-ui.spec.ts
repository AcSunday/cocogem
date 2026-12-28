import { expect, test, type Page } from "@playwright/test";
import { openSettings, waitForEntry } from "./helpers";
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
  const status = await (
    await page.request.get(`${baseURL}/auth/status`)
  ).json();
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
  const stage = page.getByTestId("home-cat-stage");
  await waitForEntry(stage);
  const fonts = await page.evaluate(async () => {
    await document.fonts.ready;
    return [
      ...new Set(
        Array.from(document.fonts)
          .filter((f) => f.status === "loaded")
          .map((f) => f.family),
      ),
    ];
  });
  expect(fonts).toEqual(
    expect.arrayContaining([
      "Space Grotesk",
      "IBM Plex Sans",
      "JetBrains Mono",
    ]),
  );
  const composer = page.locator("[data-composer]");
  await expect(composer).toHaveCSS("backdrop-filter", /blur\(/);
  await stage.evaluate((node) =>
    node.addEventListener("animationstart", (event) => {
      const animation = (event.target as Element)
        .getAnimations()
        .find(
          (effect) =>
            effect instanceof CSSAnimation &&
            /catHop/i.test(effect.animationName),
        );
      if (animation)
        node.dataset.hop = String(animation.effect?.getTiming().duration);
    }),
  );
  await page.getByRole("button", { name: "奶牛猫" }).click();
  await expect(stage).toHaveAttribute("data-hop", "420");
  const toastStack = page.getByTestId("toast-stack");
  await expect(toastStack).toBeVisible();
  await expect(toastStack).toContainText("摸了摸奶牛猫");
  await expect(toastStack).toContainText("呼噜呼噜，好感度与专注力 +1");

  await page.getByTestId("notif-bell-btn").click();
  const drawer = page.getByTestId("notification-drawer");
  await expect(drawer).toBeVisible();
  await expect(drawer).not.toContainText("摸了摸奶牛猫");
  await page.getByRole("button", { name: "关闭通知中心" }).click();

  await expect(toastStack).toBeHidden({ timeout: 6000 });
  const textarea = page.getByLabel("输入问题");
  const requests: string[] = [];
  page.on("request", (request) => {
    if (
      request.method() === "POST" &&
      /\/(threads|runs|bootstrap)(\?|$)/.test(request.url())
    )
      requests.push(request.url());
  });
  for (const [label, prompt] of [
    [/拆解并评审一个并发竞态方案/, /SQLite WAL/],
    [/优化像素研发室手势/, /60fps/],
    [/起草一份可落地的重构计划/, /最小 diff 计划/],
  ] as const) {
    await page.getByRole("button", { name: label }).click();
    await expect(textarea).toHaveValue(prompt);
    await expect(textarea).toBeFocused();
    await textarea.fill("");
  }
  expect(requests).toEqual([]);
  await textarea.fill("保留我的草稿");
  await page.getByRole("button", { name: /起草一份可落地的重构计划/ }).click();
  await expect(textarea).toHaveValue(/最小 diff 计划.*\n\n保留我的草稿/);
  const planning = page.getByRole("button", { name: "仅规划", exact: true });
  await expect(planning).toHaveAttribute("aria-pressed", "true");
  await planning.click();

  await textarea.fill("@");
  const options = page.getByRole("listbox");
  await expect(options.getByRole("option")).toHaveCount(5);
  await waitForEntry(options);
  const menuBounds = (await options.boundingBox())!;
  const bounds = (await composer.boundingBox())!;
  expect(menuBounds.width).toBeCloseTo(320, 0);
  expect(menuBounds.x).toBeCloseTo(bounds.x, 0);
  expect(menuBounds.y + menuBounds.height).toBeLessThan(bounds.y);
  await textarea.press("Escape");
  await textarea.fill("");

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
  await expect(page.getByTestId("conv-sidebar-collapse-btn")).toBeVisible();
  await expect(page.getByTestId("conv-sidebar-expand-btn")).toHaveCount(0);

  const members = page.getByRole("group", { name: "会话成员", exact: true });
  const avatars = members.getByRole("button", { name: /^只看 / });
  await expect(avatars).toHaveCount(3);
  await waitForEntry(members);
  const faces = await avatars.evaluateAll((nodes) =>
    nodes.map((node) => ({
      target: node.getBoundingClientRect(),
      portrait: node.firstElementChild!.getBoundingClientRect(),
    })),
  );
  for (const [i, face] of faces.entries()) {
    expect(face.target.width).toBeGreaterThanOrEqual(24);
    expect(face.target.height).toBeGreaterThanOrEqual(24);
    if (i > 0) {
      expect(face.target.left).toBeGreaterThanOrEqual(
        faces[i - 1].target.right,
      );
      expect(face.portrait.left).toBeLessThan(faces[i - 1].portrait.right);
    }
  }
  await avatars.first().click();
  await expect(avatars.first()).toHaveAttribute("aria-pressed", "true");
  await avatars.first().click();
  await expect(avatars.first()).toHaveAttribute("aria-pressed", "false");
  await members.getByRole("button", { name: "5 位成员" }).click();
  await expect(page.getByRole("dialog", { name: "会话设置" })).toBeVisible();
  await page.keyboard.press("Escape");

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
  await page.getByRole("button", { name: `更多会话操作：${th.title}` }).click();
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

  await page.getByRole("button", { name: `更多会话操作：${th.title}` }).click();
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
  await expect(
    settings.getByRole("heading", { name: "外观与语言" }),
  ).toBeVisible();
});

test("Prism budget sliders persist isolated global and task revisions after keyboard and pointer input", async ({
  page,
}) => {
  const headers = await signIn(page);
  const ws = await (
    await page.request.post(baseURL + "/api/v1/workspaces", {
      headers,
      data: { name: "预算验证" },
    })
  ).json();
  const home = baseURL + "/w/" + ws.id;
  const task = await (
    await page.request.post(
      baseURL + "/api/v1/workspaces/" + ws.id + "/tasks",
      {
        headers,
        data: {
          title: "预算验证",
          goal: "验证预算",
          request_id: crypto.randomUUID(),
        },
      },
    )
  ).json();
  await page.goto(home);
  await page.getByRole("tab", { name: "洞察", exact: true }).click();
  await page.getByRole("tab", { name: "设置", exact: true }).click();
  await page
    .getByRole("button", { name: /奶牛猫/ })
    .first()
    .click();
  await expect(page.getByRole("heading", { name: "编辑成员" })).toBeVisible();
  await expect(page.getByLabel("显示名")).toHaveValue("奶牛猫");
  await expect(page.getByLabel("职责", { exact: true })).toBeVisible();
  await expect(page.getByRole("group", { name: "选择猫猫形象" })).toBeVisible();
  await expect(page.getByLabel("模型（留空使用 CLI 默认）")).toBeVisible();
  await expect(
    page.getByRole("switch", { name: "在所有工作空间启用此成员" }),
  ).toBeVisible();
  const timeline = page.getByTestId("conversation-timeline");
  const menu = page.getByRole("navigation", { name: "设置快捷入口" });
  const back = page.getByRole("button", { name: "返回设置" });
  await expect(back).toBeFocused();
  await expect(page.getByRole("tablist", { name: "设置分类" })).toHaveCount(0);
  await expect(menu).toHaveCount(0);
  await back.click();
  await expect(page.getByRole("button", { name: /奶牛猫.*@/ })).toBeFocused();
  await expect(menu.getByRole("button")).toHaveCount(5);
  await expect(page.getByRole("slider")).toHaveCount(0);
  const skills = menu.getByRole("button", { name: "技能" });
  await skills.click();
  await expect(
    page.getByRole("heading", { name: "技能", exact: true }),
  ).toBeVisible();
  await expect(page.getByLabel("成员列表")).toHaveCount(0);
  await back.click();
  await expect(skills).toBeFocused();
  await page.setViewportSize({ width: 375, height: 700 });
  const trash = menu.getByRole("button", { name: "回收站" });
  await trash.scrollIntoViewIfNeeded();
  const top = await timeline.evaluate((el) => el.scrollTop);
  expect(top).toBeGreaterThan(100);
  await trash.click();
  await expect(back).toBeInViewport();
  await expect.poll(() => timeline.evaluate((el) => el.scrollTop)).toBe(0);
  await back.click();
  await expect(trash).toBeFocused();
  await expect.poll(() => timeline.evaluate((el) => el.scrollTop)).toBe(top);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.setViewportSize({ width: 1280, height: 900 });
  const collaboration = menu.getByRole("button", { name: "协作" });
  await collaboration.click();
  await expect(back).toBeFocused();
  await expect(
    page.getByRole("heading", { name: "协作", exact: true }),
  ).toBeInViewport();
  await expect(page.getByLabel("成员列表")).toHaveCount(0);
  await expect(page.locator("[data-sliding]")).toHaveCount(0);
  await page.emulateMedia({ reducedMotion: "no-preference" });
  const caps = page.getByRole("region", { name: "协作预算" });
  await expect(caps.getByRole("slider")).toHaveCount(7);
  const rework = caps.getByRole("slider", { name: "默认评审返工" });
  await expect(rework).toHaveValue("2");
  const patch = (suffix: string) =>
    page.waitForResponse(
      (response) =>
        response.request().method() === "PATCH" &&
        response.url().endsWith(suffix),
    );
  const globalSave = patch("/settings");
  await rework.press("ArrowRight");
  expect((await globalSave).ok()).toBe(true);
  await page.reload();
  await collaboration.click();
  await expect(rework).toHaveValue("3");
  await page.goto(home + "/tasks/" + task.task.id);
  await page.getByText("协作预算与限制", { exact: true }).click();
  const taskCap = caps.getByRole("slider", { name: "评审返工" });
  await expect(taskCap).toHaveValue("2");
  await waitForEntry(taskCap);
  const box = (await taskCap.boundingBox())!;
  const taskSave = patch("/tasks/" + task.task.id + "/budget");
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
  const response = await taskSave;
  expect(response.ok()).toBe(true);
  expect(response.request().headers()["if-match"]).toBeTruthy();
  await page.reload();
  await page.getByText("协作预算与限制", { exact: true }).click();
  await expect(taskCap).toHaveValue("10");
  await page.getByRole("tab", { name: "洞察", exact: true }).click();
  await page.getByRole("tab", { name: "设置", exact: true }).click();
  await collaboration.click();
  await expect(rework).toHaveValue("3");
});

test("completed turns stay compact, preserve drafts, and reveal older replies on demand", async ({
  page,
}) => {
  const headers = await signIn(page);
  const ws = await (
    await page.request.post(baseURL + "/api/v1/workspaces", {
      headers,
      data: { name: "历史与草稿验证" },
    })
  ).json();
  const th = await (
    await page.request.post(
      baseURL + "/api/v1/workspaces/" + ws.id + "/threads",
      { headers, data: { title: "查看较早的消息" } },
    )
  ).json();
  await page.goto(baseURL + "/w/" + ws.id + "/t/" + th.id);
  const input = page.locator("#composer-input");
  let posts = 0;
  page.on("request", (request) => {
    if (request.method() === "POST" && request.url().endsWith("/runs")) posts++;
  });
  const users = page.getByRole("article", { name: "你的消息" });
  const prompt = (i: number) => "第 " + i + " 轮，整理讨论要点。";
  for (let i = 1; i <= 12; i++) {
    await input.fill(prompt(i));
    await input.press("Enter");
    await expect(users.last()).toContainText(prompt(i));
    await expect(page.getByTestId("run-status")).toHaveText("已完成", {
      timeout: 15000,
    });
  }
  expect(posts).toBe(12);
  await page.reload();
  await expect(users).toHaveCount(10);
  await expect(users.first()).toContainText(prompt(3));
  const process = page.getByTestId("run-process").last();
  await expect(process).not.toHaveAttribute("open");
  await expect(process.locator("summary")).toContainText("协作已完成");
  await expect(page.getByTestId("member-elapsed").last()).toBeVisible();
  await page.getByRole("button", { name: "显示更早的对话" }).click();
  await expect(users).toHaveCount(12);
  await expect(users.first()).toContainText(prompt(1));
  await input.fill("不要丢掉这条草稿");
  await users.first().getByRole("button", { name: "重新编辑" }).click();
  await expect(input).toHaveValue(prompt(1) + "\n\n不要丢掉这条草稿");
  await expect(input).toBeFocused();
  await expect(users).toHaveCount(12);
  expect(posts).toBe(12);
});

test("a profile changes only the default coordinator and the overview reflects the saved value", async ({
  page,
}) => {
  await signIn(page);
  await page.goto(baseURL + "/?view=settings");
  const roster = page.getByRole("group", { name: "成员列表" });
  const settings = async () =>
    (await page.request.get(baseURL + "/api/v1/settings")).json();
  const before = await settings();
  const { items } = await (
    await page.request.get(baseURL + "/api/v1/agents")
  ).json();
  const target = items.find(
    (item: { id: string; disabled: boolean }) =>
      !item.disabled && item.id !== before.default_coordinator_id,
  );
  const profile = roster.getByRole("button", {
    name: new RegExp("@" + target.handle + "\\)"),
  });
  await profile.click();
  const toggle = page.getByRole("switch", { name: "默认协调者" });
  await expect(toggle).not.toBeChecked();
  const patch = page.waitForRequest(
    (req) => req.method() === "PATCH" && req.url().endsWith("/api/v1/settings"),
  );
  await toggle.click();
  expect((await patch).postDataJSON()).toEqual({
    default_coordinator_id: target.id,
  });
  await expect(toggle).toBeChecked();
  await page.getByRole("button", { name: "返回设置" }).click();
  await expect(profile).toContainText("默认协调者");
  await page.reload();
  await profile.click();
  await expect(toggle).toBeChecked();
  const saved = await settings();
  expect(saved.collaboration_budget).toEqual(before.collaboration_budget);
  expect(saved.execution_mode).toBe(before.execution_mode);
  await toggle.click();
  await expect(toggle).not.toBeChecked();
  expect((await settings()).default_coordinator_id || "").toBe("");
});

test("English settings open one detail and return to its shortcut on a narrow phone", async ({
  page,
}) => {
  const headers = await signIn(page);
  const ws = await (
    await page.request.post(baseURL + "/api/v1/workspaces", {
      headers,
      data: { name: "Mobile preferences" },
    })
  ).json();
  await page.addInitScript(() =>
    localStorage.setItem("cocogem-language", "en"),
  );
  await page.setViewportSize({ width: 320, height: 680 });
  await page.goto(baseURL + "/w/" + ws.id + "?view=settings");
  const nav = page.getByRole("navigation", { name: "Settings shortcuts" });
  const strip = page.getByRole("tablist", { name: "Settings categories" });
  for (const name of [
    "Collaboration",
    "Skills",
    "Learning",
    "Service",
    "Trash",
  ]) {
    await nav.getByRole("button", { name, exact: true }).click();
    const panel = page.getByRole("region", { name: "Settings", exact: true });
    await expect(
      panel.getByRole("heading", { name, exact: true }),
    ).toBeInViewport();
    await expect(strip).toHaveCount(0);
    await expect(nav).toHaveCount(0);
    await expect
      .poll(() => panel.evaluate((node) => node.scrollWidth - node.clientWidth))
      .toBe(0);
    await page.getByRole("button", { name: "Back to settings" }).click();
    await expect(nav).toBeVisible();
    await expect(nav.getByRole("button", { name, exact: true })).toBeFocused();
    await expect(
      nav.getByRole("button", { name, exact: true }),
    ).toBeInViewport();
  }
});
