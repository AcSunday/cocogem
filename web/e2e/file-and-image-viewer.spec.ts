import { expect, test } from "@playwright/test";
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

test("opens files at exact lines and diffs, renders visual evidence thumbnails & lightbox, and admits full_access ordinary chat commands", async ({
  page,
}) => {
  test.setTimeout(120000);
  const status = await (await page.request.get(`${baseURL}/auth/status`)).json();
  const auth = await (
    await page.request.post(
      `${baseURL}${status.initialized ? "/auth/login" : "/auth/setup"}`,
      { data: { password: "p0-file-image-password" } },
    )
  ).json();
  const headers = { "X-CSRF-Token": auth.csrf_token };

  // Find seeded fixtures root and point workspace at fixtures/git-demo so real
  // source files, PNG evidence, and live git diffs all work end-to-end.
  const dirs = await (
    await page.request.get(`${baseURL}/api/v1/directories`)
  ).json();
  const fixturesRoot: string =
    dirs.path || dirs.items?.[0]?.path || "";
  expect(fixturesRoot).toBeTruthy();

  const ws = await (
    await page.request.post(`${baseURL}/api/v1/workspaces`, {
      headers,
      data: { name: "P0 验收空间", root: `${fixturesRoot}/git-demo` },
    })
  ).json();
  const th = await (
    await page.request.post(`${baseURL}/api/v1/workspaces/${ws.id}/threads`, {
      headers,
      data: { title: "P0 文件与视觉验收" },
    })
  ).json();

  await page.goto(`${baseURL}/w/${ws.id}/t/${th.id}`);

  // 1. Switch permission mode to Full access (完全访问) in Composer.
  const modeSelect = page.getByRole("combobox", { name: "权限模式" });
  await modeSelect.click();
  await page.getByRole("option", { name: "完全访问" }).click();

  const composer = page.locator("#composer-input");

  // 2. Member reads a file, captures PNG visual evidence via view_image, and cites line references.
  await composer.fill("COCOGEM_P0_FILE_IMAGE_E2E 请检查 src/demo.go 并截图验收");
  await page.getByRole("button", { name: "发送" }).click();

  await expect(page.getByText("已核查").last()).toBeVisible({ timeout: 30000 });

  // Inline markdown image resolves directly from the captured image source and
  // loads real PNG bytes without duplicating in the bottom visual-evidence strip.
  const inlineImg = page.getByAltText("验收截图").last();
  await expect(inlineImg).toBeVisible();
  await expect(inlineImg).toHaveAttribute(
    "src",
    /\/api\/v1\/sources\/.+\/original\?inline=1/,
  );
  await expect
    .poll(async () =>
      inlineImg.evaluate(
        (img: HTMLImageElement) => img.complete && img.naturalWidth > 0,
      ),
    )
    .toBe(true);
  await expect(page.getByTestId("visual-evidence-strip")).toHaveCount(0);

  await inlineImg.locator("..").click();
  const lightbox = page.getByTestId("media-lightbox");
  await expect(lightbox).toBeVisible();
  await expect(lightbox.locator("h2")).toHaveCount(0);
  const lightboxImg = lightbox.locator("img");
  await expect(lightboxImg).toBeVisible();
  await lightboxImg.click();
  await expect(lightbox).toHaveCount(0);

  await inlineImg.locator("..").click();
  await expect(lightbox).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(lightbox).toHaveCount(0);

  // Clicking `src/demo.go:3-5` opens FileViewerModal with lines 3-5 highlighted & Diff tab populated.
  await page.getByRole("button", { name: "src/demo.go:3-5" }).last().click();
  const fileModal = page.getByTestId("file-viewer-modal");
  await expect(fileModal).toBeVisible();
  const codeView = page.getByTestId("file-code-viewport");
  await expect(codeView.locator('[data-line="3"]')).toHaveAttribute(
    "data-highlighted",
    "true",
  );
  await expect(codeView.locator('[data-line="4"]')).toHaveAttribute(
    "data-highlighted",
    "true",
  );
  await expect(codeView.locator('[data-line="5"]')).toHaveAttribute(
    "data-highlighted",
    "true",
  );

  // Switch to Diff tab and verify git diff hunks are shown.
  await fileModal.getByRole("tab", { name: "变更 Diff" }).click();
  const diffView = page.getByTestId("file-diff-viewport");
  await expect(diffView).toContainText("after-dirty");
  await page.keyboard.press("Escape");
  await expect(fileModal).toHaveCount(0);

  // 3. Ordinary chat in full_access executes run_command directly with no blocks.
  await composer.fill("COCOGEM_P0_FULL_ACCESS_CMD 请在普通对话直接运行命令");
  await page.getByRole("button", { name: "发送" }).click();
  await expect(
    page.getByText("普通对话命令执行成功：FULL_ACCESS_COMMAND_OK").last(),
  ).toBeVisible({ timeout: 30000 });

  // 4. PlanOnly still locks write & command execution even when global mode is full_access.
  const planChip = page.getByRole("button", { name: "仅规划" });
  await planChip.click();
  await expect(planChip).toHaveAttribute("aria-pressed", "true");
  await composer.fill("COCOGEM_P0_PLAN_ONLY_CMD 仅规划模式验证只读约束");
  await page.getByRole("button", { name: "发送" }).click();
  await expect(
    page.getByText("PLAN_ONLY_VERIFIED: 只读模式已限制命令与写入").last(),
  ).toBeVisible({ timeout: 30000 });
});

test("keeps outer deliverable rows compact and renders inline image and video deliverables inside artifact reader with unified top-layer lightbox", async ({
  page,
}) => {
  test.setTimeout(120000);
  const status = await (await page.request.get(`${baseURL}/auth/status`)).json();
  const auth = await (
    await page.request.post(
      `${baseURL}${status.initialized ? "/auth/login" : "/auth/setup"}`,
      { data: { password: "p0-file-image-password" } },
    )
  ).json();
  const headers = { "X-CSRF-Token": auth.csrf_token };

  const settings = await (await page.request.get(`${baseURL}/api/v1/settings`)).json();
  await page.request.patch(`${baseURL}/api/v1/settings`, {
    headers: { ...headers, "If-Match": String(settings.revision) },
    data: { execution_mode: "full_access" },
  });

  const ws = await (
    await page.request.post(`${baseURL}/api/v1/workspaces`, {
      headers,
      data: { name: "媒体产物验收空间" },
    })
  ).json();
  const { items: members } = await (
    await page.request.get(`${baseURL}/api/v1/workspaces/${ws.id}/agents`)
  ).json();
  const member = members[0];
  const th = await (
    await page.request.post(`${baseURL}/api/v1/workspaces/${ws.id}/threads`, {
      headers,
      data: {
        title: "图文视频产物验收",
        agent_ids: [member.id],
        coordinator_id: member.id,
      },
    })
  ).json();

  await page.goto(`${baseURL}/w/${ws.id}/t/${th.id}`);
  await page.locator("#composer-input").fill("媒体产物浏览器验收：交付截图与录屏验收证据。");
  await page.getByRole("button", { name: "发送", exact: true }).click();
  await expect(page.getByText("已交付截图、录屏与验收说明。").last()).toBeVisible({
    timeout: 30000,
  });

  await expect(page.getByTestId("visual-evidence-strip")).toHaveCount(0);
  const artifactStrip = page.getByLabel("第 1 次协作产物");
  const artifactCard = artifactStrip.getByRole("button", { name: /UI 媒体验收报告/ });
  await expect(artifactCard).toBeVisible();
  await expect(artifactStrip.locator("img")).toHaveCount(0);
  await expect(artifactStrip.locator("video")).toHaveCount(0);
  await expect(artifactCard).not.toContainText("home.png");
  await expect(artifactCard).not.toContainText("demo.mp4");
  await expect(artifactCard).not.toContainText("extra.png");
  await expect(artifactCard).not.toContainText("notes.txt");

  const { items: tasks } = await (
    await page.request.get(`${baseURL}/api/v1/workspaces/${ws.id}/tasks`)
  ).json();
  const promoted = tasks.find((item: { task: { thread_id: string } }) => item.task.thread_id === th.id);
  expect(promoted?.task?.id).toBeTruthy();

  await page.goto(`${baseURL}/w/${ws.id}/tasks/${promoted.task.id}`);

  const deliverables = page.getByRole("region", { name: "成果" });
  const reportBtn = deliverables.getByRole("button", { name: /UI 媒体验收报告/ });
  await expect(reportBtn).toBeVisible({ timeout: 15000 });
  await expect(deliverables.locator("img")).toHaveCount(0);
  await expect(deliverables.locator("video")).toHaveCount(0);
  await expect(deliverables.locator("ul")).toHaveCount(0);
  await expect(deliverables.getByText("home.png")).toHaveCount(0);
  await expect(deliverables.getByText("demo.mp4")).toHaveCount(0);
  await expect(deliverables.getByText("extra.png")).toHaveCount(0);
  await expect(deliverables.getByText("notes.txt")).toHaveCount(0);

  await reportBtn.click();
  const reader = page.getByTestId("artifact-detail");
  await expect(reader).toBeVisible();
  await expect
    .poll(async () =>
      reader.evaluate((el) => {
        const imgs = [...el.querySelectorAll("img")];
        const vids = [...el.querySelectorAll("video")];
        return (
          imgs.length === 2 &&
          imgs.every((i) => i.complete && i.naturalWidth > 0) &&
          vids.length === 1 &&
          vids.every((v) => v.readyState >= 1 && v.videoWidth > 0)
        );
      }),
    )
    .toBe(true);
  await expect(reader.getByRole("link", { name: /下载 notes\.txt/ })).toBeVisible();
  await expect(reader.getByRole("link", { name: /下载 home\.png/ })).toHaveCount(0);
  await expect(reader.getByRole("link", { name: /下载 demo\.mp4/ })).toHaveCount(0);
  await expect(reader.getByTestId("artifact-media-gallery").locator("img")).toHaveCount(1);

  await reader.locator("img").first().click();
  const lightbox = page.getByTestId("media-lightbox");
  await expect(lightbox).toBeVisible();
  await expect(lightbox.locator("h2")).toHaveCount(0);
  await expect(page.locator("dialog[open]")).toHaveCount(2);
  await lightbox.locator("img").click();
  await expect(lightbox).toHaveCount(0);
  await expect(reader).toBeVisible();

  await reader.getByRole("button", { name: /放大播放视频|Expand video/ }).first().click();
  await expect(lightbox).toBeVisible();
  const lbVideo = lightbox.locator("video");
  await expect
    .poll(async () =>
      lbVideo.evaluate((v: HTMLVideoElement) => v.readyState >= 1 && v.videoWidth > 0),
    )
    .toBe(true);
  await lbVideo.click({ position: { x: 12, y: 12 } });
  await expect(lightbox).toBeVisible();
  await page.mouse.click(16, 300);
  await expect(lightbox).toHaveCount(0);
  await expect(reader).toBeVisible();
});
