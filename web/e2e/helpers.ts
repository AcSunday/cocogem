import type { Locator, Page } from "@playwright/test";

// Read physical sizes only after the deck and its finite entry effects settle.
export async function waitForEntry(target: Locator) {
  await target.evaluate(async (node) => {
    const animations: Animation[] = [];
    for (let el: Element | null = node; el; el = el.parentElement) {
      animations.push(
        ...el
          .getAnimations()
          .filter(
            (animation) =>
              animation.effect?.getTiming().iterations !== Infinity,
          ),
      );
    }
    await Promise.allSettled(animations.map((animation) => animation.finished));
  });
}

export async function openSettings(page: Page): Promise<Locator> {
  await page.getByRole("tab", { name: "洞察", exact: true }).click();
  await page.getByRole("tab", { name: "设置", exact: true }).click();
  const region = page.getByRole("region", { name: "设置" });
  await region.waitFor();
  const back = region.getByRole("button", { name: "返回设置", exact: true });
  if (await back.isVisible()) await back.click();
  await region.getByRole("navigation", { name: "设置快捷入口" }).waitFor();
  return region;
}

export async function closeSettings(
  page: Page,
  target: "总览" | "会话" | "任务" | "研发室" = "总览",
) {
  await page.getByRole("tab", { name: target, exact: true }).click();
}

export async function openWorkspaceMembers(page: Page, workspaceID: string) {
  await page.getByTestId("ws-menu-btn-" + workspaceID).click();
  await page.getByRole("menuitem", { name: "管理成员" }).click();
}

export async function openEditWorkspace(page: Page, workspaceName?: string) {
  const switcher = page.getByRole("button", {
    name: "选择工作空间",
    exact: true,
  });
  if (!workspaceName && (await switcher.isVisible())) {
    await switcher.click();
    await page.getByRole("menuitem", { name: "编辑项目", exact: true }).click();
    return;
  }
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
