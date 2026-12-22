import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { LearningPage } from "./LearningPage";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("lists pending reflection drafts, verifies and promotes inferred drafts, and shows reflection jobs", async () => {
  let promoted = false;
  let draftRejected = false;
  let createdBody = "";
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.includes("/memories?") && (!init?.method || init.method === "GET")) {
      return Response.json({
        items: draftRejected
          ? []
          : [
              {
                id: "mem-1",
                revision: 1,
                generation: 1,
                workspace_id: "ws-1",
                scope: "workspace",
                kind: "preference",
                topic: "导出 CSV 使用 UTF-8 BOM",
                body: "避免 Excel 中文乱码",
                applies_when: "导出 CSV 文件前",
                hints: ["csv", "bom"],
                status: "proposed",
                evidence_grade: "inference",
                digest: "sha256:d1",
                created_at: "2026-12-21T08:00:00Z",
                author_id: "reflection:j1",
              },
            ],
        affected_threads: 0,
        affected_runs: 0,
        partial: false,
      });
    }
    if (url.endsWith("/workspaces/ws-1/memories") && init?.method === "POST") {
      const payload = JSON.parse(String(init.body));
      createdBody = payload.body;
      return Response.json({
        id: "mem-2",
        status: "proposed",
        generation: 1,
        revision: 1,
        evidence_grade: "observation",
        digest: "sha256:d2",
      });
    }
    if (url.includes("/memories/mem-2/decisions") && init?.method === "POST") {
      const payload = JSON.parse(String(init.body));
      expect(payload.action).toBe("approve");
      promoted = true;
      return Response.json({ id: "mem-2", status: "active", generation: 2, revision: 1 });
    }
    if (url.includes("/memories/mem-1/decisions") && init?.method === "POST") {
      const payload = JSON.parse(String(init.body));
      expect(payload.action).toBe("reject");
      draftRejected = true;
      return Response.json({ id: "mem-1", status: "rejected", generation: 2, revision: 1 });
    }
    if (url.includes("/reflections")) {
      return Response.json({
        items: [
          {
            id: "job-1",
            workspace_id: "ws-1",
            trigger_type: "user_correction",
            dedupe_key: "k1",
            status: "succeeded",
            attempts: 1,
            memory_id: "mem-1",
            created_at: "2026-12-21T08:00:00Z",
            updated_at: "2026-12-21T08:00:01Z",
            payload: { workspace_id: "ws-1", summary: "导出 CSV 使用 UTF-8 BOM" },
          },
        ],
      });
    }
    return Response.json({});
  });
  vi.stubGlobal("fetch", fetchMock);

  render(
    <LearningPage
      workspaceID="ws-1"
      members={[{ id: "a1", display_name: "布偶猫" }]}
      onOpenSettings={vi.fn()}
    />,
  );
  expect(await screen.findByText("避免 Excel 中文乱码")).toBeVisible();
  expect(screen.getByText("用户纠正")).toBeVisible();
  expect(screen.getByText(/推断草稿需人工核实/)).toBeVisible();
  await userEvent.click(screen.getByRole("button", { name: "核实并批准" }));
  await userEvent.click(screen.getByRole("button", { name: "确认写入并批准" }));
  expect(await screen.findByText(/暂无待审核的反思草稿/)).toBeVisible();
  expect(createdBody).toBe("避免 Excel 中文乱码");
  expect(promoted).toBe(true);
  expect(draftRejected).toBe(true);
});

it("creates suites, displays regression batches, and compares two batches", async () => {
  const batches = [
    {
      id: "b2",
      workspace_id: "ws-1",
      suite_id: "s1",
      suite_digest: "sha256:sd1",
      generation: 3,
      state: "succeeded",
      profile_id: "a1",
      executor: "claude",
      model: "default",
      label: "candidate",
      passed: 1,
      failed: 0,
      total: 1,
      total_tokens: 180,
      total_wall_ms: 45,
      total_rework: 0,
      assignments: [
        {
          case_id: "c1",
          case_title: "BOM Check",
          status: "passed",
          attempts: 1,
          rework_count: 0,
          input_tokens: 120,
          output_tokens: 60,
          total_tokens: 180,
          wall_ms: 45,
          grading_ms: 2,
          output_preview: "EVAL_PASS_UTF8_BOM",
        },
      ],
      created_at: "2026-12-21T08:05:00Z",
      updated_at: "2026-12-21T08:05:01Z",
    },
    {
      id: "b1",
      workspace_id: "ws-1",
      suite_id: "s1",
      suite_digest: "sha256:sd1",
      generation: 3,
      state: "failed",
      profile_id: "a1",
      executor: "claude",
      model: "default",
      label: "baseline",
      passed: 0,
      failed: 1,
      total: 1,
      total_tokens: 320,
      total_wall_ms: 60,
      total_rework: 1,
      assignments: [
        {
          case_id: "c1",
          case_title: "BOM Check",
          status: "failed",
          reason: "missing_required_substring",
          attempts: 2,
          rework_count: 1,
          input_tokens: 260,
          output_tokens: 60,
          total_tokens: 320,
          wall_ms: 60,
          grading_ms: 2,
        },
      ],
      created_at: "2026-12-21T08:00:00Z",
      updated_at: "2026-12-21T08:00:01Z",
    },
  ];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (url.includes("/eval/suites")) {
        return Response.json({
          items: [
            {
              id: "s1",
              workspace_id: "ws-1",
              name: "Export Suite",
              version: 2,
              digest: "sha256:sd1",
              cases: [
                {
                  id: "c1",
                  title: "BOM Check",
                  goal: "export",
                  grader: { kind: "artifact_match", required_substrings: ["EVAL_PASS"] },
                },
              ],
              created_at: "2026-12-21T08:00:00Z",
              updated_at: "2026-12-21T08:00:00Z",
            },
          ],
        });
      }
      if (url.includes("/eval/batches")) {
        return Response.json({ items: batches });
      }
      if (url.includes("/eval/compare")) {
        return Response.json({
          workspace_id: "ws-1",
          suite_id: "s1",
          suite_digest: "sha256:sd1",
          baseline_id: "b1",
          candidate_id: "b2",
          delta_passed: 1,
          delta_failed: -1,
          delta_tokens: -140,
          delta_wall_ms: -15,
          delta_rework: -1,
          improvements: 1,
          regressions: 0,
          per_case: [
            {
              case_id: "c1",
              case_title: "BOM Check",
              baseline_status: "failed",
              candidate_status: "passed",
              verdict: "improved",
              delta_tokens: -140,
              delta_wall_ms: -15,
              delta_rework: -1,
            },
          ],
        });
      }
      return Response.json({ items: [] });
    }),
  );

  render(
    <LearningPage
      workspaceID="ws-1"
      members={[{ id: "a1", display_name: "布偶猫" }]}
      onOpenSettings={vi.fn()}
    />,
  );
  await userEvent.click(screen.getByRole("tab", { name: "回归测试" }));
  expect(await screen.findByText("candidate")).toBeVisible();
  await userEvent.click(screen.getByRole("button", { name: "对比两批结果" }));
  const compareRegion = await screen.findByRole("region", { name: "批次对比" });
  expect(within(compareRegion).getByText("改进")).toBeVisible();
  expect(within(compareRegion).getAllByText("-140")).toHaveLength(2);
});
