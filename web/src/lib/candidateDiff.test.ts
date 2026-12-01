import { describe, expect, it } from "vitest";
import {
  mergeCandidateFiles,
  parsePatchLines,
  parseUnifiedDiff,
  splitFilePath,
  summarizeFileStats,
} from "./candidateDiff";

describe("candidateDiff utilities", () => {
  it("parses added, modified, deleted, renamed and binary files from git diff", () => {
    const diff = [
      "diff --git a/src/new.ts b/src/new.ts",
      "new file mode 100644",
      "index 0000000..1111111",
      "--- /dev/null",
      "+++ b/src/new.ts",
      "@@ -0,0 +1,2 @@",
      "+export const hello = 1;",
      "+export const world = 2;",
      "diff --git a/src/app.ts b/src/app.ts",
      "index 1111111..2222222 100644",
      "--- a/src/app.ts",
      "+++ b/src/app.ts",
      "@@ -10,3 +10,4 @@",
      " const keep = true;",
      "-const oldVal = 1;",
      "+const newVal = 2;",
      "+const extra = 3;",
      "diff --git a/src/old.ts b/src/old.ts",
      "deleted file mode 100644",
      "--- a/src/old.ts",
      "+++ /dev/null",
      "@@ -1,2 +0,0 @@",
      "-line one",
      "-line two",
      "diff --git a/src/before.ts b/src/after.ts",
      "similarity index 92%",
      "rename from src/before.ts",
      "rename to src/after.ts",
      "--- a/src/before.ts",
      "+++ b/src/after.ts",
      "@@ -1 +1 @@",
      "-before",
      "+after",
      "diff --git a/assets/logo.png b/assets/logo.png",
      "Binary files a/assets/logo.png and b/assets/logo.png differ",
    ].join("\n");

    const parsed = parseUnifiedDiff(diff);
    expect(parsed).toHaveLength(5);

    expect(parsed[0]).toMatchObject({
      path: "src/new.ts",
      status: "added",
      additions: 2,
      deletions: 0,
      binary: false,
    });
    expect(parsed[1]).toMatchObject({
      path: "src/app.ts",
      status: "modified",
      additions: 2,
      deletions: 1,
      binary: false,
    });
    expect(parsed[2]).toMatchObject({
      path: "src/old.ts",
      status: "deleted",
      additions: 0,
      deletions: 2,
      binary: false,
    });
    expect(parsed[3]).toMatchObject({
      path: "src/after.ts",
      oldPath: "src/before.ts",
      status: "renamed",
      additions: 1,
      deletions: 1,
    });
    expect(parsed[4]).toMatchObject({
      path: "assets/logo.png",
      status: "modified",
      binary: true,
    });
  });

  it("parses non-git copy worktree diff summaries without inventing line stats", () => {
    const diff = [
      "diff --git a/README.md b/README.md",
      "new file: README.md",
      "diff --git a/old.txt b/old.txt",
      "deleted file: old.txt",
    ].join("\n");

    const parsed = parseUnifiedDiff(diff);
    const merged = mergeCandidateFiles(["README.md", "old.txt", "extra.go"], parsed);
    expect(merged).toEqual([
      {
        path: "README.md",
        oldPath: undefined,
        status: "added",
        additions: null,
        deletions: null,
        binary: false,
        patch: "diff --git a/README.md b/README.md\nnew file: README.md",
      },
      {
        path: "old.txt",
        oldPath: undefined,
        status: "deleted",
        additions: null,
        deletions: null,
        binary: false,
        patch: "diff --git a/old.txt b/old.txt\ndeleted file: old.txt",
      },
      {
        path: "extra.go",
        status: "modified",
        additions: null,
        deletions: null,
        binary: false,
        patch: "",
      },
    ]);
    expect(summarizeFileStats(merged)).toEqual({
      additions: 0,
      deletions: 0,
      hasStats: false,
    });
  });

  it("splits file paths and parses hunk line numbers accurately", () => {
    expect(splitFilePath("web/src/components/ContextPanel.tsx")).toEqual({
      fileName: "ContextPanel.tsx",
      dirPath: "web/src/components",
    });
    expect(splitFilePath("main.go")).toEqual({
      fileName: "main.go",
      dirPath: "",
    });

    const lines = parsePatchLines(
      [
        "diff --git a/a.ts b/a.ts",
        "index 1..2 100644",
        "--- a/a.ts",
        "+++ b/a.ts",
        "@@ -4,3 +4,3 @@ function demo()",
        " const a = 1;",
        "-const b = 2;",
        "+const b = 3;",
        " return a + b;",
      ].join("\n"),
    );

    expect(lines).toEqual([
      { kind: "hunk", text: "@@ -4,3 +4,3 @@ function demo()" },
      { kind: "ctx", text: " const a = 1;", oldLine: 4, newLine: 4 },
      { kind: "del", text: "-const b = 2;", oldLine: 5 },
      { kind: "add", text: "+const b = 3;", newLine: 5 },
      { kind: "ctx", text: " return a + b;", oldLine: 6, newLine: 6 },
    ]);
  });
});
