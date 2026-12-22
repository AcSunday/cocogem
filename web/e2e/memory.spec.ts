import { expect, test } from "@playwright/test";
import { startBrowserFixture } from "./setup";

let baseURL = "";
let cleanup: (() => Promise<void>) | undefined;
test.beforeAll(async () => {
  const previous = process.env.COCOGEM_TEST_BASE;
  cleanup = await startBrowserFixture();
  baseURL = process.env.COCOGEM_TEST_BASE!;
  process.env.COCOGEM_TEST_BASE = previous;
});
test.afterAll(async () => cleanup?.());

test("workspace memory toggle, scope, source, approval, revocation, and forget work on desktop and phone", async ({
  page,
}, info) => {
  await page.setViewportSize({ width: 1366, height: 900 });
  const auth = await (
    await page.request.post(baseURL + "/auth/setup", {
      data: { password: "memory-e2e-isolated" },
    })
  ).json();
  const headers = { "X-CSRF-Token": auth.csrf_token };
  const create = async (path: string, data: unknown) => {
    const result = await page.request.post(baseURL + "/api/v1/" + path, {
      headers,
      data,
    });
    expect(result.ok(), await result.text()).toBeTruthy();
    return result.json();
  };
  const workspace = await create("workspaces", { name: "数据分析" });
  const path = "workspaces/" + workspace.id;
  const { items: members } = await (
    await page.request.get(baseURL + "/api/v1/" + path + "/agents")
  ).json();
  const thread = async (index: number) =>
    create(path + "/threads", {
      title: "记忆对话" + index,
      agent_ids: members.map((item: { id: string }) => item.id),
      coordinator_id: members[index].id,
    });
  const first = await thread(0);
  const second = await thread(1);
  const open = async (id: string) =>
    page.goto(baseURL + "/w/" + workspace.id + "/t/" + id);
  const input = page.getByLabel("输入问题");
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true });
  const send = async (text: string) => {
    await input.fill(text);
    await button("发送").click();
    await expect(page.getByTestId("run-status")).toHaveText("已完成", {
      timeout: 20000,
    });
  };
  const topic = "blue_export";
  const body = "blue_export 报表统一导出为 UTF-8 CSV。";
  const memoryRequests: string[] = [];
  page.on("request", (req) => {
    if (req.url().includes("/memories")) memoryRequests.push(req.url());
  });
  // Memory starts disabled per workspace: zero remember buttons and zero /memories requests.
  await open(first.id);
  await send(body);
  expect(memoryRequests).toHaveLength(0);
  await expect(
    page
      .getByRole("article", { name: "你的消息" })
      .getByRole("button", { name: "记住" }),
  ).toHaveCount(0);

  // Enable workspace memory via Settings -> 学习与进化 switch and verify persistence.
  await button("设置").click();
  await page.getByRole("tab", { name: "学习与进化" }).click();
  const toggle = page.getByRole("switch", { name: "启用本项目长期记忆" });
  await expect(toggle).not.toBeChecked();
  await toggle.click();
  await expect(toggle).toBeChecked();
  await expect(page.getByText("已开启")).toBeVisible();
  await button("关闭窗口").click();
  await open(first.id);
  await expect(
    page
      .getByRole("article", { name: "你的消息" })
      .getByRole("button", { name: "记住" }),
  ).toBeVisible();

  await input.fill("保留草稿");
  const remember = page
    .getByRole("article", { name: "你的消息" })
    .getByRole("button", { name: "记住" });
  await remember.click();
  const modal = page.getByRole("dialog", { name: "记住" });
  await expect(modal.getByLabel("摘录")).toHaveValue(body);
  await modal.getByLabel("主题").fill(topic);
  await modal.getByLabel("类型", { exact: true }).click();
  await page.getByRole("option", { name: "经验" }).click();
  await expect(modal.getByLabel(members[1].display_name)).toBeChecked();
  await page.screenshot({
    path: info.outputPath("memory-desktop.png"),
    animations: "disabled",
  });
  await button("保存提案").click();
  await expect(button("批准使用")).toBeVisible();
  await expect(modal.getByText("待审核")).toBeVisible();
  await button("批准使用").click();
  await expect(modal.getByText("已生效")).toBeVisible();
  await expect(modal.getByText(/可见成员/)).toContainText(
    members[1].display_name,
  );
  await button("完成").click();
  await expect(input).toHaveValue("保留草稿");
  const excluded = await create("workspaces", { name: "未授权" });
  const result = await page.request.get(
    baseURL + "/api/v1/workspaces/" + excluded.id + "/memories?q=" + topic,
  );
  expect(result.ok()).toBeTruthy();
  expect((await result.json()).items).toEqual([]);
  await page.setViewportSize({ width: 390, height: 844 });
  await remember.click();
  await expect(
    modal.getByRole("button", { name: /blue_export.*已生效/ }),
  ).toBeVisible();
  await expect(modal.getByText(/可见成员/)).toContainText(
    members[0].display_name,
  );
  const source = modal.getByRole("link", { name: "查看原消息" });
  await expect(source).toHaveAttribute(
    "href",
    new RegExp("/t/" + first.id + "#message-"),
  );
  expect(
    await modal.evaluate(
      (n) =>
        n.scrollWidth <= n.clientWidth &&
        n.getBoundingClientRect().right <= innerWidth,
    ),
  ).toBeTruthy();
  await page.screenshot({
    path: info.outputPath("memory-phone.png"),
    animations: "disabled",
  });
  await button("关闭窗口").click();
  await expect(input).toHaveValue("保留草稿");
  await open(second.id);
  await send("上次 blue_export 报表怎么导出？");
  await button("本次记忆").click();
  await expect(page.getByText("已提供", { exact: true })).toBeVisible();
  await expect(page.getByText(/匹配原因/)).toBeVisible();
  await expect(page.getByText(body, { exact: true })).toBeVisible();
  await page.screenshot({
    path: info.outputPath("memory-use-phone.png"),
    animations: "disabled",
  });
  const opened = page.context().waitForEvent("page");
  await page.getByRole("link", { name: "查看原消息" }).click();
  const original = await opened;
  const target = original.locator('article[data-source-message="true"]');
  await expect(target).toContainText(body);
  await expect(target).toBeInViewport();
  await original.close();
  await page.setViewportSize({ width: 1366, height: 900 });
  await page.goto(baseURL + "/w/" + workspace.id);
  await button("设置").click();
  await page.getByRole("tab", { name: "学习与进化" }).click();
  const list = page.getByRole("region", { name: "记忆" });
  await button("新建记忆").click();
  await modal.getByLabel("主题").fill(topic);
  await modal.getByLabel("摘录").fill("blue_export 报表改用 JSON。");
  await modal.getByLabel("类型", { exact: true }).click();
  await page.getByRole("option", { name: "经验" }).click();
  await button("保存提案").click();
  await expect(modal.getByRole("alert")).toContainText(
    "新旧要求冲突，暂未使用",
  );
  await expect(modal.getByText(body, { exact: true })).toBeVisible();
  await expect(button("批准使用")).toHaveCount(0);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(
    await modal.evaluate(
      (n) =>
        n.scrollWidth <= n.clientWidth &&
        n.getBoundingClientRect().right <= innerWidth,
    ),
  ).toBeTruthy();
  await page.screenshot({
    path: info.outputPath("memory-conflict-phone.png"),
    animations: "disabled",
  });
  await button("拒绝").click();
  await expect(modal.getByText("已拒绝")).toBeVisible();
  await button("完成").click();
  await page.setViewportSize({ width: 1366, height: 900 });
  await list.getByRole("button", { name: /blue_export.*已生效/ }).click();
  await page.screenshot({
    path: info.outputPath("memory-list-desktop.png"),
    animations: "disabled",
  });
  await button("历史").click();
  await expect(list.getByText(/v1 · 已生效/)).toBeVisible();
  await button("撤回").click();
  await button("确认撤回").click();
  await expect(
    list.getByRole("button", { name: /blue_export.*已撤回/ }),
  ).toBeVisible();
  await list.getByRole("button", { name: /blue_export.*已撤回/ }).click();
  await button("历史").click();
  await button("遗忘").click();
  await page.getByLabel("永久遗忘全部版本").click();
  await button("确认遗忘").click();
  await expect(list.getByText(/本机已阻断全部版本/)).toBeVisible();
  await expect(list.getByText(body)).toHaveCount(0);
  await open(second.id);
  await button("本次记忆").click();
  await expect(page.getByText("这次回复没有记忆记录。")).toBeVisible();
  await expect(page.getByText(body, { exact: true })).toHaveCount(0);
});
