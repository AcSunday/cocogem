import { waitForEntry } from "./helpers";
import { expect, test } from "@playwright/test";
import { mkdir } from "node:fs/promises";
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

test("tasks create conversations, chat promotes in place and navigation stays consistent", async ({
  page,
}) => {
  test.setTimeout(120000);
  const status = await (
    await page.request.get(baseURL + "/auth/status")
  ).json();
  const auth = await (
    await page.request.post(
      baseURL + (status.initialized ? "/auth/login" : "/auth/setup"),
      { data: { password: "task-workspace-password" } },
    )
  ).json();
  const headers = { "X-CSRF-Token": auth.csrf_token };
  const workspace = await (
    await page.request.post(baseURL + "/api/v1/workspaces", {
      headers,
      data: { name: "Cocogem 产品迭代" },
    })
  ).json();
  const create = async (title: string, goal: string) =>
    (
      await page.request.post(
        `${baseURL}/api/v1/workspaces/${workspace.id}/tasks`,
        { headers, data: { request_id: crypto.randomUUID(), title, goal } },
      )
    ).json();
  await create(
    "整理资料与需求",
    "整理任务交互的需求，保留用户约束并形成验收条目。",
  );
  const paused = await create(
    "验证原生执行",
    "等待测试环境准备好后，验证真实执行链路。",
  );
  await page.request.post(`${baseURL}/api/v1/tasks/${paused.task.id}/actions`, {
    headers,
    data: { action: "pause", request_id: crypto.randomUUID() },
  });
  await page.goto(`${baseURL}/w/${workspace.id}?view=tasks`);
  await expect(
    page.getByRole("heading", { name: "持久任务", exact: true }),
  ).toBeVisible();
  const nav = page.getByRole("navigation", { name: "主视图导航" });
  await expect(
    nav.getByRole("tab", { name: "任务", exact: true }),
  ).toHaveAttribute("aria-selected", "true");
  await page.getByRole("button", { name: /新建任务/ }).click();
  await page.getByLabel("任务标题", { exact: true }).fill("改造任务工作区");
  await page
    .getByLabel("目标与交付要求")
    .fill("整理任务驱动会话的交互方案，交付可以核对的设计记录。");
  await page.getByRole("button", { name: "创建并打开", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "改造任务工作区", exact: true }),
  ).toBeVisible();
  await page.getByText("任务属性", { exact: true }).click();
  await expect(page.getByText("开始执行时创建")).toBeVisible();
  await page.getByRole("button", { name: "开始执行", exact: true }).click();
  await expect(page).toHaveURL(/\/t\//);
  const threadURL = page.url();
  await expect(
    nav.getByRole("tab", { name: "会话", exact: true }),
  ).toHaveAttribute("aria-selected", "true");
  await expect(page.getByTestId("run-status")).toHaveText("已完成", {
    timeout: 30000,
  });
  const linkedTask = page.getByRole("button", {
    name: "查看关联任务",
    exact: true,
  });
  await expect(linkedTask).toHaveCount(1);
  const summary = page.getByRole("button", { name: "展开关联任务摘要" });
  await summary.click();
  const details = page.getByRole("dialog", { name: "关联任务摘要" });
  await expect(details).toContainText("改造任务工作区");
  await page.keyboard.press("Escape");
  await expect(details).toBeHidden();
  await linkedTask.click();
  await expect(
    page.getByRole("heading", { name: "改造任务工作区", exact: true }),
  ).toBeVisible();
  await expect(page.getByLabel("任务属性")).toContainText("待验收");
  await page.getByRole("button", { name: /返回任务列表/ }).click();
  await page.getByRole("button", { name: "搜索任务" }).click();
  await page.getByRole("combobox", { name: "筛选项目" }).click();
  await page.getByRole("option", { name: workspace.name }).click();
  await expect(
    page.getByRole("article").filter({ hasText: "改造任务工作区" }),
  ).toContainText("改造任务工作区");
  await page.getByRole("tab", { name: "轨道", exact: true }).click();
  await expect(
    page.getByRole("tab", { name: "列表", exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("region", { name: "待验收任务" })).toContainText(
    "改造任务工作区",
  );
  await waitForEntry(
    page.getByRole("article").filter({ hasText: "改造任务工作区" }),
  );
  await page.screenshot({
    path: "/tmp/cocogem-task-redesign/task-board-view.png",
    fullPage: true,
  });
  await page.getByRole("tab", { name: "列表", exact: true }).click();
  const delivered = page
    .getByRole("article")
    .filter({ hasText: "改造任务工作区" });
  await waitForEntry(delivered);
  await mkdir("/tmp/cocogem-task-redesign", { recursive: true });
  await page.screenshot({
    path: "/tmp/cocogem-task-redesign/task-board.png",
    fullPage: true,
  });
  const desktop = page.viewportSize()!;
  await page.setViewportSize({ width: 375, height: 812 });
  const report = delivered.getByRole("button", { name: /讨论纪要.*v1/ });
  const reviewAction = delivered.getByRole("button", {
    name: "去验收",
    exact: true,
  });
  await expect(reviewAction).toBeInViewport();
  await expect(report).toBeInViewport();
  await expect(report.getByText("v1", { exact: true })).toBeVisible();
  expect(
    await delivered.evaluate((row) => row.scrollWidth <= row.clientWidth + 1),
  ).toBe(true);
  await page.screenshot({
    path: "/tmp/cocogem-task-redesign/task-mobile.png",
    fullPage: true,
  });
  const boardURL = page.url();
  const otherWorkspace = await (
    await page.request.post(baseURL + "/api/v1/workspaces", {
      headers,
      data: { name: "跨项目交付检查" },
    })
  ).json();
  await page.goto(`${baseURL}/w/${otherWorkspace.id}?view=tasks`);
  await expect(report).toBeVisible();
  const exactVersion = page.waitForResponse((response) =>
    /\/api\/v1\/artifacts\/[^/]+\/versions\/1$/.test(response.url()),
  );
  await report.focus();
  await report.press("Enter");
  expect((await exactVersion).ok()).toBe(true);
  await expect(page.getByTestId("artifact-detail")).toContainText("已交付");
  await expect(page.getByTestId("artifact-detail")).toContainText("保留分歧");
  await page.getByRole("button", { name: "引用后追问" }).click();
  await expect(page).toHaveURL(threadURL);
  await expect(
    page.getByRole("button", { name: "移除产物引用" }),
  ).toBeVisible();
  await page.goBack();
  await expect(delivered).toBeVisible();
  await page.goto(boardURL);
  await page.setViewportSize(desktop);
  await page
    .getByTestId("conversation-timeline")
    .getByRole("button", { name: /改造任务工作区/ })
    .click();
  await expect(
    page.getByRole("heading", { name: "改造任务工作区", exact: true }),
  ).toBeVisible();
  await page.screenshot({
    path: "/tmp/cocogem-task-redesign/task-detail.png",
    fullPage: true,
  });
  // P7: acceptance is a dedicated dialog reached from the "去验收" action, not
  // an inline form.
  await expect(
    page.getByRole("button", { name: "去验收", exact: true }),
  ).toBeVisible();
  await page.setViewportSize({ width: 430, height: 932 });
  const review = page.getByRole("button", { name: "去验收", exact: true });
  await expect(review).toHaveCount(1);
  await expect(
    page.getByRole("button", { name: "打开会话", exact: true }).first(),
  ).toBeVisible();
  await waitForEntry(review);
  const reviewBox = await review.boundingBox();
  const heading = page.getByRole("heading", {
    name: "改造任务工作区",
    exact: true,
  });
  const hero = await heading.locator("xpath=ancestor::header").boundingBox();
  const owner = await heading
    .locator("xpath=following-sibling::div[1]")
    .boundingBox();
  expect(reviewBox!.height).toBeCloseTo(35.375, 1);
  const hitArea = await review.evaluate((button) => {
    const { x, y, width, height } = button.getBoundingClientRect();
    return [-20, 20].every(
      (offset) =>
        document
          .elementFromPoint(x + width / 2, y + height / 2 + offset)
          ?.closest("button") === button,
    );
  });
  expect(hitArea).toBe(true);
  expect(reviewBox!.y).toBeGreaterThanOrEqual(owner!.y + owner!.height);
  expect(reviewBox!.y + reviewBox!.height).toBeLessThanOrEqual(
    hero!.y + hero!.height,
  );
  await expect(review).toBeInViewport();
  await review.click();
  const acceptance = page.getByRole("dialog", { name: "人工验收" });
  await expect(acceptance).toBeVisible();
  const judgement = acceptance.getByRole("combobox", { name: /^判断/ }).first();
  await judgement.click();
  await acceptance.getByRole("option", { name: "通过", exact: true }).click();
  await acceptance
    .getByRole("checkbox", { name: /会话交付/ })
    .first()
    .check();
  // The dialog's submit is "提交验收"; it stays disabled until every required
  // criterion is judged and passing ones carry evidence.
  const submit = acceptance.getByRole("button", {
    name: "提交验收",
    exact: true,
  });
  await expect(submit).toBeEnabled();
  await submit.click();
  await expect(page.getByLabel("任务属性")).toContainText("已验收");
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goBack();
  await page.getByRole("button", { name: "搜索任务" }).click();
  await expect(page.getByRole("combobox", { name: "筛选项目" })).toContainText(
    workspace.name,
  );
  await page.getByRole("button", { name: "选择", exact: true }).click();
  await page.getByRole("button", { name: "全选当前", exact: true }).click();
  await expect(page.getByText("已选 3 项")).toBeVisible();
  await page
    .getByRole("checkbox", { name: "选择任务：改造任务工作区" })
    .uncheck();
  await expect(page.getByText("已选 2 项")).toBeVisible();
  await page.screenshot({
    path: "/tmp/cocogem-task-redesign/task-selection.png",
    fullPage: true,
  });
  await page.getByRole("button", { name: "永久删除所选" }).click();
  const confirmDelete = page.getByRole("dialog", {
    name: "确认永久删除任务",
  });
  await expect(confirmDelete).toContainText("无法恢复");
  await page.screenshot({
    path: "/tmp/cocogem-task-redesign/task-delete-confirm.png",
    fullPage: true,
  });
  await confirmDelete
    .getByRole("button", { name: "永久删除", exact: true })
    .click();
  await expect(page.getByText(/已永久删除/)).toBeVisible();
  await expect(
    page.getByRole("button", { name: /整理资料与需求/ }),
  ).toHaveCount(0);
  await expect(page.getByRole("button", { name: /验证原生执行/ })).toHaveCount(
    0,
  );
  await expect(page.getByText(/创建第一个任务/)).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "改造任务工作区" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "选择", exact: true }).click();
  await page
    .getByRole("checkbox", { name: "选择任务：改造任务工作区" })
    .check();
  await expect(page.getByText("已选 1 项")).toBeVisible();
  await page.getByRole("button", { name: "退出选择" }).click();
  await expect(page.getByText("已选 1 项")).toHaveCount(0);
  await page.goto(threadURL);
  await expect(
    nav.getByRole("tab", { name: "会话", exact: true }),
  ).toHaveAttribute("aria-selected", "true");
  const members = await (
    await page.request.get(
      `${baseURL}/api/v1/workspaces/${workspace.id}/agents`,
    )
  ).json();
  const member = members.items[0];
  const chat = await (
    await page.request.post(
      `${baseURL}/api/v1/workspaces/${workspace.id}/threads`,
      {
        headers,
        data: {
          title: "先聊想法",
          agent_ids: [member.id],
          coordinator_id: member.id,
        },
      },
    )
  ).json();
  await page.goto(`${baseURL}/w/${workspace.id}/t/${chat.id}`);
  await page.getByLabel("输入问题").fill("解释一下目标和验收的区别。");
  await page.getByRole("button", { name: "发送", exact: true }).click();
  await expect(page.getByTestId("run-status")).toHaveText("已完成", {
    timeout: 30000,
  });
  let current = await (
    await page.request.get(`${baseURL}/api/v1/threads/${chat.id}`)
  ).json();
  expect(current.thread.task_id).toBeFalsy();
  const convert = page.getByRole("button", { name: "转为任务", exact: true });
  await expect(convert).toHaveCount(1);
  await expect(convert).toBeEnabled();
  await convert.click();
  const conversion = page.getByRole("dialog", {
    name: "转为任务",
    exact: true,
  });
  await expect(conversion).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(conversion).toBeHidden();
  await page
    .getByLabel("输入问题")
    .fill("任务触发浏览器验收：按照讨论结果交付一份方案报告。");
  await page.getByRole("button", { name: "发送", exact: true }).click();
  await expect(linkedTask).toBeVisible({
    timeout: 30000,
  });
  expect(page.url()).toContain(`/t/${chat.id}`);
  current = await (
    await page.request.get(`${baseURL}/api/v1/threads/${chat.id}`)
  ).json();
  expect(current.thread.task_id).toBeTruthy();
  await expect(convert).toHaveCount(0);
  expect(current.runs[0].task_id).toBeFalsy();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("tab", { name: "任务", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "持久任务", exact: true }),
  ).toBeVisible();
  const mobileSearch = page.getByRole("searchbox", { name: "搜索任务" });
  if (!(await mobileSearch.isVisible()))
    await page.getByRole("button", { name: "搜索任务" }).click();
  await expect(mobileSearch).toBeVisible();
  await mobileSearch.fill("无匹配的手机测试任务");
  await expect(page.getByText("没有匹配的任务。")).toBeVisible();
  await mobileSearch.fill("");
  await expect(
    page.getByRole("button", { name: "新建任务", exact: true }),
  ).toHaveCount(1);
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBeTruthy();
});
