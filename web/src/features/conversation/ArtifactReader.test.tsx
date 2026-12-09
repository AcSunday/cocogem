import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import type { Artifact, Source } from "../../api/client";
import { ArtifactReader } from "./ArtifactReader";

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
});

afterEach(cleanup);

it("downloads the exact delivered file version", () => {
  const artifact = {
    id: "artifact", version: 3, revision: 1, thread_id: "thread", run_id: "run", step_id: "step",
    type: "note", title: "修订稿", body: "已完成修订", findings: [], source_ids: [], limitations: [],
    feedback: "unreviewed", feedback_at: "", created_at: "2026-11-05T00:00:00Z",
    files: [{source_id: "output-source", name: "修改后的论文.docx", media_type: "application/octet-stream", size: 2048, sha256: "exact-digest"}],
  } as Artifact;
  render(<ArtifactReader artifact={artifact} sources={[]} close={vi.fn()} onFeedback={vi.fn()} onReference={vi.fn()} onSource={vi.fn()} onError={vi.fn()} />);
  expect(screen.getByRole("link", {name: /下载 修改后的论文.docx/})).toHaveAttribute("href", "/api/v1/artifacts/artifact/versions/3/files/output-source");
});

it("renders known source UUIDs inside artifact body and findings as clickable chips", async () => {
  const user = userEvent.setup();
  const srcID = "550e8400-e29b-41d4-a716-446655440801";
  const source: Source = {
    id: srcID,
    workspace_id: "ws",
    thread_id: "thread",
    run_id: "run",
    kind: "file",
    title: "internal/app/engine/request.go",
    url: "",
    path: "internal/app/engine/request.go",
    start_line: 1,
    end_line: 30,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-12-01T00:00:00Z",
  };
  const artifact: Artifact = {
    id: "660e8400-e29b-41d4-a716-446655440802",
    version: 1,
    revision: 1,
    thread_id: "thread",
    run_id: "run",
    step_id: "step",
    type: "code_analysis",
    title: "代码分析",
    body: `正文引用 source_id=${srcID}`,
    findings: [
      {
        title: "关键路径",
        status: "confirmed",
        detail: `详见 \`${srcID}\``,
        source_ids: [],
      },
    ],
    source_ids: [],
    limitations: [],
    feedback: "unreviewed",
    feedback_at: "",
    created_at: "2026-12-01T00:00:00Z",
  };
  const onSource = vi.fn();

  render(
    <ArtifactReader
      artifact={artifact}
      sources={[source]}
      close={vi.fn()}
      onFeedback={vi.fn()}
      onReference={vi.fn()}
      onSource={onSource}
      onError={vi.fn()}
    />,
  );

  const buttons = screen.getAllByRole("button", { name: "request.go" });
  expect(buttons).toHaveLength(2);
  await user.click(buttons[0]);
  await user.click(buttons[1]);
  expect(onSource).toHaveBeenCalledTimes(2);
  expect(onSource).toHaveBeenCalledWith(srcID);
});
