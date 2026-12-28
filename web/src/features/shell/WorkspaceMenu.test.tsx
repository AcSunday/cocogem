import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { Workspace } from "../../api/client";
import { WorkspaceMenu } from "./WorkspaceMenu";

afterEach(cleanup);

const workspaces: Workspace[] = [
  {
    id: "w1",
    name: "Cocogem Core",
    description: "",
    root: "/repo/cocogem",
    skill_ids: null,
    revision: 1,
    created_at: "",
  },
  {
    id: "w2",
    name: "Docs Site",
    description: "",
    root: "/repo/docs",
    skill_ids: null,
    revision: 1,
    created_at: "",
  },
];

it("renders workspace popover in document.body portal and selects or creates workspaces", async () => {
  const user = userEvent.setup();
  const onSelect = vi.fn();
  const onCreate = vi.fn(),
    quick = vi.fn();
  render(
    <div style={{ overflow: "hidden", transform: "translateZ(0)" }}>
      <WorkspaceMenu
        workspaces={workspaces}
        activeWorkspace={workspaces[0]}
        onSelect={onSelect}
        onCreate={onCreate}
        onQuickCreate={quick}
        onEdit={vi.fn()}
      />
    </div>,
  );
  await user.click(screen.getByRole("button", { name: "选择工作空间" }));
  const popover = screen.getByTestId("workspace-menu-popover");
  expect(popover.parentElement).toBe(document.body);
  const selectedItem = screen.getByRole("menuitem", { name: /Cocogem Core/ });
  expect(selectedItem.querySelectorAll("svg")).toHaveLength(0);

  await user.click(screen.getByRole("menuitem", { name: /Docs Site/ }));
  expect(onSelect).toHaveBeenCalledWith("w2");

  await user.click(screen.getByRole("button", { name: "选择工作空间" }));
  await user.click(screen.getByTestId("home-new-workspace-btn"));
  await user.type(screen.getByLabelText("工作空间名称"), " App ");
  await user.type(screen.getByLabelText("仓库或目录标签"), "docs");
  await user.click(screen.getByRole("button", { name: "创建" }));
  expect(quick).toHaveBeenCalledWith("App", "docs");
  expect(onCreate).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "选择工作空间" }));
  await user.click(screen.getByTestId("home-new-workspace-btn"));
  await user.click(screen.getByRole("button", { name: "绑定目录" }));
  expect(onCreate).toHaveBeenCalledTimes(1);
});
