import type { Locator, Page } from "@playwright/test";

export async function openSettings(page: Page): Promise<Locator> {
  await page.getByRole("tab", { name: "洞察", exact: true }).click();
  await page.getByRole("tab", { name: "设置", exact: true }).click();
  const region = page.getByRole("region", { name: "设置" });
  await region.waitFor();
  return region;
}

export async function closeSettings(
  page: Page,
  target: "总览" | "会话" | "任务" | "研发室" = "总览",
) {
  await page.getByRole("tab", { name: target, exact: true }).click();
}

export async function openEditWorkspace(page: Page, workspaceName?: string) {
  const homeEdit = page.getByRole("button", { name: "编辑项目", exact: true });
  if (await homeEdit.isVisible()) {
    await homeEdit.click();
    return;
  }
  await page.getByRole("tab", { name: "会话", exact: true }).click();
  const btn = workspaceName
    ? page.getByRole("button", { name: `${workspaceName} 工作空间操作` })
    : page.locator('[data-testid^="ws-menu-btn-"]').first();
  await btn.click();
  await page.getByRole("menuitem", { name: "编辑工作空间" }).click();
}

export async function openHomeWorkspaceMenu(page: Page) {
  await page.getByRole("tab", { name: "总览", exact: true }).click();
  await page.getByRole("button", { name: "选择工作空间" }).click();
  return page.getByTestId("workspace-menu-popover");
}
