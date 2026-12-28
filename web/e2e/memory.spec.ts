import { expect, test, type Page } from "@playwright/test";
import { openSettings } from "./helpers";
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

async function expectNoOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);
}

test("washed Skills and Learning settings, folded Advanced controls, and workspace isolation on desktop and phone", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const auth = await (
    await page.request.post(baseURL + "/auth/setup", {
      data: { password: "memory-e2e-isolated" },
    })
  ).json();
  const headers = { "X-CSRF-Token": auth.csrf_token };
  const post = async (path: string, data: unknown) => {
    const res = await page.request.post(baseURL + "/api/v1/" + path, {
      headers,
      data,
    });
    expect(res.ok(), await res.text()).toBeTruthy();
    return res.json();
  };

  const wsA = await post("workspaces", { name: "项目甲" });
  const wsB = await post("workspaces", { name: "项目乙" });

  // Seed one skill habit and one project-scoped fact.
  await post("learning/entries", {
    type: "habit",
    scope: "skill",
    skill_id: "file-delivery",
    title: "CSV 检查 BOM",
    body: "避免乱码",
  });
  await post("learning/entries", {
    type: "fact",
    scope: "project",
    workspace_id: wsA.id,
    title: "仅甲项目可见事实",
    body: "秘密配置",
  });

  // Cross-workspace isolation negative assertion.
  const ovB = await (
    await page.request.get(
      `${baseURL}/api/v1/learning/overview?workspace_id=${wsB.id}`,
    )
  ).json();
  expect(
    ovB.facts.some((f: { title: string }) => f.title === "仅甲项目可见事实"),
  ).toBe(false);

  // Open Settings -> 技能: washed default layer.
  await page.goto(`${baseURL}/w/${wsA.id}`);
  await openSettings(page);
  await page.getByRole("button", { name: "技能", exact: true }).click();
  await expect(page.getByText("含 1 条个人习惯")).toBeVisible();
  await expect(page.getByText(/Use when /)).toHaveCount(0);
  await expect(page.getByText(/\.agents\/skills/)).not.toBeVisible();
  await expectNoOverflow(page);

  // Expand Advanced: custom skill create/delete + open local folder.
  await page.getByText(/本地文件、官方更新与自定义技能/).click();
  await expect(
    page.getByRole("button", { name: "打开本地目录" }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "新建自定义技能" }),
  ).toBeInViewport({ ratio: 1 });
  await page.getByRole("button", { name: "打开本地目录" }).click();
  await expect(page.getByText("已尝试打开本地技能目录。")).toBeVisible();

  await page.getByRole("button", { name: "新建自定义技能" }).click();
  await expect(
    page.getByRole("button", { name: "保存技能文件" }),
  ).toBeInViewport({ ratio: 1 });
  await page.getByLabel(/技能标识/).fill("e2e-custom-skill");
  await page
    .getByLabel("技能内容")
    .fill(
      "---\nname: e2e-custom-skill\ndescription: E2E custom skill.\n---\n\nRun step.\n",
    );
  await page.getByRole("button", { name: "保存技能文件" }).click();
  await expect(page.getByText("e2e-custom-skill")).toBeVisible();
  await expectNoOverflow(page);

  // Switch to Settings -> 学习: default unlimited budget + explicit cap switch + fail-open embedding probe.
  await page.getByRole("button", { name: "返回设置" }).click();
  await page.getByRole("button", { name: "学习", exact: true }).click();
  await expect(
    page.getByRole("radiogroup", { name: "每日 Token 上限" }),
  ).toBeVisible();
  await expect(
    page.getByRole("radio", { name: /不限制（默认）/ }),
  ).toBeChecked();
  await expect(page.getByLabel("负责学习的成员")).toBeVisible();
  await expectNoOverflow(page);

  const automatic = page.getByRole("switch", { name: "自动学习" });
  await expect(automatic).toBeChecked();
  await automatic.click();
  await page.getByRole("radio", { name: /限制每日上限/ }).click();
  await page.getByLabel("每日上限（Tokens）").fill("3000000");
  await page.getByRole("button", { name: "保存" }).click();
  await expect(page.getByText("学习设置已保存。")).toBeVisible();
  await expectNoOverflow(page);

  await page.reload();
  await page.getByRole("button", { name: "学习", exact: true }).click();
  await expect(automatic).not.toBeChecked();
  await expect(page.getByLabel("每日上限（Tokens）")).toHaveValue("3000000");
  const learnerStatus = async () =>
    (
      await (
        await page.request.get(baseURL + "/api/v1/learning/overview")
      ).json()
    ).status.state;
  await expect.poll(learnerStatus).toBe("manual_only");
  await automatic.click();
  await page.getByRole("radio", { name: /不限制（默认）/ }).click();
  await page.getByRole("button", { name: "保存" }).click();
  await expect(page.getByText("学习设置已保存。")).toBeVisible();

  await expect.poll(learnerStatus).not.toBe("manual_only");
  await page.getByText(/高级（外部语义检索与索引维护）/).click();
  await page.getByLabel("接口地址").fill("http://127.0.0.1:1/v1/embeddings");
  await page.getByLabel("模型名").fill("bge-m3");
  await page.getByRole("button", { name: "测试连接" }).click();
  await expect(
    page.getByText(/未连上，已自动使用本地关键词检索/),
  ).toBeVisible();

  // Phone viewport check.
  await page.setViewportSize({ width: 390, height: 844 });
  await expectNoOverflow(page);
  await page.getByRole("button", { name: "返回设置" }).click();
  await page.getByRole("button", { name: "技能", exact: true }).click();
  await expectNoOverflow(page);
});
