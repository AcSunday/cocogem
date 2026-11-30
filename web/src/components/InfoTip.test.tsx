import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { InfoTip } from "./InfoTip";

afterEach(() => {
  cleanup();
});

it("reveals detailed help on hover and click and dismisses on Escape", async () => {
  const user = userEvent.setup();
  render(<InfoTip label="查看详情" content="这是一段折叠在问号里的详细说明。" />);

  const trigger = screen.getByRole("button", { name: "查看详情" });
  expect(screen.queryByRole("tooltip")).not.toBeInTheDocument();

  await user.hover(trigger);
  expect(screen.getByRole("tooltip")).toHaveTextContent(
    "这是一段折叠在问号里的详细说明。",
  );

  await user.click(trigger);
  expect(screen.getByRole("tooltip")).toBeVisible();

  await user.keyboard("{Escape}");
  expect(screen.queryByRole("tooltip")).not.toBeInTheDocument();
});
