import { afterEach, expect, it } from "vitest";
import type { Artifact, Source } from "../api/client";
import { setLanguage } from "./i18n";
import {
  createInternalRefIndex,
  extractTrailingRefPrefix,
  type InternalRefMember,
  type InternalRefMessage,
  type InternalRefStep,
} from "./internalRefs";

afterEach(() => {
  setLanguage("zh-CN");
  localStorage.clear();
});

const SRC_FILE_UUID = "550e8400-e29b-41d4-a716-446655440001";
const SRC_DIFF_UUID = "550e8400-e29b-41d4-a716-446655440002";
const SRC_TEST_UUID = "550e8400-e29b-41d4-a716-446655440003";
const SRC_WEB_UUID = "550e8400-e29b-41d4-a716-446655440004";
const SRC_IMG_UUID = "550e8400-e29b-41d4-a716-446655440005";
const ART_UUID = "660e8400-e29b-41d4-a716-446655440010";
const MEMBER_UUID = "770e8400-e29b-41d4-a716-446655440020";
const MSG_ASSISTANT_UUID = "880e8400-e29b-41d4-a716-446655440030";
const MSG_USER_UUID = "880e8400-e29b-41d4-a716-446655440031";
const STEP_UUID = "990e8400-e29b-41d4-a716-446655440040";
const STEP_NO_ROLE_UUID = "990e8400-e29b-41d4-a716-446655440041";
const UNKNOWN_UUID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee";

const SHA_A =
  "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789";
const SHA_B =
  "abcdef0199999999999999999999999999999999999999999999999999999999";
const SHA_UNIQUE =
  "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef";
const SHA_UNKNOWN =
  "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210";
const GIT_COMMIT_40 = "4a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b";

const makeSource = (overrides: Partial<Source> = {}): Source => ({
  id: SRC_FILE_UUID,
  workspace_id: "ws-1",
  thread_id: "th-1",
  run_id: "run-1",
  kind: "file",
  title: "web/src/components/ui/Markdown.tsx",
  url: "",
  path: "web/src/components/ui/Markdown.tsx",
  start_line: 1,
  end_line: 50,
  sha256: SHA_UNIQUE,
  content: "",
  truncated: false,
  captured_at: "2026-12-01T00:00:00Z",
  ...overrides,
});

const makeArtifact = (overrides: Partial<Artifact> = {}): Artifact => ({
  id: ART_UUID,
  version: 2,
  revision: 1,
  thread_id: "th-1",
  run_id: "run-1",
  step_id: STEP_UUID,
  type: "research_report",
  title: "架构评审报告",
  body: "正文",
  findings: [],
  source_ids: [],
  limitations: [],
  feedback: "unreviewed",
  feedback_at: "",
  created_at: "2026-12-01T00:00:00Z",
  ...overrides,
});

it("ignores non-UUID fixture IDs and non-64-char hashes completely", () => {
  const index = createInternalRefIndex({
    sources: [
      makeSource({
        id: "src-preview-1",
        sha256: "short-hash",
      }),
    ],
    artifacts: [makeArtifact({ id: "artifact" })],
    members: [
      {
        id: "ragdoll",
        handle: "ragdoll",
        display_name: "布偶猫",
      },
    ],
    messages: [{ id: "message", agent_name: "布偶猫", role: "assistant" }],
    steps: [{ id: "step", agent_name: "布偶猫", role: "researcher" }],
  });

  expect(index.hasEntries).toBe(false);
  expect(index.resolveToken("src-preview-1")).toBeUndefined();
  expect(index.resolveToken("ragdoll")).toBeUndefined();
  expect(
    index.splitText("预览截图 src-preview-1 与 ragdoll 和 step"),
  ).toEqual([{ kind: "text", value: "预览截图 src-preview-1 与 ragdoll 和 step" }]);
});

it("resolves known source UUIDs across kinds and keeps full metadata in title", () => {
  const index = createInternalRefIndex({
    sources: [
      makeSource({
        id: SRC_FILE_UUID,
        kind: "file",
        path: "web/src/components/ui/Markdown.tsx",
        title: "Markdown renderer",
        sha256: SHA_UNIQUE,
      }),
      makeSource({
        id: SRC_DIFF_UUID,
        kind: "diff",
        path: "internal/app/engine/request.go",
        title: "diff request.go",
        sha256: "",
      }),
      makeSource({
        id: SRC_TEST_UUID,
        kind: "test",
        path: "",
        title: "go test ./internal/app/engine",
        sha256: "",
      }),
      makeSource({
        id: SRC_WEB_UUID,
        kind: "web",
        path: "",
        title: "",
        url: "https://docs.example.org/guides/security",
        sha256: "",
      }),
      makeSource({
        id: SRC_IMG_UUID,
        kind: "image",
        path: "",
        title: "页面预览 首页",
        sha256: "",
      }),
    ],
  });

  const fileRef = index.resolveToken(`source_id=${SRC_FILE_UUID.toUpperCase()}`);
  expect(fileRef?.kind).toBe("source");
  expect(fileRef?.label).toBe("Markdown.tsx");
  expect(fileRef?.title).toContain("web/src/components/ui/Markdown.tsx");
  expect(fileRef?.title).toContain(SRC_FILE_UUID);
  expect(fileRef?.title).toContain(SHA_UNIQUE);

  const diffRef = index.resolveToken(SRC_DIFF_UUID);
  expect(diffRef?.label).toBe("request.go · 变更");

  const testRef = index.resolveToken(`source: ${SRC_TEST_UUID}`);
  expect(testRef?.label).toBe("go test ./internal/app/engine");

  const webRef = index.resolveToken(SRC_WEB_UUID);
  expect(webRef?.label).toBe("docs.example.org");
  expect(webRef?.title).toContain("https://docs.example.org/guides/security");

  const imgRef = index.resolveToken(SRC_IMG_UUID);
  expect(imgRef?.label).toBe("页面预览 首页");

  setLanguage("en");
  expect(index.resolveToken(SRC_DIFF_UUID)?.label).toBe("request.go · diff");
});

it("resolves exact 64-char SHA-256 and labeled unique >=8-char prefixes while rejecting bare short hashes and ambiguity", () => {
  const index = createInternalRefIndex({
    sources: [
      makeSource({
        id: SRC_FILE_UUID,
        path: "src/a.ts",
        title: "a.ts",
        sha256: SHA_A,
      }),
      makeSource({
        id: SRC_DIFF_UUID,
        kind: "file",
        path: "src/b.ts",
        title: "b.ts",
        sha256: SHA_B,
      }),
      makeSource({
        id: SRC_TEST_UUID,
        kind: "file",
        path: "src/unique.ts",
        title: "unique.ts",
        sha256: SHA_UNIQUE,
      }),
    ],
  });

  expect(index.resolveToken(SHA_UNIQUE)?.label).toBe("unique.ts");
  expect(index.resolveToken(SHA_UNIQUE.toUpperCase())?.label).toBe("unique.ts");

  for (const label of [
    "sha256:",
    "digest=",
    "body_sha256=",
    "content_sha256: ",
    "workspace_sha256=",
  ]) {
    const resolved = index.resolveToken(`${label}12345678`);
    expect(resolved?.kind).toBe("source");
    expect(resolved?.label).toBe("unique.ts");
    expect(resolved?.title).toContain(SHA_UNIQUE);
  }

  expect(index.resolveToken("sha256:abcdef012345")?.label).toBe("a.ts");
  expect(index.resolveToken("sha256:abcdef019999")?.label).toBe("b.ts");

  expect(index.resolveToken("sha256:abcdef01")).toBeUndefined();

  expect(index.resolveToken("12345678")).toBeUndefined();
  expect(index.resolveToken("1234567890abcdef")).toBeUndefined();

  expect(index.resolveToken("sha256:1234567")).toBeUndefined();

  expect(index.resolveToken(SHA_UNKNOWN)).toBeUndefined();
  expect(index.resolveToken(GIT_COMMIT_40)).toBeUndefined();
  expect(index.resolveToken(`sha256:${GIT_COMMIT_40}`)).toBeUndefined();
});

it("resolves artifact UUIDs with exact version matching, latest fallback, and <=36 char truncation", () => {
  const longTitle =
    "这是一份非常非常非常长的前后端架构改造与安全验证设计评审总结报告";
  const v1 = makeArtifact({ version: 1, title: "初稿方案" });
  const v2 = makeArtifact({ version: 2, title: longTitle });
  const index = createInternalRefIndex({ artifacts: [v1, v2] });

  const exactV1 = index.resolveToken(`artifact_id=${ART_UUID}@1`);
  expect(exactV1?.kind).toBe("artifact");
  expect(exactV1?.label).toBe("初稿方案 · v1");
  expect(exactV1?.title).toBe(`初稿方案 · v1 (${ART_UUID}@1)`);

  const exactV2 = index.resolveToken(`artifact: ${ART_UUID}@v2`);
  expect(exactV2?.kind).toBe("artifact");
  if (exactV2?.kind === "artifact") {
    expect(exactV2.artifact).toBe(v2);
    expect([...exactV2.label].length).toBeLessThanOrEqual(36);
    expect(exactV2.label.endsWith(" · v2")).toBe(true);
    expect(exactV2.title).toContain(longTitle);
    expect(exactV2.title).toContain(`${ART_UUID}@2`);
  }

  expect(index.resolveToken(`${ART_UUID}@99`)).toBeUndefined();

  const bare = index.resolveToken(ART_UUID);
  expect(bare?.kind).toBe("artifact");
  if (bare?.kind === "artifact") {
    expect(bare.artifact).toBe(v2);
  }
});

it("resolves member, message, and step UUIDs with bilingual labels", () => {
  const members: InternalRefMember[] = [
    {
      id: MEMBER_UUID,
      handle: "ragdoll",
      display_name: "布偶猫",
      role_description: "研究资料",
    },
  ];
  const messages: InternalRefMessage[] = [
    { id: MSG_ASSISTANT_UUID, agent_name: "布偶猫", role: "assistant" },
    { id: MSG_USER_UUID, agent_name: "", role: "user" },
  ];
  const steps: InternalRefStep[] = [
    { id: STEP_UUID, agent_name: "布偶猫", role: "researcher" },
    { id: STEP_NO_ROLE_UUID, agent_name: "缅因猫", role: "" },
  ];
  const index = createInternalRefIndex({ members, messages, steps });

  expect(index.resolveToken(`agent_id=${MEMBER_UUID}`)?.label).toBe("@布偶猫");
  expect(index.resolveToken(`message_id=${MSG_ASSISTANT_UUID}`)?.label).toBe(
    "布偶猫的回复",
  );
  expect(index.resolveToken(MSG_USER_UUID)?.label).toBe("用户消息");
  expect(index.resolveToken(`task_id=${STEP_UUID}`)?.label).toBe("布偶猫 · 研究");
  expect(index.resolveToken(`step_id: ${STEP_NO_ROLE_UUID}`)?.label).toBe(
    "缅因猫",
  );

  setLanguage("en");
  expect(index.resolveToken(MSG_ASSISTANT_UUID)?.label).toBe("布偶猫's reply");
  expect(index.resolveToken(MSG_USER_UUID)?.label).toBe("User message");
  expect(index.resolveToken(STEP_UUID)?.label).toBe("布偶猫 · Research");
});

it("splits prose while consuming mechanical prefixes and skipping URLs, paths, unknown IDs, and git SHAs", () => {
  const index = createInternalRefIndex({
    sources: [
      makeSource({
        id: SRC_FILE_UUID,
        path: "web/src/app.tsx",
        title: "app.tsx",
        sha256: SHA_UNIQUE,
      }),
    ],
    steps: [{ id: STEP_UUID, agent_name: "布偶猫", role: "reviewer" }],
  });

  const text = [
    `依据（source_id=${SRC_FILE_UUID}，sha256: 12345678）与 task_id=${STEP_UUID}，`,
    `忽略未知 ${UNKNOWN_UUID}、提交 ${GIT_COMMIT_40}、`,
    `链接 https://example.com/sources/${SRC_FILE_UUID}、`,
    `路径 /repo/${SRC_FILE_UUID}/app.tsx 和邮箱 ${SRC_FILE_UUID}@example.com。`,
  ].join("");

  const segments = index.splitText(text);
  const refs = segments.filter((seg) => seg.kind === "ref");
  expect(refs.map((seg) => seg.ref.label)).toEqual([
    "app.tsx",
    "app.tsx",
    "布偶猫 · 复核",
  ]);
  expect(refs.map((seg) => seg.ref.raw)).toEqual([
    `source_id=${SRC_FILE_UUID}`,
    "sha256: 12345678",
    `task_id=${STEP_UUID}`,
  ]);

  const plainJoined = segments
    .filter((seg) => seg.kind === "text")
    .map((seg) => seg.value)
    .join("");
  expect(plainJoined).not.toContain("source_id=");
  expect(plainJoined).not.toContain("sha256:");
  expect(plainJoined).not.toContain("task_id=");
  expect(plainJoined).toContain(UNKNOWN_UUID);
  expect(plainJoined).toContain(GIT_COMMIT_40);
  expect(plainJoined).toContain(`https://example.com/sources/${SRC_FILE_UUID}`);
  expect(plainJoined).toContain(`/repo/${SRC_FILE_UUID}/app.tsx`);
  expect(plainJoined).toContain(`${SRC_FILE_UUID}@example.com`);
});

it("does not eat unrelated identifier prefixes when extracting mechanical labels", () => {
  const index = createInternalRefIndex({
    sources: [makeSource({ id: SRC_FILE_UUID, path: "src/index.ts" })],
  });

  const segments = index.splitText(`my_source_id=${SRC_FILE_UUID}`);
  expect(segments).toHaveLength(2);
  expect(segments[0]).toEqual({ kind: "text", value: "my_source_id=" });
  expect(segments[1]?.kind).toBe("ref");

  expect(extractTrailingRefPrefix("参见 source_id= ")).toEqual({
    head: "参见 ",
    prefix: "source_id= ",
  });
  expect(extractTrailingRefPrefix("（sha256: ")).toEqual({
    head: "（",
    prefix: "sha256: ",
  });
  expect(extractTrailingRefPrefix("（source_id：")).toEqual({
    head: "（",
    prefix: "source_id：",
  });
  expect(extractTrailingRefPrefix("my_source_id=")).toBeUndefined();
});

it("handles fullwidth Chinese colons and message: prefixes", () => {
  const index = createInternalRefIndex({
    sources: [
      makeSource({
        id: SRC_FILE_UUID,
        path: "internal/app/engine/request.go",
        sha256: SHA_UNIQUE,
      }),
    ],
    messages: [
      { id: MSG_ASSISTANT_UUID, agent_name: "布偶猫", role: "assistant" },
    ],
  });

  const segments = index.splitText(
    `见（source_id：${SRC_FILE_UUID}，sha256：12345678，message：${MSG_ASSISTANT_UUID}）。`,
  );
  const refs = segments.filter((seg) => seg.kind === "ref");
  expect(refs.map((seg) => seg.ref.label)).toEqual([
    "request.go",
    "request.go",
    "布偶猫的回复",
  ]);
  const plain = segments
    .filter((seg) => seg.kind === "text")
    .map((seg) => seg.value)
    .join("");
  expect(plain).toBe("见（，，）。");
});
