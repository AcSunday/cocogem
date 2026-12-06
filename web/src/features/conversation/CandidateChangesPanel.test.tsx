import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { CandidateView } from "../../api/client";
import { CandidateChangesPanel } from "./CandidateChangesPanel";

afterEach(cleanup);

function candidate(overrides: Partial<CandidateView> = {}): CandidateView {
  const execution = {
    id: "execution-one",
    workspace_id: "ws",
    thread_id: "thread",
    kind: "git_worktree",
    path: "/data/worktrees/thread-run",
    canonical_root: "/projects/cocogem",
    base_revision: "abc123",
    tree_digest: "tree-digest",
    owner_member_id: "member",
    lease_owner: "server",
    lease_epoch: 1,
    lease_expires_at: "2026-11-16T10:00:00Z",
    status: "completed",
    observation_completeness: "candidate_tree_only",
    created_at: "2026-11-16T09:00:00Z",
    updated_at: "2026-11-16T09:30:00Z",
  };
  return {
    execution: { ...execution, ...overrides.execution },
    verification: {
      state: "verified",
      changed_paths: [
        "web/src/components/ContextPanel.tsx",
        "web/src/lib/candidateDiff.ts",
        "web/src/old.ts",
      ],
      diff_source_ids: ["diff-1"],
      test_source_ids: ["test-1"],
      tree_digest: "tree-digest",
      ...overrides.verification,
    },
  };
}

const sampleDiff = [
  "diff --git a/web/src/components/ContextPanel.tsx b/web/src/components/ContextPanel.tsx",
  "index 1111111..2222222 100644",
  "--- a/web/src/components/ContextPanel.tsx",
  "+++ b/web/src/components/ContextPanel.tsx",
  "@@ -26,2 +26,3 @@",
  " const cx = scoped(base);",
  "-export type PanelTab = 'sources' | 'artifacts';",
  "+export type PanelTab = 'changes' | 'sources' | 'artifacts';",
  "+export const HAS_CHANGES = true;",
  "diff --git a/web/src/lib/candidateDiff.ts b/web/src/lib/candidateDiff.ts",
  "new file mode 100644",
  "--- /dev/null",
  "+++ b/web/src/lib/candidateDiff.ts",
  "@@ -0,0 +1,2 @@",
  "+export function parse() {}",
  "+export const ok = true;",
  "diff --git a/web/src/old.ts b/web/src/old.ts",
  "deleted file mode 100644",
  "--- a/web/src/old.ts",
  "+++ /dev/null",
  "@@ -1,1 +0,0 @@",
  "-export const legacy = true;",
].join("\n");

it("lists changed files with status, +/- stats, inline single-file diff, and file viewer actions", async () => {
  const onDiff = vi.fn().mockResolvedValue(sampleDiff);
  const onOpenFile = vi.fn();
  const user = userEvent.setup();

  render(
    <CandidateChangesPanel
      items={[candidate()]}
      onApply={vi.fn()}
      onDiscard={vi.fn()}
      onDiff={onDiff}
      onOpenFile={onOpenFile}
    />,
  );

  expect(screen.getByText("已验证")).toBeVisible();
  expect(screen.getByText("cocogem")).toBeVisible();

  await waitFor(() => expect(onDiff).toHaveBeenCalledTimes(1));

  // Total stats across all 3 files: +4 -2
  expect(screen.getByLabelText("新增 4 行，删除 2 行")).toBeVisible();

  const fileList = screen.getByRole("list", { name: "变更文件列表" });
  const rows = within(fileList).getAllByRole("listitem");
  expect(rows).toHaveLength(3);

  // Modified file row shows M badge, filename, dir, +2 -1
  expect(within(rows[0]).getByText("M")).toBeVisible();
  expect(within(rows[0]).getByText("ContextPanel.tsx")).toBeVisible();
  expect(within(rows[0]).getByText("web/src/components")).toBeVisible();
  expect(within(rows[0]).getByText("+2")).toBeVisible();
  expect(within(rows[0]).getByText("-1")).toBeVisible();

  // Added file row shows A badge
  expect(within(rows[1]).getByText("A")).toBeVisible();
  expect(within(rows[1]).getByText("candidateDiff.ts")).toBeVisible();

  // Deleted file row shows D badge and omits "查看完整文件"
  expect(within(rows[2]).getByText("D")).toBeVisible();
  expect(
    within(rows[2]).queryByRole("button", { name: /查看完整文件/ }),
  ).toBeNull();

  // Click first file to expand isolated single-file diff
  await user.click(
    within(rows[0]).getByRole("button", { expanded: false }),
  );
  const inlineDiff = screen.getByTestId(
    "changes-file-diff-web/src/components/ContextPanel.tsx",
  );
  expect(inlineDiff).toHaveTextContent("export const HAS_CHANGES = true;");
  expect(inlineDiff).not.toHaveTextContent("export function parse()");

  // Quick actions open FileViewerModal on the right tab
  await user.click(
    within(rows[0]).getByRole("button", {
      name: "查看完整文件 web/src/components/ContextPanel.tsx",
    }),
  );
  expect(onOpenFile).toHaveBeenCalledWith({
    path: "web/src/components/ContextPanel.tsx",
    tab: "file",
  });

  await user.click(
    within(rows[0]).getByRole("button", {
      name: "弹窗查看 Diff web/src/components/ContextPanel.tsx",
    }),
  );
  expect(onOpenFile).toHaveBeenCalledWith({
    path: "web/src/components/ContextPanel.tsx",
    tab: "diff",
  });
});

it("applies and discards only after explicit confirmation and preserves conflict errors for retry", async () => {
  const onApply = vi
    .fn()
    .mockRejectedValueOnce(new Error("项目目录中的相关文件已被外部修改"))
    .mockResolvedValueOnce(undefined);
  const onDiscard = vi.fn().mockResolvedValue(undefined);
  const user = userEvent.setup();

  render(
    <CandidateChangesPanel
      items={[
        candidate({
          verification: {
            state: "unverified_mutation",
            changed_paths: ["main.go"],
            reason: "no passing test captured after the last write",
            hygiene_hints: ["检测到 3 处新增兜底分支"],
          },
        }),
      ]}
      onApply={onApply}
      onDiscard={onDiscard}
    />,
  );

  expect(screen.getByText("未验证变更")).toBeVisible();
  expect(screen.getByText(/no passing test captured/)).toBeVisible();
  expect(screen.getByRole("status")).toHaveTextContent(
    "检测到 3 处新增兜底分支",
  );

  // Two-step Apply with conflict then retry
  await user.click(screen.getByRole("button", { name: "应用到项目目录" }));
  expect(screen.getByText(/将把这些文件写入项目目录/)).toBeVisible();
  expect(onApply).not.toHaveBeenCalled();

  await user.click(screen.getByRole("button", { name: "确认应用" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "项目目录中的相关文件已被外部修改",
  );
  expect(screen.getByRole("button", { name: "确认应用" })).toBeEnabled();

  await user.click(screen.getByRole("button", { name: "确认应用" }));
  expect(onApply).toHaveBeenCalledTimes(2);

  // Two-step Discard
  await user.click(screen.getByRole("button", { name: "丢弃变更" }));
  expect(screen.getByText(/项目目录保持不变/)).toBeVisible();
  await user.click(screen.getByRole("button", { name: "确认丢弃" }));
  expect(onDiscard).toHaveBeenCalledTimes(1);
});

it("locks actions during active runs, supports exporting local branch, and disables Apply when unchanged", async () => {
  const onExportBranch = vi.fn().mockResolvedValue("cocogem/cand-exec1234");
  const user = userEvent.setup();

  const { rerender } = render(
    <CandidateChangesPanel
      items={[candidate()]}
      locked
      onApply={vi.fn()}
      onDiscard={vi.fn()}
      onExportBranch={onExportBranch}
    />,
  );

  expect(screen.getByText(/本轮协作结束后可应用或丢弃/)).toBeVisible();
  expect(
    screen.getByRole("button", { name: "应用到项目目录" }),
  ).toBeDisabled();
  expect(screen.getByRole("button", { name: "丢弃变更" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "导出本地分支" })).toBeDisabled();

  rerender(
    <CandidateChangesPanel
      items={[candidate()]}
      locked={false}
      onApply={vi.fn()}
      onDiscard={vi.fn()}
      onExportBranch={onExportBranch}
    />,
  );

  await user.click(screen.getByRole("button", { name: "导出本地分支" }));
  expect(await screen.findByText("cocogem/cand-exec1234")).toBeVisible();
  expect(
    screen.getByText("git merge cocogem/cand-exec1234"),
  ).toBeVisible();

  rerender(
    <CandidateChangesPanel
      items={[
        candidate({
          verification: {
            state: "unchanged",
            changed_paths: [],
            tree_digest: "tree-digest",
          },
        }),
      ]}
      onApply={vi.fn()}
      onDiscard={vi.fn()}
      onExportBranch={onExportBranch}
    />,
  );

  expect(screen.getByText("无改动")).toBeVisible();
  expect(
    screen.getByRole("button", { name: "应用到项目目录" }),
  ).toBeDisabled();
  expect(screen.queryByRole("button", { name: "导出本地分支" })).toBeNull();
  expect(screen.getByRole("button", { name: "丢弃变更" })).toBeEnabled();
});
