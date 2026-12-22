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

async function expectNoOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

test("reflection review queue, regression suite, batch comparison, and persistence", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1366, height: 900 });
  const { initialized } = await (
    await page.request.get(`${base}/auth/status`)
  ).json();
  const auth = await (
    await page.request.post(
      `${base}${initialized ? "/auth/login" : "/auth/setup"}`,
      { data: { password: "learning-e2e-password" } },
    )
  ).json();
  const headers = { "X-CSRF-Token": auth.csrf_token };
  const post = async (path: string, data: unknown) => {
    const res = await page.request.post(`${base}/api/v1/${path}`, {
      headers,
      data,
    });
    expect(res.ok(), await res.text()).toBe(true);
    return res.json();
  };
  const ws = await post("workspaces", { name: "学习与回归验收" });

  // Enable memory + async reflection via settings API.
  const patchRes = await page.request.patch(
    `${base}/api/v1/workspaces/${ws.id}/learning-settings`,
    {
      headers,
      data: {
        memory_enabled: true,
        reflection_enabled: true,
        reflection_daily_budget: 6,
      },
    },
  );
  expect(patchRes.ok(), await patchRes.text()).toBe(true);

  // Trigger a reflection job and wait for proposed draft.
  await post(`workspaces/${ws.id}/reflections`, {
    request_id: crypto.randomUUID(),
    trigger_type: "user_correction",
    summary: "导出 CSV 使用 UTF-8 BOM",
    correction_note: "避免 Excel 打开中文乱码",
    hints: ["csv", "bom"],
  });
  await expect
    .poll(async () => {
      const data = await (
        await page.request.get(`${base}/api/v1/workspaces/${ws.id}/memories?status=proposed`)
      ).json();
      return data.items?.length ?? 0;
    })
    .toBe(1);

  // Open Learning -> Pending Review and verify/approve the inferred draft.
  await page.goto(`${base}/w/${ws.id}?view=learning`);
  await expect(page.getByText("避免 Excel 打开中文乱码")).toBeVisible();
  await expectNoOverflow(page);
  await page.getByRole("button", { name: "核实并批准" }).click();
  await page.getByRole("button", { name: "确认写入并批准" }).click();
  await expect(page.getByText(/暂无待审核的反思草稿/)).toBeVisible();
  const activeRes = await (
    await page.request.get(`${base}/api/v1/workspaces/${ws.id}/memories?status=active`)
  ).json();
  expect(activeRes.items?.length).toBe(1);

  // Switch to Regressions tab, create a suite with 2 cases, run 2 batches, and compare.
  await page.getByRole("tab", { name: "回归测试" }).click();
  await page.getByLabel("新建套件名称").fill("CSV 回归套件");
  await page.getByRole("button", { name: "创建套件" }).click();
  await expect(page.getByText(/快照摘要/)).toBeVisible();

  for (const [title, goal] of [
    ["BOM 检查", "FAIL_FIRST 导出 CSV"],
    ["普通回复检查", "说明导出编码"],
  ]) {
    await page.getByLabel("用例标题").fill(title);
    await page.getByLabel("任务目标").fill(goal);
    await page.getByLabel("必须包含的文本").fill("EVAL_PASS_UTF8_BOM");
    await page.getByRole("button", { name: "加入当前套件" }).click();
    await expect(page.getByLabel("用例标题")).toHaveValue("");
  }

  // Batch 1 (baseline)
  await page.getByLabel("批次标签").fill("baseline");
  await page.getByRole("button", { name: "运行回归批次" }).click();
  await expect(page.getByLabel("批次标签")).toHaveValue("");
  await expect
    .poll(async () => {
      const data = await (
        await page.request.get(`${base}/api/v1/workspaces/${ws.id}/eval/batches`)
      ).json();
      return data.items?.[0]?.state;
    })
    .toBe("failed");

  // Batch 2 (candidate)
  await page.getByLabel("批次标签").fill("candidate");
  await page.getByRole("button", { name: "运行回归批次" }).click();
  await expect(page.getByLabel("批次标签")).toHaveValue("");
  await expect
    .poll(async () => {
      const data = await (
        await page.request.get(`${base}/api/v1/workspaces/${ws.id}/eval/batches`)
      ).json();
      return data.items?.length === 2 ? data.items[0].state : "";
    })
    .toBe("succeeded");

  await page.getByRole("button", { name: "刷新" }).click();
  await page.getByRole("button", { name: "对比两批结果" }).click();
  const cmp = page.getByRole("region", { name: "批次对比" });
  await expect(cmp).toBeVisible();
  await expect(cmp.getByText("改进", { exact: true })).toBeVisible();
  await expectNoOverflow(page);

  // Mobile 390x844 check + reload persistence
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await expect(page.getByRole("heading", { name: "学习与回归" })).toBeVisible();
  await page.getByRole("tab", { name: "回归测试" }).click();
  await expect(page.getByRole("heading", { name: "candidate", exact: true })).toBeVisible();
  await expectNoOverflow(page);
});
