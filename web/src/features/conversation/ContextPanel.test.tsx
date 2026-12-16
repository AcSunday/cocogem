import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, expect, it, vi } from "vitest";
import type { Artifact, CandidateView, Source } from "../../api/client";
import { ContextPanel, type PanelTab } from "./ContextPanel";

afterEach(cleanup);

function Panel({ initial = "artifacts" }: { initial?: PanelTab }) {
  const [tab, setTab] = useState<PanelTab>(initial);
  return (
    <ContextPanel
      open
      close={() => {}}
      tab={tab}
      setTab={setTab}
      sources={[]}
      onSource={() => {}}
      artifacts={[]}
      onArtifact={() => {}}
    />
  );
}

it("renders a passed test source as exit 0 when exit_code is omitted", () => {
  const source: Source = {
    captured_at: "2026-10-28T10:00:00Z",
    content: "$ go test -count=1 ./...\nok",
    end_line: 0,
    id: "test-source",
    kind: "test",
    path: ".",
    run_id: "run-1",
    sha256: "",
    start_line: 0,
    thread_id: "thread-1",
    title: "go test -count=1 ./...",
    truncated: false,
    url: "",
    workspace_id: "workspace-1",
  };
  const panel = (shown: Source) => (
    <ContextPanel
      open
      close={() => {}}
      tab="sources"
      setTab={() => {}}
      sources={[shown]}
      source={shown}
      sourceID={shown.id}
      onSource={() => {}}
      artifacts={[]}
      onArtifact={() => {}}
    />
  );
  const { rerender } = render(panel(source));
  const detail = () => screen.getByTestId("source-detail");
  expect(detail()).toHaveTextContent("exit 0");
  expect(detail()).not.toHaveTextContent("exit undefined");
  rerender(panel({ ...source, timed_out: true }));
  expect(detail()).toHaveTextContent("exit 超时");
  rerender(panel({ ...source, exit_code: 1 }));
  expect(detail()).toHaveTextContent("exit 1");
});

it("keeps only the source and artifact tabs", () => {
  render(<Panel />);
  expect(screen.getAllByRole("tab").map((tab) => tab.textContent)).toEqual([
    "来源",
    "产物",
  ]);
  expect(screen.getByRole("tab", { name: "产物" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(screen.queryByRole("tab", { name: "过程" })).not.toBeInTheDocument();
  expect(screen.queryByRole("tab", { name: "成员" })).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "管理成员与称呼" }),
  ).not.toBeInTheDocument();
  // Tool activity is rendered in the conversation body, not the panel.
  expect(screen.queryByText("工具调用和交接记录会在协作期间实时出现。"))
    .not.toBeInTheDocument();
});

it("falls back to sources when a stale state still selects the removed process tab", () => {
  const legacy = "tools" as unknown as PanelTab;
  render(
    <ContextPanel
      open
      close={() => {}}
      tab={legacy}
      setTab={() => {}}
      sources={[]}
      onSource={() => {}}
      artifacts={[]}
      onArtifact={() => {}}
    />,
  );
  expect(screen.getByRole("tab", { name: "来源" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(screen.getByRole("tabpanel")).toHaveAttribute(
    "aria-labelledby",
    "tab-sources",
  );
  expect(screen.queryByRole("tab", { name: "过程" })).not.toBeInTheDocument();
});

it("wraps and clamps keyboard navigation across the two remaining tabs", async () => {
  const user = userEvent.setup();
  render(<Panel />);
  const tab = (name: string) => screen.getByRole("tab", { name });

  tab("产物").focus();
  await user.keyboard("{ArrowRight}");
  expect(tab("来源")).toHaveAttribute("aria-selected", "true");
  expect(tab("来源")).toHaveFocus();
  await user.keyboard("{ArrowRight}");
  expect(tab("产物")).toHaveAttribute("aria-selected", "true");
  await user.keyboard("{ArrowLeft}");
  expect(tab("来源")).toHaveAttribute("aria-selected", "true");
  await user.keyboard("{Home}");
  expect(tab("来源")).toHaveAttribute("aria-selected", "true");
  await user.keyboard("{End}");
  expect(tab("产物")).toHaveAttribute("aria-selected", "true");
  await user.keyboard("{ArrowRight}");
  expect(tab("来源")).toHaveAttribute("aria-selected", "true");
  expect(tab("来源")).toHaveFocus();
});

const source: Source = {
  captured_at: "2026-11-08T10:00:00Z",
  content: "资料正文",
  end_line: 0,
  id: "source-1",
  kind: "web",
  path: "",
  run_id: "run",
  sha256: "",
  start_line: 0,
  thread_id: "thread",
  title: "公开研究资料",
  truncated: false,
  url: "https://example.test/doc",
  workspace_id: "ws",
};

const artifact: Artifact = {
  id: "note",
  version: 2,
  revision: 1,
  thread_id: "thread",
  run_id: "run",
  step_id: "step",
  type: "note",
  title: "最终纪要",
  body: "正文",
  findings: [],
  source_ids: [],
  limitations: [],
  feedback: "unreviewed",
  feedback_at: "",
  created_at: "2026-11-08T10:00:00Z",
};

it("keeps sources openable and the artifacts tab usable", async () => {
  const user = userEvent.setup();
  const onSource = vi.fn();
  const onArtifact = vi.fn();
  function Docked() {
    const [tab, setTab] = useState<PanelTab>("sources");
    return (
      <ContextPanel
        open
        close={() => {}}
        tab={tab}
        setTab={setTab}
        sources={[source]}
        onSource={onSource}
        artifacts={[artifact]}
        onArtifact={onArtifact}
      />
    );
  }
  render(<Docked />);
  await user.click(screen.getByRole("button", { name: /公开研究资料/ }));
  expect(onSource).toHaveBeenCalledWith(source);

  await user.click(screen.getByRole("tab", { name: /产物/ }));
  expect(screen.getByRole("tab", { name: /产物/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await user.click(screen.getByRole("button", { name: /最终纪要/ }));
  expect(onArtifact).toHaveBeenCalledWith(artifact);
});

it("renders image sources inline and offers open-file and zoom actions", async () => {
  const user = userEvent.setup();
  const onOpenFile = vi.fn();
  const onOpenMedia = vi.fn();
  const imgSource: Source = {
    id: "src-image-panel",
    workspace_id: "ws-1",
    thread_id: "th-1",
    run_id: "run-1",
    kind: "image",
    title: "preview_home.png",
    url: "",
    path: "captures/preview_home.png",
    start_line: 0,
    end_line: 0,
    sha256: "",
    content: "AAAA_BASE64_SHOULD_NOT_SHOW",
    truncated: false,
    captured_at: "2026-11-28T10:00:00Z",
    media_type: "image/png",
  };
  render(
    <ContextPanel
      open
      close={() => {}}
      tab="sources"
      setTab={() => {}}
      sources={[imgSource]}
      source={imgSource}
      sourceID={imgSource.id}
      onSource={() => {}}
      onOpenFile={onOpenFile}
      onOpenMedia={onOpenMedia}
      artifacts={[]}
      onArtifact={() => {}}
    />,
  );
  expect(screen.queryByText("AAAA_BASE64_SHOULD_NOT_SHOW")).toBeNull();
  const img = screen.getByAltText("preview_home.png");
  expect(img).toHaveAttribute(
    "src",
    "/api/v1/sources/src-image-panel/original?inline=1",
  );
  await user.click(img.closest("button")!);
  expect(onOpenMedia).toHaveBeenCalledTimes(1);
  expect(onOpenMedia).toHaveBeenCalledWith(
    expect.objectContaining({
      kind: "image",
      sourceId: "src-image-panel",
    }),
  );

  await user.click(screen.getByRole("button", { name: "打开完整文件" }));
  expect(onOpenFile).toHaveBeenCalledWith({
    path: "captures/preview_home.png",
    startLine: undefined,
    endLine: undefined,
    tab: "file",
  });
});

it("renders video sources inline in ContextPanel and expands via onOpenMedia", async () => {
  const user = userEvent.setup();
  const pauseSpy = vi
    .spyOn(HTMLMediaElement.prototype, "pause")
    .mockImplementation(() => {});
  const onOpenMedia = vi.fn();
  const videoSource: Source = {
    id: "src-video-panel",
    workspace_id: "ws-1",
    thread_id: "th-1",
    run_id: "run-1",
    kind: "video",
    title: "walkthrough.mp4",
    url: "",
    path: "outputs/walkthrough.mp4",
    start_line: 0,
    end_line: 0,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-11-28T10:00:00Z",
    media_type: "video/mp4",
  };
  const { container } = render(
    <ContextPanel
      open
      close={() => {}}
      tab="sources"
      setTab={() => {}}
      sources={[videoSource]}
      source={videoSource}
      sourceID={videoSource.id}
      onSource={() => {}}
      onOpenMedia={onOpenMedia}
      artifacts={[]}
      onArtifact={() => {}}
    />,
  );
  const video = container.querySelector("video");
  expect(video).not.toBeNull();
  expect(video).toHaveAttribute("controls");
  expect(video).toHaveAttribute(
    "src",
    "/api/v1/sources/src-video-panel/original?inline=1",
  );
  await user.click(screen.getByRole("button", { name: "放大播放视频" }));
  expect(pauseSpy).toHaveBeenCalledTimes(1);
  expect(onOpenMedia).toHaveBeenCalledWith(
    expect.objectContaining({
      kind: "video",
      src: "/api/v1/sources/src-video-panel/original?inline=1",
      sourceId: "src-video-panel",
    }),
  );
  pauseSpy.mockRestore();
});

const candidateItem: CandidateView = {
  execution: {
    id: "exec-sidebar",
    workspace_id: "ws-1",
    thread_id: "th-1",
    kind: "git_worktree",
    path: "/tmp/wt",
    canonical_root: "/projects/cocogem",
    base_revision: "abc123",
    tree_digest: "digest-1",
    owner_member_id: "m1",
    lease_owner: "server",
    lease_epoch: 1,
    lease_expires_at: "2026-11-30T10:00:00Z",
    status: "completed",
    observation_completeness: "candidate_tree_only",
    created_at: "2026-11-30T09:00:00Z",
    updated_at: "2026-11-30T09:30:00Z",
  },
  verification: {
    state: "verified",
    changed_paths: ["web/src/App.tsx", "web/src/styles.css"],
    diff_source_ids: ["diff-1"],
    test_source_ids: ["test-1"],
    tree_digest: "digest-1",
  },
};

it("shows the Changes tab with file count and supports 3-tab keyboard navigation when candidates exist", async () => {
  const user = userEvent.setup();
  const onApply = vi.fn().mockResolvedValue(undefined);
  const onDiscard = vi.fn().mockResolvedValue(undefined);
  function PanelWithChanges() {
    const [tab, setTab] = useState<PanelTab>("changes");
    return (
      <ContextPanel
        open
        close={() => {}}
        tab={tab}
        setTab={setTab}
        sources={[]}
        onSource={() => {}}
        artifacts={[]}
        onArtifact={() => {}}
        candidates={[candidateItem]}
        onApplyCandidate={onApply}
        onDiscardCandidate={onDiscard}
      />
    );
  }
  render(<PanelWithChanges />);

  expect(screen.getAllByRole("tab").map((tab) => tab.textContent)).toEqual([
    "变更2",
    "来源",
    "产物",
  ]);
  const changesTab = screen.getByRole("tab", { name: /变更/ });
  expect(changesTab).toHaveAttribute("aria-selected", "true");
  expect(screen.getByTestId("candidate-changes-panel")).toBeVisible();
  expect(screen.getByText("App.tsx")).toBeVisible();

  changesTab.focus();
  await user.keyboard("{ArrowRight}");
  expect(screen.getByRole("tab", { name: "来源" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await user.keyboard("{End}");
  expect(screen.getByRole("tab", { name: "产物" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await user.keyboard("{Home}");
  expect(changesTab).toHaveAttribute("aria-selected", "true");
});

it("falls back from changes tab to sources once candidates are cleared", () => {
  render(
    <ContextPanel
      open
      close={() => {}}
      tab="changes"
      setTab={() => {}}
      sources={[]}
      onSource={() => {}}
      artifacts={[]}
      onArtifact={() => {}}
      candidates={[]}
      onApplyCandidate={vi.fn()}
      onDiscardCandidate={vi.fn()}
    />,
  );
  expect(screen.queryByRole("tab", { name: /变更/ })).not.toBeInTheDocument();
  expect(screen.getByRole("tab", { name: "来源" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
});
