import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

function walk(dir: string): string[] {
  const out: string[] = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      out.push(...walk(full));
    } else if (/\.(ts|tsx)$/.test(entry.name) && !/\.test\.(ts|tsx)$/.test(entry.name)) {
      out.push(full);
    }
  }
  return out;
}

describe("web/src/api boundary", () => {
  it("forbids bare api(...) calls outside web/src/api", () => {
    const srcRoot = path.resolve(import.meta.dirname, "..");
    const apiRoot = path.resolve(import.meta.dirname);
    const bareApiPattern = /\bapi(\s*<[^>]*>)?\s*\(/;
    const violations: string[] = [];

    for (const file of walk(srcRoot)) {
      if (file.startsWith(apiRoot + path.sep)) continue;
      const content = readFileSync(file, "utf8");
      const lines = content.split("\n");
      lines.forEach((line, idx) => {
        if (bareApiPattern.test(line)) {
          violations.push(`${path.relative(srcRoot, file)}:${idx + 1}: ${line.trim()}`);
        }
      });
    }

    expect(violations).toEqual([]);
  });
});
