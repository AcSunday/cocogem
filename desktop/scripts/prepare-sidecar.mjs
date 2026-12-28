import { execFileSync } from "node:child_process";
import { cpSync, existsSync, mkdirSync, rmSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const desktopDir = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "..",
);
const repoRoot = path.resolve(desktopDir, "..");
const webDir = path.join(repoRoot, "web");
const webDist = path.join(webDir, "dist");
const tauriDir = path.join(desktopDir, "src-tauri");
const binariesDir = path.join(tauriDir, "binaries");
const resourcesWebDir = path.join(tauriDir, "resources", "web");

const skipWeb = process.argv.includes("--skip-web");

function detectTargetTriple() {
  if (process.env.TAURI_ENV_TARGET_TRIPLE) {
    return process.env.TAURI_ENV_TARGET_TRIPLE;
  }
  const archMap = { arm64: "aarch64", x64: "x86_64" };
  const rustArch = archMap[process.arch];
  if (!rustArch) {
    throw new Error(`Unsupported host arch: ${process.arch}`);
  }
  if (process.platform === "darwin") return `${rustArch}-apple-darwin`;
  if (process.platform === "linux") return `${rustArch}-unknown-linux-gnu`;
  if (process.platform === "win32") return `${rustArch}-pc-windows-msvc`;
  throw new Error(`Unsupported host platform: ${process.platform}`);
}

function goTargetForTriple(triple) {
  if (triple === "aarch64-apple-darwin") return { goos: "darwin", goarch: "arm64" };
  if (triple === "x86_64-apple-darwin") return { goos: "darwin", goarch: "amd64" };
  if (triple === "aarch64-unknown-linux-gnu") return { goos: "linux", goarch: "arm64" };
  if (triple === "x86_64-unknown-linux-gnu") return { goos: "linux", goarch: "amd64" };
  if (triple === "x86_64-pc-windows-msvc") return { goos: "windows", goarch: "amd64" };
  if (triple === "aarch64-pc-windows-msvc") return { goos: "windows", goarch: "arm64" };
  throw new Error(`Unsupported Tauri target triple: ${triple}`);
}

function main() {
  const triple = detectTargetTriple();
  const { goos, goarch } = goTargetForTriple(triple);

  if (!skipWeb || !existsSync(path.join(webDist, "index.html"))) {
    console.log("[prepare-sidecar] Building web/dist...");
    execFileSync("npm", ["run", "build"], {
      cwd: webDir,
      stdio: "inherit",
    });
  }

  mkdirSync(binariesDir, { recursive: true });
  const ext = goos === "windows" ? ".exe" : "";
  const outBinary = path.join(binariesDir, `cocogem-server-${triple}${ext}`);
  console.log(`[prepare-sidecar] Building ${outBinary} (${goos}/${goarch})...`);
  execFileSync(
    "go",
    ["build", "-trimpath", "-ldflags=-s -w", "-o", outBinary, "./cmd/cocogem-server"],
    {
      cwd: repoRoot,
      stdio: "inherit",
      env: {
        ...process.env,
        CGO_ENABLED: "0",
        GOOS: goos,
        GOARCH: goarch,
      },
    },
  );

  // Ad-hoc sign the sidecar binary on macOS so Apple Silicon never SIGKILLs it
  // when running standalone or before Tauri bundles it. Skip if a real Apple
  // Developer ID signing identity is configured (Tauri will sign it instead).
  const signingIdentity = process.env.APPLE_SIGNING_IDENTITY?.trim() ?? "";
  if (
    goos === "darwin" &&
    process.platform === "darwin" &&
    (signingIdentity === "" || signingIdentity === "-")
  ) {
    console.log("[prepare-sidecar] Ad-hoc signing sidecar binary...");
    execFileSync("codesign", ["--force", "--sign", "-", outBinary], {
      stdio: "inherit",
    });
  }

  rmSync(resourcesWebDir, { recursive: true, force: true });
  mkdirSync(resourcesWebDir, { recursive: true });
  cpSync(webDist, resourcesWebDir, {
    recursive: true,
    filter: (src) => path.basename(src) !== ".DS_Store",
  });
  console.log(`[prepare-sidecar] Staged web assets into ${resourcesWebDir}`);
}

main();
