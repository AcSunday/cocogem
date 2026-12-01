export type FileChangeStatus = "added" | "modified" | "deleted" | "renamed";

export type ParsedDiffFile = {
  path: string;
  oldPath?: string;
  status: FileChangeStatus;
  additions: number;
  deletions: number;
  binary: boolean;
  patch: string;
};

export type CandidateFileEntry = {
  path: string;
  oldPath?: string;
  status: FileChangeStatus;
  additions: number | null;
  deletions: number | null;
  binary: boolean;
  patch: string;
};

export type DiffDisplayLine = {
  kind: "meta" | "hunk" | "add" | "del" | "ctx";
  text: string;
  oldLine?: number;
  newLine?: number;
};

/** Normalizes relative workspace paths to slash-separated paths without `./`. */
export function normalizeRelativePath(value: string): string {
  const normalized = value.trim().replaceAll("\\", "/").replace(/^\.\//, "");
  return normalized;
}

/** Strips git's optional quotes and a/ or b/ prefix from diff header paths. */
function cleanGitPath(raw: string): string {
  let value = raw.trim();
  if (value.startsWith('"') && value.endsWith('"') && value.length >= 2) {
    value = value.slice(1, -1).replace(/\\(["\\])/g, "$1");
  }
  if (value.startsWith("a/") || value.startsWith("b/")) {
    value = value.slice(2);
  }
  return normalizeRelativePath(value);
}

/** Splits a relative path into emphasized file name and parent directory path. */
export function splitFilePath(relPath: string): {
  fileName: string;
  dirPath: string;
} {
  const clean = normalizeRelativePath(relPath);
  const slash = clean.lastIndexOf("/");
  if (slash === -1) {
    return { fileName: clean, dirPath: "" };
  }
  return {
    fileName: clean.slice(slash + 1),
    dirPath: clean.slice(0, slash),
  };
}

/** Parses `diff --git a/... b/...` header into fallback old/new paths. */
function parseDiffGitHeader(line: string): { oldPath: string; newPath: string } {
  const rest = line.slice("diff --git ".length).trim();
  const quoted = rest.match(/^"a\/((?:[^"\\]|\\.)+)"\s+"b\/((?:[^"\\]|\\.)+)"$/);
  if (quoted) {
    return {
      oldPath: cleanGitPath(`"${quoted[1]}"`),
      newPath: cleanGitPath(`"${quoted[2]}"`),
    };
  }
  const split = rest.indexOf(" b/");
  if (split !== -1 && rest.startsWith("a/")) {
    return {
      oldPath: cleanGitPath(rest.slice(0, split)),
      newPath: cleanGitPath(rest.slice(split + 1)),
    };
  }
  const parts = rest.split(/\s+/);
  return {
    oldPath: cleanGitPath(parts[0] ?? ""),
    newPath: cleanGitPath(parts[1] ?? parts[0] ?? ""),
  };
}

/**
 * Parses unified git diff output (and Cocogem's non-git copy diff summary) into
 * per-file entries with change status, line counts, and isolated file patches.
 */
export function parseUnifiedDiff(diffText: string): ParsedDiffFile[] {
  if (!diffText.trim()) return [];
  const lines = diffText.replace(/\r\n/g, "\n").split("\n");
  const sections: string[][] = [];
  let current: string[] | null = null;

  for (const line of lines) {
    if (line.startsWith("diff --git ")) {
      if (current) sections.push(current);
      current = [line];
    } else if (current) {
      if (line.startsWith("... (diff truncated at ")) {
        continue;
      }
      current.push(line);
    }
  }
  if (current) sections.push(current);

  const files: ParsedDiffFile[] = [];
  for (const section of sections) {
    const header = parseDiffGitHeader(section[0]);
    let oldPath = header.oldPath;
    let newPath = header.newPath;
    let status: FileChangeStatus = "modified";
    let binary = false;
    let additions = 0;
    let deletions = 0;
    let inHunk = false;

    for (let i = 1; i < section.length; i++) {
      const line = section[i];
      if (!inHunk) {
        if (line.startsWith("new file mode ") || line.startsWith("new file: ")) {
          status = "added";
        } else if (
          line.startsWith("deleted file mode ") ||
          line.startsWith("deleted file: ")
        ) {
          status = "deleted";
        } else if (line.startsWith("rename from ")) {
          status = "renamed";
          oldPath = cleanGitPath(line.slice("rename from ".length));
        } else if (line.startsWith("rename to ")) {
          status = "renamed";
          newPath = cleanGitPath(line.slice("rename to ".length));
        } else if (line.startsWith("--- ")) {
          const from = line.slice(4).trim();
          if (from === "/dev/null") {
            status = "added";
          } else {
            oldPath = cleanGitPath(from);
          }
        } else if (line.startsWith("+++ ")) {
          const to = line.slice(4).trim();
          if (to === "/dev/null") {
            status = "deleted";
          } else {
            newPath = cleanGitPath(to);
          }
        } else if (
          line.startsWith("Binary files ") ||
          line.startsWith("GIT binary patch")
        ) {
          binary = true;
        } else if (line.startsWith("@@ ")) {
          inHunk = true;
        }
        continue;
      }

      if (line.startsWith("@@ ")) {
        continue;
      }
      if (line.startsWith("+") && !line.startsWith("+++ ")) {
        additions += 1;
      } else if (line.startsWith("-") && !line.startsWith("--- ")) {
        deletions += 1;
      }
    }

    const finalPath = status === "deleted" ? oldPath || newPath : newPath || oldPath;
    if (!finalPath) continue;

    while (section.length > 1 && section[section.length - 1] === "") {
      section.pop();
    }

    files.push({
      path: finalPath,
      oldPath: status === "renamed" && oldPath !== finalPath ? oldPath : undefined,
      status,
      additions,
      deletions,
      binary,
      patch: section.join("\n"),
    });
  }

  return files;
}

/**
 * Merges server-reported changed paths with parsed unified diff stats so every
 * changed path is always listed even before or without a complete diff payload.
 */
export function mergeCandidateFiles(
  changedPaths: string[] | null | undefined,
  parsed: ParsedDiffFile[],
): CandidateFileEntry[] {
  const byPath = new Map<string, ParsedDiffFile>();
  for (const item of parsed) {
    byPath.set(normalizeRelativePath(item.path), item);
  }

  const seen = new Set<string>();
  const result: CandidateFileEntry[] = [];

  for (const rawPath of changedPaths ?? []) {
    const path = normalizeRelativePath(rawPath);
    if (!path || seen.has(path)) continue;
    seen.add(path);
    const match = byPath.get(path);
    if (match) {
      const hasLineStats =
        !match.binary &&
        (match.additions > 0 ||
          match.deletions > 0 ||
          match.patch.includes("\n@@ "));
      result.push({
        path,
        oldPath: match.oldPath,
        status: match.status,
        additions: hasLineStats ? match.additions : null,
        deletions: hasLineStats ? match.deletions : null,
        binary: match.binary,
        patch: match.patch,
      });
    } else {
      result.push({
        path,
        status: "modified",
        additions: null,
        deletions: null,
        binary: false,
        patch: "",
      });
    }
  }

  for (const item of parsed) {
    const path = normalizeRelativePath(item.path);
    if (!path || seen.has(path)) continue;
    seen.add(path);
    const hasLineStats =
      !item.binary &&
      (item.additions > 0 ||
        item.deletions > 0 ||
        item.patch.includes("\n@@ "));
    result.push({
      path,
      oldPath: item.oldPath,
      status: item.status,
      additions: hasLineStats ? item.additions : null,
      deletions: hasLineStats ? item.deletions : null,
      binary: item.binary,
      patch: item.patch,
    });
  }

  return result;
}

/**
 * Converts a single-file unified patch into display lines with old/new line
 * numbers parsed from `@@ -a,b +c,d @@` hunk headers.
 */
export function parsePatchLines(patch: string): DiffDisplayLine[] {
  if (!patch.trim()) return [];
  const rawLines = patch.replace(/\r\n/g, "\n").split("\n");
  const out: DiffDisplayLine[] = [];
  let oldLine = 0;
  let newLine = 0;
  let inHunk = false;

  for (const line of rawLines) {
    if (
      line.startsWith("diff --git ") ||
      line.startsWith("index ") ||
      line.startsWith("--- ") ||
      line.startsWith("+++ ") ||
      line.startsWith("new file mode ") ||
      line.startsWith("deleted file mode ") ||
      line.startsWith("similarity index ") ||
      line.startsWith("rename from ") ||
      line.startsWith("rename to ")
    ) {
      continue;
    }

    const hunk = line.match(/^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/);
    if (hunk) {
      oldLine = Number.parseInt(hunk[1], 10);
      newLine = Number.parseInt(hunk[2], 10);
      inHunk = true;
      out.push({ kind: "hunk", text: line });
      continue;
    }

    if (!inHunk) {
      out.push({ kind: "meta", text: line });
      continue;
    }

    if (line.startsWith("+")) {
      out.push({ kind: "add", text: line, newLine });
      newLine += 1;
    } else if (line.startsWith("-")) {
      out.push({ kind: "del", text: line, oldLine });
      oldLine += 1;
    } else if (line.startsWith("\\ No newline")) {
      out.push({ kind: "meta", text: line });
    } else {
      out.push({ kind: "ctx", text: line, oldLine, newLine });
      oldLine += 1;
      newLine += 1;
    }
  }

  return out;
}

/** Computes aggregate additions and deletions across a candidate's file entries. */
export function summarizeFileStats(files: CandidateFileEntry[]): {
  additions: number;
  deletions: number;
  hasStats: boolean;
} {
  let additions = 0;
  let deletions = 0;
  let hasStats = false;
  for (const file of files) {
    if (file.additions !== null || file.deletions !== null) {
      hasStats = true;
      additions += file.additions ?? 0;
      deletions += file.deletions ?? 0;
    }
  }
  return { additions, deletions, hasStats };
}
