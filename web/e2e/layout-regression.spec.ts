import { waitForEntry } from "./helpers";
import { expect, test, type Locator, type Page } from "@playwright/test";
import setup from "./setup";

/**
 * Real-browser layout and computed-style regressions for the P5/P6 findings.
 * These replace the CSS-source regex tests: they measure the rendered document
 * instead of matching a stylesheet string.
 */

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
    await page.request.get(baseURL + "/auth/status")
  ).json();
  const auth = await (
    await page.request.post(
      baseURL + (status.initialized ? "/auth/login" : "/auth/setup"),
      { data: { password: "layout-regression-password" } },
    )
  ).json();
  // Session cookie from the API request also applies to page navigations.
  await page.context().addCookies((await page.request.storageState()).cookies);
  return { "X-CSRF-Token": auth.csrf_token as string };
}

async function seedTasks(page: Page, headers: Record<string, string>) {
  const workspace = await (
    await page.request.post(baseURL + "/api/v1/workspaces", {
      headers,
      data: { name: "布局回归" },
    })
  ).json();
  const create = async (title: string, goal: string) => {
    const response = await page.request.post(
      `${baseURL}/api/v1/workspaces/${workspace.id}/tasks`,
      { headers, data: { request_id: crypto.randomUUID(), title, goal } },
    );
    return response.json();
  };
  // A long same-column stack proves the lane scrolls instead of cropping cards.
  for (let index = 0; index < 12; index++)
    await create(
      `待办任务 ${index + 1}`,
      `第 ${index + 1} 个目标，用于验证列内滚动。`,
    );
  return workspace;
}

const MARKER = "权限审批浏览器验收：";

async function startPermissionTask(
  page: Page,
  headers: Record<string, string>,
  workspace: string,
  goal: string,
) {
  const created = await page.request.post(
    `${baseURL}/api/v1/workspaces/${workspace}/tasks`,
    {
      headers,
      data: {
        request_id: crypto.randomUUID(),
        title: goal.slice(MARKER.length).slice(0, 40) || "权限审批",
        goal,
      },
    },
  );
  expect(created.ok()).toBeTruthy();
  const created_ = await created.json();
  const taskID = created_.task.id as string;
  const started = await page.request.post(
    `${baseURL}/api/v1/tasks/${taskID}/start`,
    { headers, data: { request_id: crypto.randomUUID() } },
  );
  expect(started.ok()).toBeTruthy();
  const detail = await (
    await page.request.get(`${baseURL}/api/v1/tasks/${taskID}`)
  ).json();
  return {
    id: taskID,
    thread_id: detail.task.thread_id as string,
    workspace_id: detail.task.workspace_id as string,
  };
}

async function pendingRequest(page: Page, threadID: string, timeout = 30000) {
  let found: Record<string, unknown> | undefined;
  await expect
    .poll(
      async () => {
        const response = await page.request.get(
          `${baseURL}/api/v1/threads/${threadID}/permission-requests`,
        );
        if (!response.ok()) return 0;
        const body = await response.json();
        const pending = (body.items ?? []).filter(
          (item: { status: string }) => item.status === "pending",
        );
        found = pending[0];
        return pending.length;
      },
      { timeout, intervals: [250, 500, 1000] },
    )
    .toBeGreaterThan(0);
  return found!;
}

test("composer hint button renders 24×24 with a transparent background", async ({
  page,
}) => {
  const headers = await signIn(page);
  const workspace = await seedTasks(page, headers);
  await page.goto(`${baseURL}/w/${workspace.id}`);
  const hint = page.getByRole("button", {
    name: "输入提示：@ 指定成员",
  });
  await expect(hint).toBeVisible();

  const measure = async () =>
    hint.evaluate((node) => {
      const style = getComputedStyle(node);
      const rect = node.getBoundingClientRect();
      return {
        width: rect.width,
        height: rect.height,
        background: style.backgroundColor,
        boxShadow: style.boxShadow,
        borderRadius: style.borderRadius,
        boxSizing: style.boxSizing,
      };
    });

  await waitForEntry(hint);
  const normal = await measure();
  expect(normal.width).toBe(24);
  expect(normal.height).toBe(24);
  expect(normal.boxSizing).toBe("border-box");
  // Fully transparent: the global button fill must not leak through.
  expect(["rgba(0, 0, 0, 0)", "transparent"]).toContain(normal.background);
  expect(normal.boxShadow).toBe("none");
  // A square control, never an ellipse.
  expect(normal.borderRadius).not.toBe("50%");

  await hint.hover();
  const hovered = await measure();
  expect(hovered.width).toBe(24);
  expect(hovered.height).toBe(24);
  expect(["rgba(0, 0, 0, 0)", "transparent"]).toContain(hovered.background);
  expect(hovered.boxShadow).toBe("none");

  await page.keyboard.press("Tab");
  await hint.focus();
  const focused = await measure();
  expect(focused.width).toBe(24);
  expect(focused.height).toBe(24);
  expect(["rgba(0, 0, 0, 0)", "transparent"]).toContain(focused.background);
  expect(focused.boxShadow).toBe("none");
  // Keyboard focus stays visible.
  const outline = await hint.evaluate(
    (node) => getComputedStyle(node).outlineStyle,
  );
  expect(outline).not.toBe("none");

  // Hovering only reveals the tooltip; it never submits or clears the draft.
  await hint.hover();
  await expect(page.getByRole("tooltip")).toBeVisible();
  await expect(page.getByLabel("输入问题")).toHaveValue("");
});

test("long composer text never runs under the hint button", async ({
  page,
}) => {
  const headers = await signIn(page);
  const workspace = await seedTasks(page, headers);
  await page.goto(`${baseURL}/w/${workspace.id}`);

  const hint = page.getByRole("button", {
    name: "输入提示：@ 指定成员",
  });
  const input = page.getByLabel("输入问题");
  await expect(hint).toBeVisible();
  await expect(input).toBeVisible();

  // One unbroken token has no wrap opportunity of its own, so without a right
  // inset the line necessarily runs to the edge of the text box and under the
  // absolutely positioned hint button.
  await input.fill("长文本".repeat(80));
  await waitForEntry(hint);

  const measure = () =>
    input.evaluate((node) => {
      const textarea = node as HTMLTextAreaElement;
      const style = getComputedStyle(textarea);
      const inputRect = textarea.getBoundingClientRect();
      const hintRect = textarea
        .parentElement!.querySelector("button")!
        .getBoundingClientRect();
      const paddingRight = parseFloat(style.paddingRight);
      return {
        paddingRight,
        // Compare both edges in viewport coordinates. clientWidth rounds
        // to whole CSS pixels and ignores the page's entry transform.
        contentRight:
          inputRect.right - parseFloat(style.borderRightWidth) - paddingRight,
        hintLeft: hintRect.left,
        height: inputRect.height,
      };
    });

  const desktop = await measure();
  expect(desktop.paddingRight).toBeGreaterThanOrEqual(28);
  expect(desktop.contentRight).toBeLessThanOrEqual(desktop.hintLeft - 4);
  // The long draft still expands the textarea instead of being clipped.
  expect(desktop.height).toBeGreaterThan(60);

  // Reflow an existing draft when the host column narrows or widens.
  await input.fill("测试输入框回流".repeat(7));
  const wideHeight = await input.evaluate((el) => el.clientHeight);
  await page.setViewportSize({ width: 360, height: 780 });
  await expect
    .poll(() => input.evaluate((el) => el.clientHeight))
    .toBeGreaterThan(wideHeight);
  await expect
    .poll(() => input.evaluate((el) => el.scrollHeight - el.clientHeight))
    .toBe(0);
  // The reserved inset survives the compact layout too.
  const mobile = await measure();
  expect(mobile.paddingRight).toBeGreaterThanOrEqual(28);
  expect(mobile.contentRight).toBeLessThanOrEqual(mobile.hintLeft - 4);
  await page.setViewportSize({ width: 1280, height: 720 });
  await expect
    .poll(() => input.evaluate((el) => el.clientHeight))
    .toBe(wideHeight);
});

test("the permission queue notice is exactly as wide as the composer notice", async ({
  page,
}) => {
  test.setTimeout(60000);
  // The queue is the Composer's sibling, not a child of the Composer column.
  // Before the fix it stretched across the whole conversation pane while the
  // retry/failure notice above the Composer stayed at the Composer width.
  // We trigger the real host permission fixture and measure the rendered
  // PermissionQueue (.queue) and folded bar (.queueBar) against the rendered
  // Composer across both desktop and mobile (< 700px) viewports.
  const headers = await signIn(page);
  const workspace = await (
    await page.request.post(baseURL + "/api/v1/workspaces", {
      headers,
      data: { name: "权限提示布局回归" },
    })
  ).json();
  const task = await startPermissionTask(
    page,
    headers,
    workspace.id,
    `${MARKER}验证权限弹窗宽度与输入框及重试提示一致。`,
  );
  await page.goto(`${baseURL}/w/${task.workspace_id}/t/${task.thread_id}`);
  await pendingRequest(page, task.thread_id);

  const composer = page.locator("form[data-composer]");
  const queue = page.getByRole("region", { name: "待处理授权" }).last();
  await expect(composer).toBeVisible();
  await expect(queue).toBeVisible();

  // Desktop viewport: queue matches composer width and does not stretch across pane.
  await page.setViewportSize({ width: 1280, height: 720 });
  const desktopWidths = await page.evaluate(() => {
    const composer = document.querySelector("form[data-composer]");
    if (!composer) throw new Error("composer not rendered");
    const parent = composer.parentElement;
    if (!parent) throw new Error("composer has no parent");
    const queues = document.querySelectorAll(
      "section[aria-label='待处理授权']",
    );
    const queue = queues[queues.length - 1];
    if (!queue) throw new Error("queue not rendered");
    return {
      pane: parent.getBoundingClientRect().width,
      composer: composer.getBoundingClientRect().width,
      queue: queue.getBoundingClientRect().width,
    };
  });
  expect(desktopWidths.pane).toBeGreaterThan(0);
  expect(desktopWidths.queue).toBeCloseTo(desktopWidths.composer, 1);
  expect(desktopWidths.queue).toBeLessThan(desktopWidths.pane);

  await page.setViewportSize({ width: 390, height: 844 });
  const bar = page.getByRole("region", { name: "需要你授权" });
  await expect(bar).toBeVisible();
  await Promise.all([waitForEntry(composer), waitForEntry(bar)]);
  const measured = await composer.boundingBox();
  // The reference keeps a 24px gutter on each side of the conversation.
  expect(measured!.x).toBeCloseTo(24, 1);
  expect(measured!.width).toBeCloseTo(390 - 2 * 24, 1);
  const barBox = await bar.boundingBox();
  expect(barBox!.x).toBeCloseTo(measured!.x, 1);
  expect(barBox!.width).toBeCloseTo(measured!.width, 1);
  await bar.getByRole("button", { name: "处理", exact: true }).click();
  const sheet = page.getByRole("dialog", { name: "待处理授权" });
  await expect(sheet).toBeVisible();
  await sheet.getByRole("button", { name: "稍后处理" }).click();
  await expect(sheet).toBeHidden();
  await expect(bar).toBeVisible();
  await expect
    .poll(async () => (await bar.boundingBox())?.width)
    .toBeCloseTo(measured!.width, 1);

  await page.setViewportSize({ width: 1280, height: 720 });
  const reopen = page.getByRole("button", { name: "重新打开" });
  await expect(reopen).toBeVisible();
  const desktopBarWidths = await page.evaluate(() => {
    const composer = document.querySelector("form[data-composer]");
    if (!composer) throw new Error("composer not rendered");
    const parent = composer.parentElement;
    if (!parent) throw new Error("composer has no parent");
    const reopenBtn = Array.from(parent.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("重新打开"),
    );
    const bar = reopenBtn?.parentElement;
    if (!bar) throw new Error("queueBar not rendered");
    return {
      pane: parent.getBoundingClientRect().width,
      composer: composer.getBoundingClientRect().width,
      bar: bar.getBoundingClientRect().width,
    };
  });
  expect(desktopBarWidths.bar).toBeCloseTo(desktopBarWidths.composer, 1);
  expect(desktopBarWidths.bar).toBeLessThan(desktopBarWidths.pane);
});

test("board controls stay inside a 360px viewport", async ({ page }) => {
  const headers = await signIn(page);
  const workspace = await seedTasks(page, headers);
  await page.setViewportSize({ width: 360, height: 780 });
  await page.goto(`${baseURL}/w/${workspace.id}?view=tasks`);
  await page.getByRole("tab", { name: "轨道", exact: true }).click();
  await expect(
    page.getByRole("tab", { name: "列表", exact: true }),
  ).toBeVisible();

  const switchGroup = page.getByRole("tablist", { name: "任务视图切换" });
  const topbar = switchGroup.locator("xpath=ancestor::header");
  await waitForEntry(switchGroup);
  const switchBox = await switchGroup.boundingBox();
  const topbarBox = await topbar.boundingBox();
  expect(switchBox).not.toBeNull();
  expect(topbarBox).not.toBeNull();
  expect(topbarBox!.height).toBeLessThan(100);
  expect(switchBox!.x).toBeGreaterThanOrEqual(topbarBox!.x - 1);
  const createBox = await page
    .getByRole("button", { name: "新建任务", exact: true })
    .boundingBox();
  expect(createBox!.x + createBox!.width).toBeLessThanOrEqual(360 + 0.5);
  expect(switchBox!.x + switchBox!.width).toBeLessThanOrEqual(360 + 0.5);
  expect(switchBox!.y).toBeGreaterThanOrEqual(topbarBox!.y - 1);
  expect(switchBox!.y + switchBox!.height).toBeLessThanOrEqual(
    topbarBox!.y + topbarBox!.height + 1,
  );

  for (const name of ["列表", "轨道", "新建任务"]) {
    const control = page.getByRole(name === "新建任务" ? "button" : "tab", {
      name,
      exact: true,
    });
    const rect = await control.boundingBox();
    expect(rect).not.toBeNull();
    expect(rect!.x).toBeGreaterThanOrEqual(-0.5);
    expect(rect!.x + rect!.width).toBeLessThanOrEqual(360 + 0.5);
    expect(Math.round(rect!.height)).toBeGreaterThanOrEqual(
      name === "新建任务" ? 35 : 26,
    );
  }

  // The document itself must not develop a horizontal scrollbar.
  const overflow = await page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(1);
});

test.describe("phone touch controls", () => {
  test.use({ hasTouch: true, viewport: { width: 360, height: 780 } });

  test("the home composer stays expanded when tapping a mode before typing", async ({
    page,
  }) => {
    const headers = await signIn(page);
    const workspace = await seedTasks(page, headers);
    await page.goto(`${baseURL}/w/${workspace.id}`);
    const input = page.getByLabel("输入问题");
    const plan = page.getByRole("button", { name: "仅规划", exact: true });
    await input.tap();
    await page.getByRole("combobox", { name: "权限模式" }).tap();
    await expect(page.getByRole("option", { name: "沙箱自主" })).toBeVisible();
    await page.keyboard.press("Escape");
    await plan.tap();
    await page.getByRole("heading", { level: 1 }).first().tap();
    await expect(plan).toHaveAttribute("aria-pressed", "true");
    await expect(input).toHaveValue("");
  });

  test("a hold selects the pressed task in place while scrolling and tapping stay distinct", async ({
    page,
  }) => {
    const headers = await signIn(page);
    const workspace = await seedTasks(page, headers);
    await page.goto(`${baseURL}/w/${workspace.id}?view=tasks`);
    await expect(
      page.getByRole("button", { name: "选择", exact: true }),
    ).toHaveCount(0);
    const touch = await page.context().newCDPSession(page);
    const first = page.locator("[data-task-title]").first();
    const selection = page.getByRole("group", { name: "任务选择" });
    const down = async () => {
      await first.scrollIntoViewIfNeeded();
      const box = (await first.boundingBox())!;
      const point = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
      await touch.send("Input.dispatchTouchEvent", {
        type: "touchStart",
        touchPoints: [point],
      });
      return point;
    };
    const release = () =>
      touch.send("Input.dispatchTouchEvent", {
        type: "touchEnd",
        touchPoints: [],
      });
    const point = await down();
    await touch.send("Input.dispatchTouchEvent", {
      type: "touchMove",
      touchPoints: [{ ...point, y: point.y - 38 }],
    });
    await expect(selection).not.toBeAttached();
    await page.waitForTimeout(550);
    await release();
    await expect(selection).not.toBeAttached();

    for (const view of ["列表", "轨道"]) {
      await page.getByRole("tab", { name: view, exact: true }).tap();
      const title = await first.innerText();
      await down();
      await expect(selection).toHaveText(/已选 1 项/);
      await release();
      const checked = page
        .getByRole("checkbox", { name: `选择任务：${title}`, exact: true })
        .first();
      await expect(checked).toBeChecked();
      await page.locator("[data-task-title]").nth(1).tap();
      await expect(selection).toHaveText(/已选 2 项/);
      await page.getByRole("button", { name: "退出选择" }).tap();
      await expect(page.getByRole("checkbox")).toHaveCount(0);
      await expect(
        page.getByRole("tab", { name: view, exact: true }),
      ).toHaveAttribute("aria-selected", "true");
    }
    await first.press("Shift+Space");
    await expect(selection).toHaveText(/已选 1 项/);
    await page.getByRole("button", { name: "退出选择" }).tap();
    await first.tap();
    await expect(
      page.getByRole("button", { name: /返回任务列表/ }),
    ).toBeVisible();
  });
});

test("the switch stays at the top right and the board is compact on wide screens", async ({
  page,
}) => {
  const headers = await signIn(page);
  const workspace = await seedTasks(page, headers);
  await page.setViewportSize({ width: 1920, height: 1200 });
  await page.goto(`${baseURL}/w/${workspace.id}?view=tasks`);

  const switchGroup = page.getByRole("tablist", { name: "任务视图切换" });
  const topbar = switchGroup.locator("xpath=ancestor::header");
  await waitForEntry(switchGroup);
  const switchBox = await switchGroup.boundingBox();
  const topbarBox = await topbar.boundingBox();
  expect(switchBox).not.toBeNull();
  expect(topbarBox).not.toBeNull();
  expect(switchBox!.x + switchBox!.width).toBeLessThanOrEqual(
    topbarBox!.x + topbarBox!.width + 1,
  );
  expect(switchBox!.x).toBeGreaterThan(topbarBox!.x + topbarBox!.width / 2);
  expect(switchBox!.y).toBeGreaterThanOrEqual(topbarBox!.y - 1);
  expect(switchBox!.y + switchBox!.height).toBeLessThanOrEqual(
    topbarBox!.y + topbarBox!.height + 1,
  );

  await page.getByRole("tab", { name: "轨道", exact: true }).click();
  const columns = page
    .getByRole("region", { name: "待办任务" })
    .locator("xpath=..");
  const timeline = page.getByTestId("conversation-timeline");
  const columnsBox = await columns.boundingBox();
  const timelineBox = await timeline.boundingBox();
  expect(columnsBox).not.toBeNull();
  expect(timelineBox).not.toBeNull();
  expect(columnsBox!.width).toBeLessThanOrEqual(1280);
  expect(columnsBox!.height).toBeLessThanOrEqual(720);
  expect(columnsBox!.x - timelineBox!.x).toBeCloseTo(
    timelineBox!.x + timelineBox!.width - columnsBox!.x - columnsBox!.width,
    0,
  );

  await page.reload();
  await expect(
    page.getByRole("tab", { name: "轨道", exact: true }),
  ).toHaveAttribute("aria-selected", "true");
  await page.setViewportSize({ width: 1247, height: 1219 });
  const fit = await columns.evaluate((node) => ({
    clientWidth: node.clientWidth,
    scrollWidth: node.scrollWidth,
  }));
  expect(fit.scrollWidth - fit.clientWidth).toBeLessThanOrEqual(1);
  await expect(
    page.getByRole("region", { name: "已验收任务" }),
  ).toBeInViewport();

  await page.getByRole("tab", { name: "列表", exact: true }).click();
  const listSwitchBox = await switchGroup.boundingBox();
  const listTopbarBox = await topbar.boundingBox();
  expect(listSwitchBox!.y).toBeCloseTo(switchBox!.y, 0);
  expect(listSwitchBox!.x + listSwitchBox!.width).toBeLessThanOrEqual(
    listTopbarBox!.x + listTopbarBox!.width + 1,
  );
  expect(listSwitchBox!.x).toBeGreaterThan(
    listTopbarBox!.x + listTopbarBox!.width / 2,
  );
});

test("a long board column scrolls internally and keeps card height", async ({
  page,
}) => {
  const headers = await signIn(page);
  const workspace = await seedTasks(page, headers);
  // Short viewport: 12 cards cannot fit in the lane.
  await page.setViewportSize({ width: 1440, height: 620 });
  await page.goto(`${baseURL}/w/${workspace.id}?view=tasks`);
  await page.getByRole("tab", { name: "轨道", exact: true }).click();

  // CSS modules hash class names, so select the lane structurally: the column's
  // card area is its only scrollable child div.
  const lane = page
    .getByRole("region", { name: "待办任务" })
    .locator("div")
    .first();
  await expect(lane).toBeVisible();
  const metrics = await lane.evaluate((node) => ({
    scrollHeight: node.scrollHeight,
    clientHeight: node.clientHeight,
    overflowY: getComputedStyle(node).overflowY,
  }));
  expect(metrics.scrollHeight).toBeGreaterThan(metrics.clientHeight);
  expect(["auto", "scroll"]).toContain(metrics.overflowY);

  // Cards keep their natural height instead of being squeezed to fit.
  const heights = await lane
    .locator("article")
    .evaluateAll((nodes) =>
      nodes.map((node) => node.getBoundingClientRect().height),
    );
  expect(heights.length).toBeGreaterThan(4);
  const shortest = Math.min(...heights);
  expect(shortest).toBeGreaterThan(80);

  // Scrolling the lane actually reveals later cards.
  await lane.evaluate((node) => node.scrollTo({ top: node.scrollHeight }));
  const scrollTop = await lane.evaluate((node) => node.scrollTop);
  expect(scrollTop).toBeGreaterThan(0);

  // The page body itself does not grow a horizontal scrollbar.
  const overflow = await page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(1);
});

test("task detail header action buttons match in size and alignment", async ({
  page,
}) => {
  test.setTimeout(60000);
  const headers = await signIn(page);
  const workspace = await (
    await page.request.post(baseURL + "/api/v1/workspaces", {
      headers,
      data: { name: "任务详情按钮回归" },
    })
  ).json();
  const created = await page.request.post(
    `${baseURL}/api/v1/workspaces/${workspace.id}/tasks`,
    {
      headers,
      data: {
        request_id: crypto.randomUUID(),
        title: "核对详情页头部按钮尺寸",
        goal: "完成执行并生成可供验收核对的交付回复。",
      },
    },
  );
  expect(created.ok()).toBeTruthy();
  const createdBody = await created.json();
  const taskID = String(createdBody.task.id);

  const started = await page.request.post(
    `${baseURL}/api/v1/tasks/${taskID}/start`,
    { headers, data: { request_id: crypto.randomUUID() } },
  );
  expect(started.ok()).toBeTruthy();

  await expect
    .poll(
      async () => {
        const response = await page.request.get(
          `${baseURL}/api/v1/tasks/${taskID}/deliveries`,
        );
        if (!response.ok()) return "";
        const body = await response.json();
        return body.runs?.[0]?.status ?? "";
      },
      { timeout: 30000, intervals: [250, 500, 1000] },
    )
    .toBe("succeeded");

  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${baseURL}/w/${workspace.id}/tasks/${taskID}`);

  const primary = page.getByRole("button", { name: "去验收", exact: true });
  await expect(primary).toBeVisible();
  const headerActions = primary.locator("xpath=..");
  const secondary = headerActions.getByRole("button", {
    name: "打开会话",
    exact: true,
  });
  await expect(secondary).toBeVisible();

  const measureButton = (button: Locator) =>
    button.evaluate((node) => {
      const rect = node.getBoundingClientRect();
      const style = getComputedStyle(node);
      return {
        top: rect.top,
        bottom: rect.bottom,
        height: rect.height,
        borderRadius: style.borderRadius,
        fontSize: style.fontSize,
        paddingLeft: style.paddingLeft,
        paddingRight: style.paddingRight,
        whiteSpace: style.whiteSpace,
      };
    });

  await waitForEntry(primary);
  const primaryBox = await measureButton(primary);
  const secondaryBox = await measureButton(secondary);

  // Prism pill: 12.5px text at 1.55 line height, 7px padding and 1px border.
  const pillHeight = 12.5 * 1.55 + 2 * (7 + 1);
  expect(primaryBox.height).toBeCloseTo(pillHeight, 1);
  expect(secondaryBox.height).toBeCloseTo(pillHeight, 1);
  expect(primaryBox.fontSize).toBe("12.5px");
  expect(primaryBox.paddingLeft).toBe("14px");
  expect(primaryBox.paddingRight).toBe("14px");
  expect(Math.abs(secondaryBox.top - primaryBox.top)).toBeLessThanOrEqual(0.5);
  expect(Math.abs(secondaryBox.bottom - primaryBox.bottom)).toBeLessThanOrEqual(
    0.5,
  );
  expect(secondaryBox.borderRadius).toBe(primaryBox.borderRadius);
  expect(secondaryBox.fontSize).toBe(primaryBox.fontSize);
  expect(secondaryBox.paddingLeft).toBe(primaryBox.paddingLeft);
  expect(secondaryBox.paddingRight).toBe(primaryBox.paddingRight);
  expect(secondaryBox.whiteSpace).toBe("nowrap");
  expect(primaryBox.whiteSpace).toBe("nowrap");

  await page.getByText("任务属性", { exact: true }).click();
  const sidebarOpen = page
    .getByRole("complementary", { name: "任务属性" })
    .getByRole("button", { name: "打开会话", exact: true });
  const viewRun = page.getByRole("button", {
    name: "查看执行过程",
    exact: true,
  });
  await expect(sidebarOpen).toBeVisible();
  await expect(viewRun).toBeVisible();
  expect((await measureButton(sidebarOpen)).height).toBeLessThan(
    primaryBox.height,
  );
  expect((await measureButton(viewRun)).height).toBeLessThan(primaryBox.height);

  await page.setViewportSize({ width: 430, height: 932 });
  await expect(primary).toBeVisible();
  await expect(secondary).toBeVisible();
  const mobilePrimary = await measureButton(primary);
  const mobileSecondary = await measureButton(secondary);
  expect(mobilePrimary.height).toBeCloseTo(pillHeight, 1);
  expect(mobileSecondary.height).toBeCloseTo(pillHeight, 1);
  expect(
    Math.abs(mobileSecondary.height - mobilePrimary.height),
  ).toBeLessThanOrEqual(0.5);
  expect(Math.abs(mobileSecondary.top - mobilePrimary.top)).toBeLessThanOrEqual(
    0.5,
  );
  expect(
    Math.abs(mobileSecondary.bottom - mobilePrimary.bottom),
  ).toBeLessThanOrEqual(0.5);
  const header = await primary.locator("xpath=ancestor::header").boundingBox();
  expect(mobilePrimary.bottom).toBeLessThanOrEqual(header!.y + header!.height);
  expect(mobileSecondary.bottom).toBeLessThanOrEqual(
    header!.y + header!.height,
  );
});

// A deterministic mix of current delivery states would otherwise require live
// repositories, 20 jobs and a real reviewer to all be mid-flight together.
// The shell, account, project, task template, interactions and layout are real.
for (const locale of ["zh", "en"] as const) {
  test(
    "one decision ranks before two deliveries and high priority background work · " +
      locale,
    async ({ page }) => {
      const label = (zh: string, en: string) => (locale === "en" ? en : zh);
      await page.addInitScript(
        (value) => localStorage.setItem("cocogem-language", value),
        locale,
      );
      const headers = await signIn(page);
      const workspace = await (
        await page.request.post(baseURL + "/api/v1/workspaces", {
          headers,
          data: { name: label("实验室", "Research Lab") },
        })
      ).json();
      const original = await (
        await page.request.post(
          baseURL + "/api/v1/workspaces/" + workspace.id + "/tasks",
          {
            headers,
            data: {
              request_id: crypto.randomUUID(),
              title: label("实验室任务", "Lab task"),
              goal: label(
                "根据证据比较结果",
                "Compare results against evidence",
              ),
            },
          },
        )
      ).json();
      const board = await (
        await page.request.get(baseURL + "/api/v1/tasks")
      ).json();
      const owner = original.task.owner_member_id;
      if (board.member_profiles?.[owner]) {
        board.member_profiles[owner].display_name = label("橘猫", "Ginger");
      }
      const sample = (
        id: string,
        title: string,
        priority: number,
        phase: string,
        kind: string,
        details: Record<string, unknown> = {},
      ) => ({
        ...original,
        task: {
          ...original.task,
          id,
          root_task_id: id,
          priority,
          title,
          status:
            phase === "needs_answer"
              ? "waiting"
              : phase === "running"
                ? "active"
                : "ready",
        },
        progress: { phase, action: { kind, task_id: id }, ...details },
      });
      const tasks = [
        ...Array.from({ length: 15 }, (_, i) =>
          sample(
            "batch-" + i,
            label("复现实验 · 数据集 ", "Replicate experiment · dataset ") +
              (i + 1),
            1,
            "running",
            "open_execution",
            { activity: "researching", captured_sources: i === 0 ? 6 : 0 },
          ),
        ),
        sample(
          "layout",
          label("修复手机端长标题遮挡", "Keep long titles readable on mobile"),
          3,
          "running",
          "open_execution",
          {
            activity: "rechecking",
            reviews: 3,
            approved: 2,
            open_issues: 1,
          },
        ),
        sample(
          "ci",
          label("修正快速入门示例", "Correct the quick start example"),
          3,
          "delivering",
          "wait",
          {
            activity: "waiting_checks",
            waiting_reason: "ci_pending",
            results: [
              {
                task_id: "ci",
                kind: "pr",
                title: "docs",
                status: "open",
                pr_number: 36,
                url: "https://example.org/docs/pull/36",
              },
            ],
          },
        ),
        sample(
          "services",
          label(
            "取消订单后归还库存",
            "Restore stock when an order is canceled",
          ),
          2,
          "review",
          "review",
          {
            outcome: label(
              "联调通过，先合并库存服务，再合并订单服务。",
              "Integration passed. Merge stock first, then orders.",
            ),
            results: [
              {
                task_id: "stock",
                kind: "pr",
                title: "stock",
                status: "open",
                pr_number: 47,
                url: "https://example.org/stock/pull/47",
              },
              {
                task_id: "orders",
                kind: "pr",
                title: "orders",
                status: "open",
                pr_number: 128,
                url: "https://example.org/orders/pull/128",
              },
            ],
          },
        ),
        sample(
          "report",
          label(
            "比较两种中文检索方法",
            "Compare two methods for Chinese search",
          ),
          2,
          "review",
          "review",
          {
            outcome: label(
              "召回率提高，但长文本上的优势仍需验证。",
              "Recall improved. The benefit for long documents is still uncertain.",
            ),
            results: [
              {
                task_id: "report",
                kind: "research_report",
                title: label("中文检索对照实验", "Chinese search experiment"),
                status: "delivered",
                artifact_id: "research",
                version: 2,
              },
            ],
          },
        ),
        sample(
          "choice",
          label(
            "确定复现实验的样本范围",
            "Choose the sample for the replication study",
          ),
          1,
          "needs_answer",
          "answer",
          {
            decisions: 1,
            action: {
              kind: "answer",
              task_id: "choice",
              question_id: "q",
              prompt: label(
                "两篇论文的样本口径不同，保留全部样本并分组比较吗？",
                "The papers used different criteria. Keep all samples and compare by group?",
              ),
            },
          },
        ),
      ];
      await page.route("**/api/v1/tasks", (route) =>
        route.fulfill({ json: { ...board, tasks, needs_attention: [] } }),
      );
      await page.goto(baseURL + "/w/" + workspace.id + "?view=tasks");
      const rows = page.locator("article[data-task-id]");
      const first = rows.first();
      await expect(first).toHaveAttribute("data-task-id", "choice");
      await expect(first).toContainText(
        label("保留全部样本", "Keep all samples"),
      );
      await expect(
        page.locator('[data-focus="attention"] article'),
      ).toHaveCount(1);
      const review = page.locator('[data-focus="review"]');
      await expect(review.locator("article")).toHaveCount(2);
      await expect(
        review.getByRole("link", { name: /stock.*47/ }),
      ).toHaveAttribute("href", "https://example.org/stock/pull/47");
      await expect(
        review.getByRole("link", { name: /orders.*128/ }),
      ).toHaveAttribute("href", "https://example.org/orders/pull/128");
      await expect(
        review.getByRole("button", { name: /(?:报告|Report).*v2/ }),
      ).toBeVisible();
      await expect(page.locator('article[data-task-id="batch-0"]')).toContainText(
        label("本轮已获取 6 份资料", "6 sources collected this run"),
      );
      const active = page.locator('article[data-task-id="layout"]');
      await expect(active).toContainText("P0");
      await expect(active).toContainText(
        label("3 位复核人中 2 位已通过", "2 of 3 reviewers approved"),
      );
      await expect(
        active.getByRole("button", { name: label("1 个问题", "1 issue") }),
      ).toBeVisible();
      await expect(page.locator('article[data-task-id="ci"]')).toContainText(
        label("等待必要检查通过", "Waiting for required checks"),
      );
      for (const width of [1366, 375, 320]) {
        await page.setViewportSize({ width, height: width > 900 ? 952 : 812 });
        await waitForEntry(first);
        const action = first.getByRole("button", {
          name: label("回答问题", "Answer question"),
        });
        await expect(action).toBeInViewport({ ratio: 1 });
        expect((await first.boundingBox())!.y).toBeLessThan(300);
        expect(
          await page.evaluate(() => document.documentElement.scrollWidth),
        ).toBe(width);
        await action.focus();
        await expect(action).toBeFocused();
        await action.blur();
        const selected = page.getByRole("tab", {
          name: label("任务", "Tasks"),
          exact: true,
          selected: true,
        });
        await expect
          .poll(() =>
            selected.evaluate((el) => {
              const button = el.getBoundingClientRect();
              const thumb = el
                .parentElement!.querySelector(":scope > span")!
                .getBoundingClientRect();
              return Math.max(
                Math.abs(button.left - thumb.left),
                Math.abs(button.right - thumb.right),
              );
            }),
          )
          .toBeLessThan(2);
        await page.screenshot({
          path: test
            .info()
            .outputPath("decision-" + locale + "-" + width + ".png"),
        });
      }
    },
  );
}
