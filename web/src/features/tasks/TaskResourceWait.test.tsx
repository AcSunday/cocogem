import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { ProjectTaskView } from "../../api/client";
import { TaskResourceWait } from "./TaskResourceWait";

afterEach(() => {
  cleanup();
  localStorage.clear();
});

const baseWait: NonNullable<ProjectTaskView["task"]["resource_wait"]> = {
  run_id: "run-1",
  pending_step_ref: "step-1",
  agent_id: "agent-a",
  prior_attempt_ref: "attempt-1",
  observed_at: "2026-12-21T08:00:00Z",
  reason: "quota_exhausted",
  resume_condition: "原订阅额度恢复后重试",
  budget_ref: "budget-1",
  input_digest: "sha256:abc",
  evidence_refs: [],
  source: "adapter",
  provider: "claude",
  remaining: 0,
  reset_at: "2026-12-21T10:00:00Z",
  extra_paid_limit_usd: 0,
  retry_allowed: true,
  replacement_agent_ids: [],
};

const member = (id: string) =>
  ({ "agent-a": "布偶猫", "agent-b": "橘猫" })[id] ?? id;

it("hides retry and shows uncertain-effect guidance when retry_allowed is false", () => {
  const retry = vi.fn();
  render(
    <TaskResourceWait
      wait={{
        ...baseWait,
        retry_allowed: false,
        resume_condition: "上次调用可能已产生效果，需先核对，不能重复执行",
      }}
      member={member}
      busy={false}
      retry={retry}
    />,
  );
  expect(
    screen.getByText("上次调用可能已产生效果，需先核对，不能重复执行"),
  ).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "恢复后重试原步骤" }),
  ).toBeNull();
  expect(screen.queryByRole("combobox", { name: "改派给" })).toBeNull();
});

it("retries the original member when retry_allowed is true without replacements", async () => {
  const retry = vi.fn();
  render(
    <TaskResourceWait wait={baseWait} member={member} busy={false} retry={retry} />,
  );
  expect(screen.getByText(/剩余额度 0/)).toBeVisible();
  expect(screen.queryByRole("combobox", { name: "改派给" })).toBeNull();
  await userEvent.click(
    screen.getByRole("button", { name: "恢复后重试原步骤" }),
  );
  expect(retry).toHaveBeenCalledTimes(1);
  expect(retry).toHaveBeenCalledWith();
});

it("calls retry with the selected replacement member id", async () => {
  const retry = vi.fn();
  render(
    <TaskResourceWait
      wait={{ ...baseWait, replacement_agent_ids: ["agent-b"] }}
      member={member}
      busy={false}
      retry={retry}
    />,
  );
  const confirm = screen.getByRole("button", { name: "确认改派此步骤" });
  expect(confirm).toBeDisabled();
  await userEvent.click(screen.getByRole("combobox", { name: "改派给" }));
  await userEvent.click(screen.getByRole("option", { name: "橘猫" }));
  expect(confirm).toBeEnabled();
  await userEvent.click(confirm);
  expect(retry).toHaveBeenCalledTimes(1);
  expect(retry).toHaveBeenCalledWith("agent-b");
});
