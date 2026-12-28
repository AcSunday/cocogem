import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import type { Artifact, Source } from "../../api/client";
import type { MediaPreview } from "../../lib/fileRefs";
import { ArtifactCard } from "./ArtifactCard";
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

it("renders mentioned artifact image/video files inline at position, unmentioned media in gallery, and keeps download links only for non-media files", async () => {
  const user = userEvent.setup();
  const opened: MediaPreview[] = [];
  const pauseSpy = vi
    .spyOn(HTMLMediaElement.prototype, "pause")
    .mockImplementation(() => {});
  const artifact: Artifact = {
    id: "art-media",
    version: 2,
    revision: 1,
    thread_id: "thread-1",
    run_id: "run-1",
    step_id: "step-1",
    type: "engineering_report",
    title: "UI 验收交付",
    body: "主界面截图见 home.png，交互录屏见 flow.mp4。",
    findings: [],
    source_ids: [],
    limitations: [],
    feedback: "unreviewed",
    feedback_at: "",
    created_at: "2026-12-01T00:00:00Z",
    files: [
      {
        source_id: "sf-img-inline",
        name: "home.png",
        media_type: "image/png",
        size: 4096,
        sha256: "sha-img-1",
      },
      {
        source_id: "sf-vid-inline",
        name: "flow.mp4",
        media_type: "video/mp4",
        size: 102400,
        sha256: "sha-vid-1",
      },
      {
        source_id: "sf-img-extra",
        name: "extra_screen.png",
        media_type: "image/png",
        size: 2048,
        sha256: "sha-img-2",
      },
      {
        source_id: "sf-vid-extra",
        name: "extra_clip.webm",
        media_type: "video/webm",
        size: 81920,
        sha256: "sha-vid-2",
      },
      {
        source_id: "sf-doc",
        name: "acceptance.docx",
        media_type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
        size: 8192,
        sha256: "sha-doc",
      },
    ],
  };

  const { container } = render(
    <ArtifactReader
      artifact={artifact}
      sources={[]}
      close={vi.fn()}
      onFeedback={vi.fn()}
      onReference={vi.fn()}
      onSource={vi.fn()}
      onOpenMedia={(preview) => opened.push(preview)}
      onError={vi.fn()}
    />,
  );

  expect(
    screen.getByRole("link", { name: /下载 acceptance.docx/ }),
  ).toHaveAttribute(
    "href",
    "/api/v1/artifacts/art-media/versions/2/files/sf-doc",
  );
  expect(screen.queryByRole("link", { name: /下载 home.png/ })).toBeNull();
  expect(screen.queryByRole("link", { name: /下载 flow.mp4/ })).toBeNull();
  expect(screen.queryByRole("link", { name: /下载 extra_screen.png/ })).toBeNull();
  expect(screen.queryByRole("link", { name: /下载 extra_clip.webm/ })).toBeNull();

  const allImgs = [...container.querySelectorAll("img")];
  const allVideos = [...container.querySelectorAll("video")];
  expect(allImgs.map((el) => el.getAttribute("src"))).toEqual([
    "/api/v1/artifacts/art-media/versions/2/files/sf-img-inline?inline=1",
    "/api/v1/artifacts/art-media/versions/2/files/sf-img-extra?inline=1",
  ]);
  expect(allVideos.map((el) => el.getAttribute("src"))).toEqual([
    "/api/v1/artifacts/art-media/versions/2/files/sf-vid-inline?inline=1",
    "/api/v1/artifacts/art-media/versions/2/files/sf-vid-extra?inline=1",
  ]);

  const gallery = screen.getByTestId("artifact-media-gallery");
  expect(gallery.querySelectorAll("img")).toHaveLength(1);
  expect(gallery.querySelector("img")).toHaveAttribute(
    "src",
    "/api/v1/artifacts/art-media/versions/2/files/sf-img-extra?inline=1",
  );
  expect(gallery.querySelectorAll("video")).toHaveLength(1);
  expect(gallery.querySelector("video")).toHaveAttribute(
    "src",
    "/api/v1/artifacts/art-media/versions/2/files/sf-vid-extra?inline=1",
  );

  await user.click(allImgs[0].closest("button")!);
  const expandBtns = screen.getAllByRole("button", { name: "放大播放视频" });
  fireEvent.click(expandBtns[0]);
  expect(opened).toEqual([
    expect.objectContaining({
      kind: "image",
      src: "/api/v1/artifacts/art-media/versions/2/files/sf-img-inline?inline=1",
      downloadUrl: "/api/v1/artifacts/art-media/versions/2/files/sf-img-inline",
      sourceId: "sf-img-inline",
    }),
    expect.objectContaining({
      kind: "video",
      src: "/api/v1/artifacts/art-media/versions/2/files/sf-vid-inline?inline=1",
      downloadUrl: "/api/v1/artifacts/art-media/versions/2/files/sf-vid-inline",
      sourceId: "sf-vid-inline",
    }),
  ]);
  pauseSpy.mockRestore();
});

it("lazily fetches missing artifact.source_ids so captured media resolves when opened without thread view sources", async () => {
  const capturedImg: Source = {
    id: "src-lazy-img",
    workspace_id: "ws-1",
    thread_id: "thread-1",
    run_id: "run-1",
    kind: "image",
    title: "lazy_shot.png",
    url: "",
    path: "/repo/captures/lazy_shot.png",
    start_line: 0,
    end_line: 0,
    sha256: "",
    content: "",
    truncated: false,
    captured_at: "2026-12-01T00:00:00Z",
    media_type: "image/png",
  };
  const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(JSON.stringify(capturedImg), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }),
  );
  const artifact: Artifact = {
    id: "art-lazy",
    version: 1,
    revision: 1,
    thread_id: "thread-1",
    run_id: "run-1",
    step_id: "step-1",
    type: "report",
    title: "跨页打开的报告",
    body: "见截图 captures/lazy_shot.png。",
    findings: [],
    source_ids: ["src-lazy-img"],
    limitations: [],
    feedback: "unreviewed",
    feedback_at: "",
    created_at: "2026-12-01T00:00:00Z",
  };

  render(
    <ArtifactReader
      artifact={artifact}
      sources={[]}
      close={vi.fn()}
      onFeedback={vi.fn()}
      onReference={vi.fn()}
      onSource={vi.fn()}
      onOpenMedia={vi.fn()}
      onError={vi.fn()}
    />,
  );

  await waitFor(() => {
    const img = screen.getByAltText("captures/lazy_shot.png");
    expect(img).toHaveAttribute(
      "src",
      "/api/v1/sources/src-lazy-img/original?inline=1",
    );
  });
  fetchSpy.mockRestore();
});

it("keeps ArtifactCard compact without rendering outer media previews before opening", async () => {
  const user = userEvent.setup();
  const onOpen = vi.fn();
  const artifact: Artifact = {
    id: "art-card",
    version: 1,
    revision: 1,
    thread_id: "thread-1",
    run_id: "run-1",
    step_id: "step-1",
    type: "report",
    title: "设计稿验收",
    body: "正文",
    findings: [],
    source_ids: [],
    limitations: [],
    feedback: "unreviewed",
    feedback_at: "",
    created_at: "2026-12-01T00:00:00Z",
    files: [
      {
        source_id: "sf-card-img",
        name: "mockup.png",
        media_type: "image/png",
        size: 1024,
        sha256: "sha-1",
      },
      {
        source_id: "sf-card-vid",
        name: "walkthrough.mp4",
        media_type: "video/mp4",
        size: 4096,
        sha256: "sha-vid",
      },
      {
        source_id: "sf-card-doc",
        name: "notes.pdf",
        media_type: "application/pdf",
        size: 2048,
        sha256: "sha-2",
      },
    ],
  };

  const { container } = render(
    <ArtifactCard artifact={artifact} onOpen={onOpen} />,
  );

  expect(container.querySelectorAll("img")).toHaveLength(0);
  expect(container.querySelectorAll("video")).toHaveLength(0);

  const cardBtn = screen.getByRole("button", { name: /设计稿验收/ });
  expect(cardBtn).not.toHaveTextContent("mockup.png");
  expect(cardBtn).not.toHaveTextContent("walkthrough.mp4");
  expect(cardBtn).not.toHaveTextContent("notes.pdf");

  await user.click(cardBtn);
  expect(onOpen).toHaveBeenCalledWith(artifact);
});

it("resolves directory-prefixed artifact media paths from TaskDetail without thread sources and opens lightbox from captured media source buttons", async () => {
  const user = userEvent.setup();
  const onOpenMedia = vi.fn();
  const onSource = vi.fn();
  const artifact: Artifact = {
    id: "art-dir-ref",
    version: 1,
    revision: 1,
    thread_id: "thread-1",
    run_id: "run-1",
    step_id: "step-1",
    type: "report",
    title: "任务成果验收",
    body: "截图见 outputs/home.png，录屏见 `outputs/flow.mp4`。",
    findings: [],
    source_ids: ["sf-img", "sf-vid"],
    limitations: [],
    feedback: "unreviewed",
    feedback_at: "",
    created_at: "2026-12-01T00:00:00Z",
    files: [
      {
        source_id: "sf-img",
        name: "home.png",
        media_type: "image/png",
        size: 1024,
        sha256: "sha-img",
      },
      {
        source_id: "sf-vid",
        name: "flow.mp4",
        media_type: "video/mp4",
        size: 4096,
        sha256: "sha-vid",
      },
    ],
  };

  render(
    <ArtifactReader
      artifact={artifact}
      sources={[]}
      close={vi.fn()}
      onFeedback={vi.fn()}
      onReference={vi.fn()}
      onSource={onSource}
      onOpenMedia={onOpenMedia}
      onError={vi.fn()}
    />,
  );

  const img = screen.getByAltText("outputs/home.png");
  expect(img).toHaveAttribute(
    "src",
    "/api/v1/artifacts/art-dir-ref/versions/1/files/sf-img?inline=1",
  );
  const video = screen.getByLabelText("outputs/flow.mp4");
  expect(video).toHaveAttribute(
    "src",
    "/api/v1/artifacts/art-dir-ref/versions/1/files/sf-vid?inline=1",
  );
  expect(screen.queryByTestId("artifact-media-gallery")).toBeNull();
  expect(screen.queryByRole("link", { name: /下载 home\.png/ })).toBeNull();

  await user.click(screen.getByRole("button", { name: /打开来源：flow\.mp4/ }));
  expect(onSource).not.toHaveBeenCalled();
  expect(onOpenMedia).toHaveBeenCalledWith(
    expect.objectContaining({
      kind: "video",
      src: "/api/v1/artifacts/art-dir-ref/versions/1/files/sf-vid?inline=1",
      downloadUrl: "/api/v1/artifacts/art-dir-ref/versions/1/files/sf-vid",
      sourceId: "sf-vid",
    }),
  );
});

it("puts sourced findings and constraints before a research report body and labels the exact draft", async()=>{
  const artifact={
    id:"research", version:2, revision:1, thread_id:"thread", run_id:"run", step_id:"step",
    type:"research_report", title:"两种方案的对照", body:"实验原始记录",source_ids:["source"],
    findings:[{title:"没有显著提升",status:"supported",detail:"置信区间重叠",source_ids:["source"]}],
    limitations:["仅覆盖中文语料"],feedback:"unreviewed",feedback_at:"",created_at:"2026-12-01",
  } as Artifact;
  const onSource=vi.fn();
  render(<ArtifactReader artifact={artifact} state="draft" sources={[{id:"source",title:"对照记录",kind:"file"} as Source]}
     close={vi.fn()} onFeedback={vi.fn()} onReference={vi.fn()} onSource={onSource} onError={vi.fn()}/>);
  expect(screen.getByText("初稿")).toBeVisible();
  expect(screen.getByText(/研究报告 · v2/)).toBeVisible();
  const body = screen.getByText("实验原始记录");
  expect(screen.getByRole("heading",{name:/没有显著提升/}).compareDocumentPosition(body)&Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(screen.getByText("仅覆盖中文语料").compareDocumentPosition(body)&Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  await userEvent.setup().click(screen.getAllByRole("button",{name:/打开来源：对照记录/})[0]);
  expect(onSource).toHaveBeenCalledWith("source");
});
