import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { BudgetSliders } from "./BudgetSliders";
import { defaultBudgetPolicy } from "./useGlobalSettings";

afterEach(cleanup);

it("previews a drag and commits once against the snapshot at the start of the edit", async () => {
  const save = vi.fn(async () => {});
  const replaced = vi.fn(async () => {});
  const { rerender } = render(
    <BudgetSliders policy={defaultBudgetPolicy} onSave={save} />,
  );
  const slider = screen.getByRole("slider", { name: "默认单轮交接" });
  fireEvent.change(slider, { target: { value: "98" } });
  expect(save).not.toHaveBeenCalled();
  rerender(
    <BudgetSliders
      policy={{ ...defaultBudgetPolicy, rework_rounds: 8 }}
      onSave={replaced}
    />,
  );
  fireEvent.change(slider, { target: { value: "100" } });
  fireEvent.pointerUp(slider);
  fireEvent.blur(slider);
  expect(save).toHaveBeenCalledTimes(1);
  expect(save).toHaveBeenCalledWith(
    expect.objectContaining({ ...defaultBudgetPolicy, max_handoffs: 100 }),
  );
  expect(replaced).not.toHaveBeenCalled();
  await waitFor(() => expect(slider).toBeEnabled());
});

it("cancels a drag, rejects inconsistent limits and rolls back on a failed write", async () => {
  const save = vi.fn(async () => {
    throw new Error("版本已变化");
  });
  render(<BudgetSliders policy={defaultBudgetPolicy} onSave={save} />);
  const slider = screen.getByRole("slider", { name: "默认写分支" });
  fireEvent.change(slider, { target: { value: "6" } });
  fireEvent.pointerCancel(slider);
  expect(slider).toHaveValue("4");
  fireEvent.change(slider, { target: { value: "9" } });
  fireEvent.keyUp(slider, { key: "ArrowRight" });
  expect(screen.getByRole("alert")).toHaveTextContent(
    "写分支数不能超过并行分支数",
  );
  expect(save).not.toHaveBeenCalled();
  fireEvent.change(slider, { target: { value: "5" } });
  fireEvent.keyUp(slider, { key: "ArrowRight" });
  expect(await screen.findByRole("alert")).toHaveTextContent("版本已变化");
  expect(slider).toHaveValue("4");
  expect(save).toHaveBeenCalledTimes(1);
});
