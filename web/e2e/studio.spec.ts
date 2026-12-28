import { expect, test, type Locator, type Page } from "@playwright/test";
import { closeSettings, openSettings } from "./helpers";

test.use({ baseURL: process.env.COCOGEM_TEST_BASE });

const ALL_CAT_NAMES = [
  "煤球",
  "缅因猫",
  "橘猫",
  "奶牛猫",
  "三花猫",
  "暹罗猫",
  "狸花猫",
  "英短蓝猫",
  "银渐层",
  "玄猫",
] as const;

async function createStudioWorkspace(
  page: Page,
  name: string,
): Promise<{ readonly id: string; readonly csrf: string }> {
  await page.goto("/");
  const status = await (await page.request.get("/auth/status")).json();
  const auth = await page.request.post(
    status.initialized ? "/auth/login" : "/auth/setup",
    { data: { password: "studio-e2e-password" } },
  );
  const { csrf_token: csrf } = await auth.json();
  await page.context().addCookies((await page.request.storageState()).cookies);

  const wsRes = await page.request.post("/api/v1/workspaces", {
    headers: { "X-CSRF-Token": csrf },
    data: { name },
  });
  const ws = await wsRes.json();
  return { id: ws.id, csrf };
}

async function expectStageCoversScroll(
  scroll: Locator,
  stage: Locator,
): Promise<{
  readonly scrollBox: NonNullable<Awaited<ReturnType<Locator["boundingBox"]>>>;
  readonly stageBox: NonNullable<Awaited<ReturnType<Locator["boundingBox"]>>>;
}> {
  const [scrollBox, stageBox] = await Promise.all([
    scroll.boundingBox(),
    stage.boundingBox(),
  ]);
  expect(scrollBox).not.toBeNull();
  expect(stageBox).not.toBeNull();
  expect(stageBox!.width).toBeGreaterThanOrEqual(scrollBox!.width - 1);
  expect(stageBox!.height).toBeGreaterThanOrEqual(scrollBox!.height - 1);
  return { scrollBox: scrollBox!, stageBox: stageBox! };
}

async function expectCatsVisibleAndNonOverlapping(
  sceneRegion: Locator,
  scrollBox: { readonly x: number; readonly width: number },
  names: readonly string[],
  allowedPoses?: readonly string[],
): Promise<void> {
  const boxes: Array<{
    name: string;
    x: number;
    y: number;
    width: number;
    height: number;
  }> = [];

  for (const name of names) {
    const btn = sceneRegion.getByRole("button", { name, exact: true });
    await expect(btn).toBeVisible();
    if (allowedPoses) {
      const pose = await btn.getAttribute("data-pose");
      expect(allowedPoses).toContain(pose);
    }
    const box = await btn.boundingBox();
    expect(box, `missing bounding box for ${name}`).not.toBeNull();
    expect(
      box!.x,
      `${name} clipped on left edge of visible scene`,
    ).toBeGreaterThanOrEqual(scrollBox.x - 2);
    expect(
      box!.x + box!.width,
      `${name} clipped on right edge of visible scene`,
    ).toBeLessThanOrEqual(scrollBox.x + scrollBox.width + 2);
    boxes.push({ name, ...box! });
  }

  for (let i = 0; i < boxes.length; i++) {
    for (let j = i + 1; j < boxes.length; j++) {
      const a = boxes[i];
      const b = boxes[j];
      const overlaps =
        a.x < b.x + b.width &&
        a.x + a.width > b.x &&
        a.y < b.y + b.height &&
        a.y + a.height > b.y;
      expect(
        overlaps,
        `${a.name} (${JSON.stringify(a)}) overlaps ${b.name} (${JSON.stringify(b)})`,
      ).toBe(false);
    }
  }
}

test("shows workspace cats in Cat Studio and enforces unique built-in cat selection", async ({
  page,
}, testInfo) => {
  const ws = await createStudioWorkspace(page, "猫猫研发室验收");

  await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
  await page.goto(`/w/${ws.id}?view=studio`);
  await expect(page.getByTestId("studio-page")).toBeVisible();
  const room = page.getByTestId("studio-scene-scroll");
  await expect(page.getByTestId("studio-status")).toHaveCount(0);
  await expect(page.getByTestId("studio-daylight")).toBeHidden();
  const original = await room.boundingBox();
  const showStatus = page.getByRole("button", { name: "展开研发室浮窗" });
  await showStatus.click();
  await expect(page.getByText("研发室成员")).toBeVisible();
  expect(await room.boundingBox()).toEqual(original);
  for (const name of ["煤球", "缅因猫", "橘猫", "奶牛猫", "三花猫"]) {
    await expect(page.getByRole("button", { name, exact: true })).toBeVisible();
  }
  await expect(page.getByRole("button", { name: /煤球.*待机/ })).toBeVisible();
  const ragdoll = page
    .getByRole("region", { name: "研发室场景" })
    .getByRole("button", { name: "煤球", exact: true });
  await expect(ragdoll).toHaveAttribute("data-seat", "review");
  await expect(ragdoll.locator('[data-pose="work"]')).toBeVisible();
  const mark = page
    .getByRole("button", { name: "Cocogem 首页", exact: true })
    .locator("img");
  await expect(mark).toHaveAttribute("src", "/favicon.svg");
  await expect
    .poll(() =>
      mark.evaluate((node) => (node as HTMLImageElement).naturalWidth),
    )
    .toBeGreaterThan(0);

  const stage = page.getByRole("group", {
    name: "Cocogem 像素猫猫研发室实时场景",
  });
  const scroll = page.getByTestId("studio-scene-scroll");
  const { scrollBox: desktopScene } = await expectStageCoversScroll(
    scroll,
    stage,
  );
  const desktopPanel = await page.getByTestId("studio-status").boundingBox();
  expect(desktopPanel).not.toBeNull();
  expect(desktopPanel!.x + desktopPanel!.width).toBeLessThanOrEqual(
    desktopScene.x + desktopScene.width,
  );
  expect(desktopPanel!.width).toBeLessThan(300);
  expect(desktopPanel!.height).toBeLessThan(desktopScene.height);
  await page.keyboard.press("Escape");
  await expect(showStatus).toBeFocused();
  expect(await room.boundingBox()).toEqual(original);
  await showStatus.click();
  await page.screenshot({ path: testInfo.outputPath("studio-desktop.png") });

  await page.setViewportSize({ width: 390, height: 844 });
  const viewport = page.getByTestId("studio-viewport");
  const topbar = page.getByTestId("studio-topbar");
  const command = page.getByTestId("studio-command-bar");
  const panel = page.getByTestId("studio-status");
  const [viewportRect, commandRect, panelRect, sceneScrolls, topbarFits] =
    await Promise.all([
      viewport.boundingBox(),
      command.boundingBox(),
      panel.boundingBox(),
      scroll.evaluate((node) => node.scrollWidth > node.clientWidth),
      topbar.evaluate((node) => node.scrollWidth <= node.clientWidth),
    ]);
  expect(viewportRect).not.toBeNull();
  expect(commandRect).not.toBeNull();
  expect(panelRect).not.toBeNull();
  expect({
    sceneScrolls,
    topbarFits,
    commandFits:
      commandRect!.x >= viewportRect!.x &&
      commandRect!.x + commandRect!.width <=
        viewportRect!.x + viewportRect!.width,
    panelFits:
      panelRect!.x >= viewportRect!.x &&
      panelRect!.x + panelRect!.width <= viewportRect!.x + viewportRect!.width,
  }).toEqual({
    sceneScrolls: true,
    topbarFits: true,
    commandFits: true,
    panelFits: true,
  });
  await page.screenshot({ path: testInfo.outputPath("studio-mobile.png") });
  await page.getByRole("button", { name: "关闭状态卡片" }).click();
  expect(await scroll.boundingBox()).toEqual(viewportRect);
  await page.emulateMedia({ colorScheme: "light", reducedMotion: "reduce" });
  await expect(page.getByTestId("studio-daylight")).toBeVisible();
  await page.setViewportSize({ width: 390, height: 540 });

  const dialog = await openSettings(page);
  await dialog.getByRole("button", { name: "新成员" }).click();

  const picker = dialog.getByRole("group", { name: "选择猫猫形象" });
  await expect(picker.getByRole("button")).toHaveCount(10);
  await expect(
    picker.getByRole("button", { name: /煤球.*使用/ }),
  ).toBeDisabled();
  await expect(
    picker.getByRole("button", { name: /奶牛猫.*使用/ }),
  ).toBeDisabled();
  await expect(
    picker.getByRole("button", { name: /三花猫.*使用/ }),
  ).toBeDisabled();
  const siamese = picker.getByRole("button", { name: "暹罗猫", exact: true });
  await expect(siamese).toBeEnabled();
  await expect(siamese).toHaveAttribute("aria-pressed", "true");
  await picker.getByRole("button").last().scrollIntoViewIfNeeded();
  await expect(picker.getByRole("button").last()).toBeInViewport();
  expect(
    await dialog.evaluate((node) => node.scrollWidth <= node.clientWidth),
  ).toBe(true);
  await closeSettings(page, "研发室");
  await expect(dialog).toHaveCount(0);
});

test("animates Meiqiu walking along corridors, petting hearts, and full-bleed viewports", async ({
  page,
}, testInfo) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const ws = await createStudioWorkspace(page, "猫猫研发室动效验收");

  await page.emulateMedia({
    colorScheme: "dark",
    reducedMotion: "no-preference",
  });
  await page.goto(`/w/${ws.id}?view=studio`);
  await expect(page.getByTestId("studio-page")).toBeVisible();

  const stage = page.getByRole("group", {
    name: "Cocogem 像素猫猫研发室实时场景",
  });
  const scroll = page.getByTestId("studio-scene-scroll");
  const meiqiu = page
    .getByRole("region", { name: "研发室场景" })
    .getByRole("button", { name: "煤球", exact: true });
  await expect(meiqiu).toBeVisible();

  await expectStageCoversScroll(scroll, stage);
  await page.screenshot({ path: testInfo.outputPath("studio-1440-open.png") });

  await meiqiu.click();
  await expect(meiqiu).toHaveAttribute("data-pose", "happy");
  await expect(meiqiu).toHaveAttribute("data-petting", "true");
  await meiqiu.click();
  await meiqiu.click();
  await expect(page.getByText("♥♥ 超开心~")).toBeVisible();
  await page.waitForTimeout(220);
  await page.screenshot({
    path: testInfo.outputPath("studio-petting-combo.png"),
  });

  // Clear petting toasts through the UI. Waiting for them to fade covers
  // the drawer button until the next idle walk can interrupt the swat.
  const dismiss = page
    .getByTestId("toast-stack")
    .getByRole("button", { name: "关闭通知", exact: true });
  while (await dismiss.count()) await dismiss.first().click();

  await expect(page.getByTestId("studio-status")).toHaveCount(0);
  await page.getByRole("button", { name: "展开研发室浮窗" }).click();
  await page.getByRole("button", { name: "玩毛线", exact: true }).click();
  await expect(meiqiu).toHaveAttribute("data-walking", "true");
  await page.waitForTimeout(450);
  await page.screenshot({ path: testInfo.outputPath("studio-mid-walk.png") });
  await expect(meiqiu).not.toHaveAttribute("data-walking", "true", {
    timeout: 6000,
  });
  await expect(meiqiu).toHaveAttribute("data-pose", "play");
  const swatting = meiqiu.locator('canvas[data-pose="play"]');
  await expect(swatting).toHaveAttribute("data-frame", /^(12|13)$/);
  // The source sheet includes a second paw on the floor below the lifted one.
  // Check both cells in the rendered canvas, before any CSS mirror or zoom.
  for (const cell of [12, 13]) {
    await expect
      .poll(
        () =>
          swatting.evaluate((element, cell) => {
            const canvas = element as HTMLCanvasElement;
            if (canvas.dataset.frame !== String(cell)) return;
            const ctx = canvas.getContext("2d")!;
            const visible = (x: number, y: number) =>
              ctx.getImageData(x, y, 1, 1).data[3] > 128;
            return {
              reaching: visible(120, 100),
              support: visible(88, 127),
              extra: visible(110, 122),
            };
          }, cell),
        { intervals: [50, 100] },
      )
      .toEqual({ reaching: true, support: true, extra: false });
  }
  await expect(stage.locator('[class*="studio-yarn-ball"]')).toBeVisible();
  await page.screenshot({
    path: testInfo.outputPath("studio-playing-yarn.png"),
  });

  await page.getByRole("button", { name: "收起研发室浮窗" }).click();
  await page.setViewportSize({ width: 1920, height: 1080 });
  await page.waitForTimeout(150);
  await expectStageCoversScroll(scroll, stage);
  await page.screenshot({
    path: testInfo.outputPath("studio-1920-fullbleed.png"),
  });
});

test("scales cleanly to 10 unique cats in 4 double-sided pods with layered keyboard occlusion", async ({
  page,
}, testInfo) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const ws = await createStudioWorkspace(page, "十猫研发室验收");

  const existingAgentsRes = await page.request.get("/api/v1/agents");
  const existingAgents: Array<{ id: string; handle: string; avatar?: string }> =
    (await existingAgentsRes.json()).items ?? [];

  const extraCats = [
    { handle: "siamese", display_name: "暹罗猫", avatar: "cat:siamese" },
    { handle: "tabby", display_name: "狸花猫", avatar: "cat:tabby" },
    { handle: "british", display_name: "英短蓝猫", avatar: "cat:british" },
    { handle: "silver", display_name: "银渐层", avatar: "cat:silver" },
    { handle: "black", display_name: "玄猫", avatar: "cat:black" },
  ] as const;

  for (const cat of extraCats) {
    let agent = existingAgents.find(
      (item) => item.avatar === cat.avatar || item.handle === cat.handle,
    );
    if (!agent) {
      const created = await page.request.post("/api/v1/agents", {
        headers: { "X-CSRF-Token": ws.csrf },
        data: {
          display_name: cat.display_name,
          handle: cat.handle,
          avatar: cat.avatar,
          aliases: [],
          executor: "claude",
          model: "default",
        },
      });
      expect(
        created.ok(),
        `create ${cat.handle} failed: ${await created.text()}`,
      ).toBe(true);
      agent = await created.json();
    }
    const linked = await page.request.put(
      `/api/v1/workspaces/${ws.id}/members/${agent!.id}`,
      {
        headers: { "X-CSRF-Token": ws.csrf },
        data: { enabled: true },
      },
    );
    expect(
      linked.ok(),
      `link ${cat.handle} failed: ${await linked.text()}`,
    ).toBe(true);
  }

  await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
  await page.goto(`/w/${ws.id}?view=studio`);
  await expect(page.getByTestId("studio-page")).toBeVisible();

  const stage = page.getByRole("group", {
    name: "Cocogem 像素猫猫研发室实时场景",
  });
  const sceneRegion = page.getByRole("region", { name: "研发室场景" });

  await expect(
    sceneRegion.locator("canvas[data-breed][data-frame]"),
  ).toHaveCount(10);
  for (const pod of ["podUL", "podUR", "podLR", "podCL"]) {
    await expect(stage.locator(`[data-prop="${pod}Bench"]`)).toBeVisible();
    await expect(stage.locator(`[data-prop="${pod}Front"]`)).toBeVisible();
  }

  const scrollBox = await page.getByTestId("studio-scene-scroll").boundingBox();
  expect(scrollBox).not.toBeNull();

  await expectCatsVisibleAndNonOverlapping(
    sceneRegion,
    scrollBox!,
    ALL_CAT_NAMES,
  );

  const meiqiu = sceneRegion.getByRole("button", { name: "煤球", exact: true });
  const [chairZ, benchZ, meiqiuZ, frontZ] = await Promise.all([
    stage
      .locator('[data-prop="podURChairLeft"]')
      .evaluate((el) => Number(getComputedStyle(el).zIndex)),
    stage
      .locator('[data-prop="podURBench"]')
      .evaluate((el) => Number(getComputedStyle(el).zIndex)),
    meiqiu.evaluate((el) => Number(getComputedStyle(el).zIndex)),
    stage
      .locator('[data-prop="podURFront"]')
      .evaluate((el) => Number(getComputedStyle(el).zIndex)),
  ]);
  expect(chairZ).toBeLessThan(benchZ);
  expect(benchZ).toBeLessThan(meiqiuZ);
  expect(meiqiuZ).toBeLessThan(frontZ);

  await page.screenshot({
    path: testInfo.outputPath("studio-10cats-1440.png"),
  });

  const podURBox = await stage
    .locator('[data-prop="podURBench"]')
    .boundingBox();
  expect(podURBox).not.toBeNull();
  const clipX = Math.max(0, Math.floor(podURBox!.x - podURBox!.width * 0.08));
  const clipY = Math.max(0, Math.floor(podURBox!.y - podURBox!.height * 0.32));
  const clipWidth = Math.min(1440 - clipX, Math.ceil(podURBox!.width * 1.16));
  const clipHeight = Math.min(900 - clipY, Math.ceil(podURBox!.height * 1.42));
  await page.screenshot({
    path: testInfo.outputPath("studio-meiqiu-keyboard-closeup.png"),
    clip: { x: clipX, y: clipY, width: clipWidth, height: clipHeight },
  });

  const activeAssignments = [
    { state: "reviewing", station: "review", summary: "复核双面工位渲染" },
    { state: "coding", station: "coding", summary: "编写前端布局单测" },
    { state: "planning", station: "whiteboard", summary: "拆解并发调度方案" },
    { state: "coding", station: "coding", summary: "优化通道寻路避障" },
    {
      state: "waiting_permission",
      station: "gate",
      summary: "等待执行部署审批",
    },
    { state: "reviewing", station: "review", summary: "核对键盘像素坐标" },
    { state: "researching", station: "research", summary: "调研并发上限配置" },
    { state: "researching", station: "research", summary: "检查图层遮挡顺序" },
    { state: "coding", station: "coding", summary: "实现自适应四工位" },
    { state: "coding", station: "coding", summary: "补充端到端验收用例" },
  ] as const;

  await page.route(`**/api/v1/workspaces/${ws.id}/studio*`, async (route) => {
    const response = await route.fetch();
    const snapshot = await response.json();
    const agents = (snapshot.agents ?? []).map(
      (agent: Record<string, unknown>, index: number) => {
        const task = activeAssignments[index % activeAssignments.length];
        return {
          ...agent,
          state: task.state,
          station: task.station,
          thread_id: "th-10cats",
          thread_title: "十猫满载并发冲刺",
          run_id: "run-10cats",
          step_id: `step-${index + 1}`,
          activity_summary: task.summary,
        };
      },
    );
    await route.fulfill({
      response,
      json: {
        ...snapshot,
        threads: [
          {
            id: "th-10cats",
            title: "十猫满载并发冲刺",
            status: "running",
            active_run_id: "run-10cats",
            pending_permissions: 0,
            updated_at: snapshot.updated_at,
          },
        ],
        agents,
      },
    });
  });

  await page.reload();
  await expect(page.getByTestId("studio-page")).toBeVisible();
  await expect(
    stage.locator('[data-prop$="Bench"] [data-seat][data-monitor="active"]'),
  ).toHaveCount(8);
  await expect(
    stage.locator('[data-prop$="Front"] [data-seat][data-monitor="active"]'),
  ).toHaveCount(8);

  await expectCatsVisibleAndNonOverlapping(
    sceneRegion,
    scrollBox!,
    ALL_CAT_NAMES,
    ["work", "board", "alert"],
  );

  await page.screenshot({
    path: testInfo.outputPath("studio-10cats-active-1440.png"),
  });
});
