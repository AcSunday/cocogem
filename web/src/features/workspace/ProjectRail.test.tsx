import { render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import type { Thread } from "../../api/client";
import { ProjectRail } from "./ProjectRail";

it("counts only distinct tasks awaiting a decision in the workspace", () => {
  const threads = [
    { task_id: "a", pending_permissions: 3 },
    { task_id: "a", open_questions: 1 },
    { task_id: "b", open_questions: 1 },
    { task_id: "c" },
    { pending_permissions: 2 },
  ] as Thread[];
  const props = {
    onHome: vi.fn(),
    onTasks: vi.fn(),
    onUsage: vi.fn(),
    onStudio: vi.fn(),
    onSettings: vi.fn(),
  };
  const { rerender } = render(
    <ProjectRail {...props} active="home" threads={threads} />,
  );
  const tasks = screen.getByRole("button", { name: "任务清单" });
  expect(tasks).toHaveTextContent("2");
  rerender(<ProjectRail {...props} active="tasks" threads={[]} />);
  expect(tasks).not.toHaveTextContent("2");
});
