import { expect, test } from "@playwright/test";
import type { NotificationList } from "../src/api/notifications";
import setup from "./setup";

let base = "";
let cleanup: (() => Promise<void>) | undefined;
test.beforeAll(async () => {
  const previous = process.env.COCOGEM_TEST_BASE;
  cleanup = await setup();
  base = process.env.COCOGEM_TEST_BASE!;
  process.env.COCOGEM_TEST_BASE = previous;
});
test.afterAll(async () => cleanup?.());

test("opens an earlier reply, the exact decision and its resulting task delivery", async ({
  page,
}) => {
  test.setTimeout(120000);
  const auth = await (
    await page.request.post(base + "/auth/setup", {
      data: { password: "notification-fixture-password" },
    })
  ).json();
  const headers = { "X-CSRF-Token": auth.csrf_token };
  const post = async (path: string, data: unknown) => {
    const response = await page.request.post(base + "/api/v1/" + path, {
      headers: { ...headers, "Idempotency-Key": crypto.randomUUID() },
      data,
    });
    expect(response.ok(), await response.text()).toBe(true);
    return response.json();
  };
  const get = async (path: string) =>
    (await page.request.get(base + "/api/v1/" + path)).json();
  const notifications = (): Promise<NotificationList> => get("notifications");
  const workspace = await post("workspaces", { name: "检查结果通知" });
  const project = "workspaces/" + workspace.id;
  const member = (await get(project + "/agents")).items[0];
  const thread = await post(project + "/threads", {
    title: "对比两版",
    agent_ids: [member.id],
    coordinator_id: member.id,
  });
  for (const message of ["总结第一版", "总结第二版"]) {
    const run = await post("threads/" + thread.id + "/runs", {
      message,
      targets: [member.id],
    });
    await expect
      .poll(async () => (await get("runs/" + run.id)).run.status, {
        timeout: 30000,
      })
      .toBe("succeeded");
  }
  const replies = (await notifications()).items;
  expect(replies.map((item) => item.event_type)).toEqual([
    "conversation_replied",
    "conversation_replied",
  ]);
  const first = replies[1];
  expect(first.message_cursor).toBeTruthy();
  expect(first.detail).toContain("对比两版");
  const bell = page.getByTestId("notif-bell-btn");
  const drawer = page.getByTestId("notification-drawer");
  await page.goto(base + "/w/" + workspace.id + "/t/" + thread.id);
  await bell.click();
  const oldReply = drawer.getByRole("button", { name: "查看回复" }).last();
  await oldReply.press("Enter");
  const source = page.locator("#message-" + first.target!.message_id);
  await expect(source).toBeInViewport();
  await expect(source).toBeFocused();
  expect(new URL(page.url()).searchParams.get("cursor")).toBe(
    first.message_cursor,
  );
  await page.reload();
  await expect(source).toBeInViewport();
  await bell.click();
  await drawer.getByRole("button", { name: "查看回复" }).first().click();
  const newer = page.locator("#message-" + replies[0].target!.message_id);
  await expect(newer).toBeFocused();
  await page.goBack();
  await expect(newer).toHaveCount(0);
  await expect(source).toBeFocused();
  await page.goForward();
  await expect(newer).toBeFocused();

  const { task } = await post(project + "/tasks", {
    request_id: crypto.randomUUID(),
    title: "确认收件人",
    goal: "COCOGEM_ASK_QUESTION_E2E 请核对修复收件人",
  });
  await page.goto(base + "/w/" + workspace.id + "/tasks/" + task.id);
  await page.getByRole("button", { name: "开始执行", exact: true }).click();
  await expect(page.getByTestId("conversation-questions")).toBeVisible({
    timeout: 30000,
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await bell.click();
  const action = drawer.getByRole("button", { name: "查看问题" });
  await expect(action).toBeInViewport();
  await action.click();
  const question = (await notifications()).items[0];
  expect(question.event_type).toBe("question_opened");
  await expect
    .poll(async () => (await notifications()).items[0].read)
    .toBe(true);
  const target = page.locator("#question-" + question.target!.question_id);
  await expect(target).toBeFocused();
  await expect(target).toBeInViewport();
  await target.getByRole("button", { name: "提交回答" }).click();
  await expect
    .poll(
      async () => (await notifications()).items.map((item) => item.event_type),
      { timeout: 30000 },
    )
    .toEqual([
      "task_delivered",
      "conversation_replied",
      "conversation_replied",
    ]);
  await bell.click();
  await drawer.getByRole("button", { name: "查看成果" }).click();
  await expect(page).toHaveURL(
    base + "/w/" + workspace.id + "/tasks/" + task.id + "#deliverables",
  );
  await expect(page.locator("#deliverables")).toBeInViewport();
  await expect(page.locator("#deliverables")).toBeFocused();
  await expect(page.locator("#deliverables")).toContainText(
    "QUESTION_RESUMED_DONE",
  );

  const delivery = (await notifications()).items[0];
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.getByRole("button", { name: "去验收", exact: true }).click();
  await page
    .getByRole("dialog", { name: "人工验收" })
    .getByRole("button", { name: /一键验收通过/ })
    .click();
  await expect
    .poll(async () => (await notifications()).items[0].event_type)
    .toBe("task_accepted");
  const accepted = await notifications();
  expect(accepted.items).toHaveLength(3);
  expect(accepted.items[0].id).toBe(delivery.id);
  expect(accepted.items[0].task_id).toBe(task.id);
  expect(accepted.unread_count).toBe(1);
  await bell.click();
  await drawer.getByRole("button", { name: "清空通知" }).click();
  await expect(drawer).toContainText("暂时没有通知记录");
  expect((await get("tasks/" + task.id)).task.status).toBe("completed");
});
