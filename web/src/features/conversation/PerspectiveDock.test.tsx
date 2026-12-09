import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { Agent } from "../../api/client";
import { GOD_PERSPECTIVE } from "../../lib/visibility";
import { PerspectiveDock } from "./PerspectiveDock";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const members: Agent[] = [
  {
    id: "cat-a",
    workspace_id: "ws",
    display_name: "布偶猫",
    handle: "ragdoll",
    aliases: [],
    role_description: "",
    executor: "claude",
    model: "default",
    disabled: false,
    revision: 1,
  },
  {
    id: "referee",
    workspace_id: "ws",
    display_name: "裁判",
    handle: "referee",
    aliases: [],
    role_description: "",
    executor: "claude",
    model: "default",
    disabled: false,
    revision: 1,
  },
];

function stubHoverCapability(fineHover: boolean) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query.includes("hover: hover") ? fineHover : false,
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }));
}

it("opens on hover for fine-pointer desktops, fires scroll actions, and dismisses cleanly on mouseleave or Escape", async () => {
  stubHoverCapability(true);
  const onChange = vi.fn();
  const onScrollTop = vi.fn();
  const onScrollBottom = vi.fn();

  render(
    <PerspectiveDock
      perspective={GOD_PERSPECTIVE}
      members={members}
      hiddenCount={0}
      onChange={onChange}
      onScrollTop={onScrollTop}
      onScrollBottom={onScrollBottom}
    />,
  );

  expect(screen.queryByRole("dialog", { name: "视角与定位菜单" })).not.toBeInTheDocument();

  const dock = screen.getByTestId("perspective-dock").parentElement!;
  fireEvent.mouseEnter(dock);
  expect(screen.getByRole("dialog", { name: "视角与定位菜单" })).toBeVisible();

  fireEvent.click(screen.getByRole("button", { name: "回到顶部" }));
  expect(onScrollTop).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole("dialog", { name: "视角与定位菜单" })).not.toBeInTheDocument();

  fireEvent.mouseEnter(dock);
  fireEvent.click(screen.getByRole("button", { name: "回到底部" }));
  expect(onScrollBottom).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole("dialog", { name: "视角与定位菜单" })).not.toBeInTheDocument();

  fireEvent.mouseEnter(dock);
  fireEvent.keyDown(document, { key: "Escape" });
  expect(screen.queryByRole("dialog", { name: "视角与定位菜单" })).not.toBeInTheDocument();
});

it("ignores synthetic mouseenter on touch devices, toggles strictly on tap, and closes after selecting a perspective", async () => {
  stubHoverCapability(false);
  const user = userEvent.setup();
  const onChange = vi.fn();

  render(
    <PerspectiveDock
      perspective={GOD_PERSPECTIVE}
      members={members}
      hiddenCount={0}
      onChange={onChange}
      onScrollTop={vi.fn()}
      onScrollBottom={vi.fn()}
    />,
  );

  const dock = screen.getByTestId("perspective-dock").parentElement!;
  fireEvent.mouseEnter(dock);
  expect(screen.queryByRole("dialog", { name: "视角与定位菜单" })).not.toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "切换查看视角或跳转位置" }));
  expect(screen.getByRole("dialog", { name: "视角与定位菜单" })).toBeVisible();

  await user.click(screen.getByRole("radio", { name: "布偶猫 视角" }));
  expect(onChange).toHaveBeenCalledWith({ kind: "member", memberId: "cat-a" });
  expect(screen.queryByRole("dialog", { name: "视角与定位菜单" })).not.toBeInTheDocument();
});

it("auto-collapses immediately when suppressOpen activates (modal or mobile drawer open)", async () => {
  stubHoverCapability(false);
  const user = userEvent.setup();
  const props = {
    perspective: { kind: "member" as const, memberId: "cat-a" },
    members,
    hiddenCount: 3,
    onChange: vi.fn(),
    onScrollTop: vi.fn(),
    onScrollBottom: vi.fn(),
  };

  const { rerender } = render(<PerspectiveDock {...props} suppressOpen={false} />);
  await user.click(screen.getByRole("button", { name: "切换查看视角或跳转位置" }));
  expect(screen.getByRole("dialog", { name: "视角与定位菜单" })).toBeVisible();
  expect(screen.getByTestId("perspective-hidden-count")).toHaveTextContent("已隐藏 3 条");

  rerender(<PerspectiveDock {...props} suppressOpen={true} />);
  expect(screen.queryByRole("dialog", { name: "视角与定位菜单" })).not.toBeInTheDocument();
});
