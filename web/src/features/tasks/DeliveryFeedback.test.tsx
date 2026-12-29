import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { CompletionRecord } from "../../api/client";
import { DeliveryFeedback } from "./DeliveryFeedback";

const record: CompletionRecord = {
  id: "accept-1",
  task_id: "goal",
  task_revision: 1,
  evaluation_generation: 1,
  input_snapshot_digest: "digest",
  subject_digest: "final",
  candidate_refs: ["report"],
  results: [],
  judge_member_id: "host",
  evidence_producer: "host_observed",
  validity: "current",
  unresolved: [],
  created_at: "2026-11-12T00:00:00Z",
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

it("asks for no feedback on partial work and checks only the selected receipt", async () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValue(Response.json(record));
  const refresh = vi.fn().mockResolvedValue(undefined);
  const { rerender } = render(
    <DeliveryFeedback
      record={{ ...record, auto_delivery: { pending: true } }}
      refresh={refresh}
    />,
  );
  expect(screen.queryByText(/交付后反馈/)).not.toBeInTheDocument();
  rerender(<DeliveryFeedback record={record} refresh={refresh} />);
  expect(screen.getByText("发现遗漏")).not.toBeVisible();
  fireEvent.click(screen.getByText(/交付后反馈/));
  fireEvent.click(screen.getByRole("button", { name: "发现遗漏" }));
  fireEvent.change(screen.getByRole("textbox"), {
    target: { value: "缺少证据来源" },
  });
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "记录遗漏" }));
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  const [url, init] = fetch.mock.calls[0]!;
  expect(url).toBe("/api/v1/tasks/goal/delivery-feedback");
  expect(JSON.parse(String(init?.body))).toEqual({
    completion_id: "accept-1",
    expected_version: 0,
    outcome: "missed",
    note: "缺少证据来源",
  });
});
