import { expect, test, type Page } from "@playwright/test";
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

async function expectNoHorizontalOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

for (const width of [1366, 390]) {
  test(`persisted quota wait, named retry, reassignment, and uncertain state at ${width}px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
    const { initialized } = await (
      await page.request.get(base + "/auth/status")
    ).json();
    const auth = await (
      await page.request.post(
        base + (initialized ? "/auth/login" : "/auth/setup"),
        { data: { password: "quota-wait-test" } },
      )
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
    const workspace = await post("workspaces", { name: "额度恢复 " + width });
    const roster = await get(`workspaces/${workspace.id}/agents`);
    const ids = roster.items.map((a: { id: string }) => a.id);
    const [first, second] = roster.items;
    const profile = await page.request.patch(
      base + "/api/v1/agents/" + second.id,
      {
        headers: { ...headers, "If-Match": String(second.revision) },
        data: {
          ...second,
          capabilities: first.capabilities,
          executor: first.executor,
          model: first.model,
          thinking_level: first.thinking_level,
        },
      },
    );
    expect(profile.ok(), await profile.text()).toBe(true);

    for (const named of [true, false]) {
      const title = named ? "原成员恢复" : "确认改派";
      const thread = await post(`workspaces/${workspace.id}/threads`, {
        title,
        agent_ids: ids,
        coordinator_id: ids[0],
      });
      const message = `额度恢复浏览器验收：${title} ${width}`;
      const { task } = await post(`workspaces/${workspace.id}/tasks`, {
        thread_id: thread.id,
        owner_member_id: ids[0],
        goal: message,
      });
      const source = await post(`threads/${thread.id}/runs`, {
        message,
        targets: named ? [ids[0]] : [],
      });
      const read = () => get("tasks/" + task.id);
      await expect
        .poll(async () => (await read()).task.waiting_reason)
        .toBe("quota_exhausted");
      const before = await read();
      const wait = before.task.resource_wait;
      expect(wait.run_id).toBe(source.id);
      expect(wait.retry_allowed).toBe(true);

      // Usage page displays waiting count and expands quota details.
      await page.goto(`${base}/w/${workspace.id}?view=usage`);
      const summary = page.getByText(/当前有 .* 个任务等待额度恢复/);
      await expect(summary).toBeVisible();
      await summary.click();
      await expect(page.getByText(/订阅归属未知/).first()).toBeVisible();
      await expect(page.getByText(/恢复时间暂时未知/).first()).toBeVisible();
      await expectNoHorizontalOverflow(page);

      // Task Detail shows wait banner and preserves state across reload.
      await page.goto(`${base}/w/${workspace.id}/tasks/${task.id}`);
      const panel = page.getByRole("region", { name: "等待恢复" });
      await expect(panel).toBeVisible();
      await expect(page.getByText(/订阅额度已用完，进度已保存/).first()).toBeVisible();
      await page.reload();
      await expect(panel).toContainText("恢复时间暂时未知");
      await expectNoHorizontalOverflow(page);
      expect((await read()).task.resource_wait).toEqual(wait);

      const reassign = panel.getByRole("button", { name: "确认改派此步骤" });
      if (named) {
        await expect(reassign).toHaveCount(0);
      } else {
        expect(wait.replacement_agent_ids?.length).toBeGreaterThan(0);
        await panel.getByRole("combobox", { name: "改派给" }).click();
        await page
          .locator(`[role="option"][data-value="${wait.replacement_agent_ids[0]}"]`)
          .click();
        await expect(reassign).toBeEnabled();
      }

      const retryReq = page.waitForResponse((r) =>
        r.url().endsWith(`/${source.id}/retry`),
      );
      await (
        named
          ? panel.getByRole("button", { name: "恢复后重试原步骤" })
          : reassign
      ).click();
      const reply = await retryReq;
      expect(reply.ok(), await reply.text()).toBe(true);
      const retried = await reply.json();
      expect(retried.retry_of_step_id).toBe(wait.pending_step_ref);
      await expect
        .poll(async () => (await get(`runs/${retried.id}`)).run.status, {
          timeout: 30000,
        })
        .toBe("succeeded");
      await expect
        .poll(async () => (await read()).task.resource_wait)
        .toBeFalsy();
      const deliveries = await get(`tasks/${task.id}/deliveries`);
      expect(deliveries.runs).toHaveLength(2);
      expect(deliveries.messages).toHaveLength(1);
      expect(deliveries.messages[0].content).toContain("额度恢复后完成的交付。");

      if (named) {
        // Verify retry_allowed: false state hides retry controls and avoids overflow.
        const uncertain = {
          ...before,
          task: {
            ...before.task,
            status: "waiting",
            waiting_reason: "quota_exhausted",
            resource_wait: {
              ...wait,
              retry_allowed: false,
              replacement_agent_ids: [],
              resume_condition: "上次调用可能已产生效果，需先核对，不能重复执行",
            },
          },
        };
        await page.route(`**/api/v1/tasks/${task.id}`, (route) =>
          route.fulfill({ json: uncertain }),
        );
        await page.goto(`${base}/w/${workspace.id}/tasks/${task.id}`);
        await expect(
          page
            .getByRole("region", { name: "等待恢复" })
            .getByText("上次调用可能已产生效果，需先核对，不能重复执行"),
        ).toBeVisible();
        await expect(
          page.getByRole("button", { name: "恢复后重试原步骤" }),
        ).toHaveCount(0);
        await expect(
          page.getByRole("button", { name: "确认改派此步骤" }),
        ).toHaveCount(0);
        await expectNoHorizontalOverflow(page);
        await page.unroute(`**/api/v1/tasks/${task.id}`);
      }
    }
  });
}
