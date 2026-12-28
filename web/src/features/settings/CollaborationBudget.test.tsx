import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { Settings } from "../../api/client";
import { CollaborationBudget } from "./CollaborationBudget";

afterEach(cleanup);

const settings = {
  revision: 4,
  default_coordinator_id: "",
  retention_days: 7,
  collaboration_budget: {
    policy_version: 2,
    rework_rounds: 5,
    max_handoffs: 50,
    auto_continuations: 20,
    parallel_branches: 4,
    writer_branches: 2,
    fix_rounds: 3,
    no_progress_failures: 2,
  },
  execution_mode: "workspace_autonomous",
  permission_epoch: 9,
  skill_ids: null,
} satisfies Settings;

it("saves 7-field collaboration budget with unlimited toggles and v2 policy_version", async () => {
  const save = vi.fn(async () => {});
  const user = userEvent.setup();
  render(<CollaborationBudget settings={settings} save={save} />);

  // Toggle rework_rounds to unlimited (0) and restore defaults check.
  const reworkToggle = screen.getByLabelText("评审打回返工轮数不限制");
  await user.click(reworkToggle);
  expect(screen.getByLabelText("评审打回返工轮数（轮）")).toBeDisabled();

  const handoffToggle = screen.getByLabelText("单轮协作交接总数不限制");
  await user.click(handoffToggle);
  await user.click(screen.getByRole("button", { name: "保存协作预算" }));

  expect(save).toHaveBeenCalledWith({
    policy_version: 2,
    rework_rounds: 0,
    max_handoffs: 0,
    auto_continuations: 20,
    parallel_branches: 4,
    writer_branches: 2,
    fix_rounds: 3,
    no_progress_failures: 2,
  });

  // Restore recommended defaults resets all 7 fields to new defaults.
  await user.click(screen.getByRole("button", { name: "恢复推荐默认值" }));
  await user.click(screen.getByRole("button", { name: "保存协作预算" }));
  expect(save).toHaveBeenLastCalledWith({
    policy_version: 2,
    rework_rounds: 2,
    max_handoffs: 80,
    auto_continuations: 150,
    parallel_branches: 8,
    writer_branches: 4,
    fix_rounds: 8,
    no_progress_failures: 4,
  });
});

it("accepts an exact value above the slider range and validates combined limits", async () => {
  const save = vi.fn(async () => {});
  const user = userEvent.setup();
  render(<CollaborationBudget settings={settings} save={save} />);
  const fields = screen.getAllByRole("spinbutton");
  expect(fields).toHaveLength(7);
  const submit = screen.getByRole("button", { name: "保存协作预算" });
  await user.clear(fields[2]);
  expect(submit).toBeDisabled();
  await user.type(fields[2], "1250");
  await user.clear(fields[4]);
  await user.type(fields[4], "5");
  expect(submit).toBeDisabled();
  await user.clear(fields[3]);
  await user.type(fields[3], "8");
  await user.click(submit);
  expect(save).toHaveBeenCalledWith({
    ...settings.collaboration_budget,
    auto_continuations: 1250,
    parallel_branches: 8,
    writer_branches: 5,
  });
});
