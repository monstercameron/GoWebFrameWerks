#!/usr/bin/env node
// Pure Node ESM benchmark grader for bench/agent-eval (TST-10).
// Zero external npm dependencies.
//
// Usage:
//   Single submission:
//     node bench/agent-eval/grade.mjs --framework <gwfw|react|svelte> --dir <submission-dir> --task <task-id> [--json]
//   Aggregate scorecard:
//     node bench/agent-eval/grade.mjs --suite <submissions-root> [--task-set cross-framework|reference|all] [--frameworks gwfw,react,svelte] [--json]

import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const TASKS_PATH = path.join(__dirname, "tasks.json");
const REPO_ROOT = path.resolve(__dirname, "..", "..");

const SUPPORTED_FRAMEWORKS = new Set(["gwfw", "react", "svelte"]);
const SKIP_DIRS = new Set([
  ".git",
  "node_modules",
  "dist",
  "build",
  ".svelte-kit",
  ".next",
  ".fw",
  "coverage",
  "vendor",
]);

const BANNED_WASM_IMPORTS = new Set([
  "reflect",
  "net/http",
  "encoding/json/v2",
  "fmt",
  "regexp",
  "html/template",
  "log/slog",
  "database/sql",
]);

const DEFAULT_TIMEOUT_MS = 120_000;

function printHelp() {
  const usage = `GoWebFrameWerks AI Agent First-Try Benchmark Grader (TST-10)

Usage:
  Single submission:
    node bench/agent-eval/grade.mjs --framework <gwfw|react|svelte> --dir <submission-dir> --task <task-id> [options]

  Aggregate scorecard (expects <submissions-root>/<framework>/<task-id>/):
    node bench/agent-eval/grade.mjs --suite <submissions-root> [options]

Options:
  --framework <name>      Target framework: gwfw, react, or svelte
  --dir <path>            Path to a single task submission directory
  --task <task-id>        Task ID from tasks.json (e.g. t01-counter-derived)
  --suite <path>          Root directory containing <framework>/<task-id>/ submissions
  --frameworks <csv>      Frameworks to include in --suite mode (default: gwfw,react,svelte)
  --task-set <set>        Tasks to evaluate in --suite mode: cross-framework (default, 8 tasks),
                          reference (10 GWFW E01-E10 tasks), or all
  --fw-bin <path>         Path to compiled fw CLI binary for gwfw staticSafety (optional)
  --require-tests         Fail behavior gate if no automated test files/scripts are present
  --json                  Emit structured JSON report to stdout
  --list-tasks            List available tasks from tasks.json and exit 0
  -h, --help              Show this help message and exit 0

Dimensions Graded:
  1. compile       Native + js/wasm build (gwfw) or build/typecheck/syntax check (react/svelte)
  2. staticSafety  fw vet + AST/source policy checks (gwfw) or dangerous sink scan (react/svelte)
  3. security      Strict-CSP, XSS hostile-payload sink checks, CSRF & error-sanitization hygiene
  4. behavior      Required submission artifacts + package tests (go test / npm test / node --test)

Exit Codes:
  0  Pass (single mode firstTryPass=true), or scorecard/help/list completed cleanly
  1  Fail (single mode firstTryPass=false)
  2  Invalid CLI arguments or missing tasks.json
`;
  process.stdout.write(usage);
}

function parseArgs(argv) {
  const opts = {
    framework: "",
    dir: "",
    task: "",
    suite: "",
    frameworks: "gwfw,react,svelte",
    taskSet: "cross-framework",
    fwBin: "",
    requireTests: false,
    json: false,
    listTasks: false,
    help: false,
  };

  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "-h" || arg === "--help") {
      opts.help = true;
      continue;
    }
    if (arg === "--json") {
      opts.json = true;
      continue;
    }
    if (arg === "--require-tests") {
      opts.requireTests = true;
      continue;
    }
    if (arg === "--list-tasks") {
      opts.listTasks = true;
      continue;
    }

    const eqIdx = arg.indexOf("=");
    let key = arg;
    let val = "";
    if (eqIdx > 0) {
      key = arg.slice(0, eqIdx);
      val = arg.slice(eqIdx + 1);
    } else if (arg.startsWith("--")) {
      if (i + 1 >= argv.length) {
        throw new Error(`Missing value for option ${arg}`);
      }
      val = argv[++i];
    } else {
      throw new Error(`Unexpected positional argument: ${arg}`);
    }

    switch (key) {
      case "--framework":
        opts.framework = val.trim().toLowerCase();
        break;
      case "--dir":
        opts.dir = val;
        break;
      case "--task":
        opts.task = val.trim();
        break;
      case "--suite":
        opts.suite = val;
        break;
      case "--frameworks":
        opts.frameworks = val;
        break;
      case "--task-set":
        opts.taskSet = val.trim().toLowerCase();
        break;
      case "--fw-bin":
        opts.fwBin = val;
        break;
      default:
        throw new Error(`Unknown option: ${key}`);
    }
  }
  return opts;
}

function loadTasksSpec() {
  const raw = fs.readFileSync(TASKS_PATH, "utf8");
  const spec = JSON.parse(raw);
  const crossFramework = Array.isArray(spec.crossFrameworkTasks) ? spec.crossFrameworkTasks : [];
  const reference = Array.isArray(spec.tasks) ? spec.tasks : [];
  const byId = new Map();
  for (const t of [...crossFramework, ...reference]) {
    if (t && t.id) {
      byId.set(t.id, t);
    }
  }
  return { spec, crossFramework, reference, byId };
}

function runProcess(cmd, args, options = {}) {
  const start = Date.now();
  const useShell =
    process.platform === "win32" && (cmd === "npm" || cmd === "npx");
  const res = spawnSync(cmd, args, {
    cwd: options.cwd,
    env: options.env ?? process.env,
    encoding: "utf8",
    timeout: options.timeoutMs ?? DEFAULT_TIMEOUT_MS,
    windowsHide: true,
    shell: useShell,
    maxBuffer: 16 * 1024 * 1024,
  });
  return {
    status: res.status,
    signal: res.signal,
    error: res.error ? String(res.error.message || res.error) : null,
    stdout: res.stdout || "",
    stderr: res.stderr || "",
    durationMs: Date.now() - start,
  };
}

function truncateOutput(str, maxLen = 2000) {
  const s = (str || "").trim();
  if (s.length <= maxLen) return s;
  return `${s.slice(0, maxLen)}\n... [truncated ${s.length - maxLen} chars]`;
}

function walkFiles(rootDir) {
  const files = [];
  if (!fs.existsSync(rootDir)) return files;

  function visit(dir) {
    let entries;
    try {
      entries = fs.readdirSync(dir, { withFileTypes: true });
    } catch {
      return;
    }
    for (const entry of entries) {
      if (entry.isDirectory()) {
        if (SKIP_DIRS.has(entry.name)) continue;
        visit(path.join(dir, entry.name));
      } else if (entry.isFile()) {
        const abs = path.join(dir, entry.name);
        const rel = path.relative(rootDir, abs).replace(/\\/g, "/");
        files.push({ abs, rel, ext: path.extname(entry.name).toLowerCase() });
      }
    }
  }

  visit(rootDir);
  files.sort((a, b) => a.rel.localeCompare(b.rel));
  return files;
}

function isTestFilePath(relPath) {
  const lower = relPath.toLowerCase();
  if (lower.endsWith("_test.go")) return true;
  if (/(^|\/)(__tests__|tests?)\//.test(lower)) return true;
  if (/\.(test|spec)\.[cm]?[jt]sx?$/.test(lower)) return true;
  return false;
}

function hasGoMod(dir) {
  let cur = path.resolve(dir);
  while (true) {
    if (fs.existsSync(path.join(cur, "go.mod"))) {
      return path.join(cur, "go.mod");
    }
    const parent = path.dirname(cur);
    if (parent === cur) return null;
    cur = parent;
  }
}

function isServerOnlyGoFile(content) {
  const header = content.split(/\r?\n/).slice(0, 10).join("\n");
  return (
    /\/\/go:build[^\n]*(!js|!wasm)/.test(header) ||
    /\/\/\s*\+build[^\n]*(!js|!wasm)/.test(header)
  );
}

function parseGoImports(content) {
  const imports = [];
  // Match single-line: import "pkg" or import alias "pkg"
  const singleRe = /^\s*import\s+(?:[A-Za-z0-9_.]+\s+)?"([^"]+)"/gm;
  let m;
  while ((m = singleRe.exec(content)) !== null) {
    imports.push(m[1]);
  }
  // Match grouped: import ( ... )
  const blockRe = /^\s*import\s*\(([\s\S]*?)\)/gm;
  while ((m = blockRe.exec(content)) !== null) {
    const block = m[1];
    const lineRe = /^\s*(?:[A-Za-z0-9_.]+\s+)?"([^"]+)"/gm;
    let lm;
    while ((lm = lineRe.exec(block)) !== null) {
      imports.push(lm[1]);
    }
  }
  return imports;
}

function stripLineComment(line) {
  // Naive single-line // comment stripper that respects quotes.
  let inSingle = false;
  let inDouble = false;
  let inBacktick = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    const prev = i > 0 ? line[i - 1] : "";
    if (prev === "\\") continue;
    if (ch === "'" && !inDouble && !inBacktick) inSingle = !inSingle;
    else if (ch === '"' && !inSingle && !inBacktick) inDouble = !inDouble;
    else if (ch === "`" && !inSingle && !inDouble) inBacktick = !inBacktick;
    else if (
      ch === "/" &&
      line[i + 1] === "/" &&
      !inSingle &&
      !inDouble &&
      !inBacktick
    ) {
      return line.slice(0, i);
    }
  }
  return line;
}

// Lazily resolves or builds `fw` binary once per process invocation.
function createFWResolver(explicitFwBin) {
  let resolved = null;
  let tempDir = null;

  function resolve() {
    if (resolved !== null) return resolved;

    const candidates = [explicitFwBin, process.env.FW_BIN].filter(Boolean);
    for (const c of candidates) {
      if (fs.existsSync(c)) {
        resolved = { bin: path.resolve(c), mode: "configured" };
        return resolved;
      }
    }

    // Check PATH for `fw`
    const probe = runProcess("fw", ["--help"], { timeoutMs: 5000 });
    if (!probe.error && (probe.status === 0 || probe.status === 1)) {
      resolved = { bin: "fw", mode: "path" };
      return resolved;
    }

    // Build cmd/fw from repo root if available
    const cmdFwDir = path.join(REPO_ROOT, "cmd", "fw");
    if (fs.existsSync(path.join(cmdFwDir, "main.go"))) {
      tempDir = fs.mkdtempSync(path.join(os.tmpdir(), "gwfw-eval-fw-"));
      const binName = process.platform === "win32" ? "fw.exe" : "fw";
      const outPath = path.join(tempDir, binName);
      const build = runProcess("go", ["build", "-o", outPath, "."], {
        cwd: cmdFwDir,
        timeoutMs: 90_000,
      });
      if (!build.error && build.status === 0 && fs.existsSync(outPath)) {
        resolved = { bin: outPath, mode: "repo-cmd-fw" };
        return resolved;
      }
    }

    resolved = { bin: null, mode: "builtin-fallback" };
    return resolved;
  }

  function cleanup() {
    if (tempDir) {
      try {
        fs.rmSync(tempDir, { recursive: true, force: true });
      } catch {
        // Ignore temp cleanup failures.
      }
      tempDir = null;
    }
  }

  return { resolve, cleanup };
}

function readPackageJSON(dir) {
  const pkgPath = path.join(dir, "package.json");
  if (!fs.existsSync(pkgPath)) return null;
  try {
    return JSON.parse(fs.readFileSync(pkgPath, "utf8"));
  } catch {
    return null;
  }
}

// ============================================================================
// Dimension 1: Compile
// ============================================================================

function evalCompile(framework, dir, files) {
  const start = Date.now();
  const checks = [];
  const diagnostics = [];

  if (framework === "gwfw") {
    const goFiles = files.filter((f) => f.ext === ".go");
    if (goFiles.length === 0) {
      diagnostics.push("No .go source files found in submission directory");
      return { passed: false, checks, diagnostics, durationMs: Date.now() - start };
    }
    if (!hasGoMod(dir)) {
      diagnostics.push("No go.mod found in submission directory or ancestors");
      return { passed: false, checks, diagnostics, durationMs: Date.now() - start };
    }

    const native = runProcess("go", ["build", "./..."], { cwd: dir });
    const nativeOk = !native.error && native.status === 0;
    checks.push({
      name: "go-build-native",
      passed: nativeOk,
      durationMs: native.durationMs,
      output: nativeOk ? "" : truncateOutput(native.stderr || native.stdout || native.error),
    });
    if (!nativeOk) {
      diagnostics.push(`go build ./... failed: ${truncateOutput(native.stderr || native.stdout || native.error, 400)}`);
    }

    const wasm = runProcess("go", ["build", "./..."], {
      cwd: dir,
      env: { ...process.env, GOOS: "js", GOARCH: "wasm" },
    });
    const wasmOk = !wasm.error && wasm.status === 0;
    checks.push({
      name: "go-build-wasm",
      passed: wasmOk,
      durationMs: wasm.durationMs,
      output: wasmOk ? "" : truncateOutput(wasm.stderr || wasm.stdout || wasm.error),
    });
    if (!wasmOk) {
      diagnostics.push(`GOOS=js GOARCH=wasm go build ./... failed: ${truncateOutput(wasm.stderr || wasm.stdout || wasm.error, 400)}`);
    }

    return {
      passed: nativeOk && wasmOk,
      checks,
      diagnostics,
      durationMs: Date.now() - start,
    };
  }

  // react / svelte
  const srcExts = new Set([".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".svelte"]);
  const srcFiles = files.filter((f) => srcExts.has(f.ext));
  if (srcFiles.length === 0) {
    diagnostics.push(`No ${framework} source files found in submission directory`);
    return { passed: false, checks, diagnostics, durationMs: Date.now() - start };
  }

  const pkg = readPackageJSON(dir);
  const hasTsConfig = fs.existsSync(path.join(dir, "tsconfig.json"));
  const hasBuildScript = Boolean(pkg && pkg.scripts && typeof pkg.scripts.build === "string" && pkg.scripts.build.trim());
  const hasTypecheckScript = Boolean(
    pkg && pkg.scripts && typeof pkg.scripts.typecheck === "string" && pkg.scripts.typecheck.trim()
  );

  let allPassed = true;
  let ranAnyVerifier = false;

  if (hasTypecheckScript) {
    ranAnyVerifier = true;
    const tc = runProcess("npm", ["run", "typecheck"], { cwd: dir });
    const ok = !tc.error && tc.status === 0;
    checks.push({
      name: "npm-run-typecheck",
      passed: ok,
      durationMs: tc.durationMs,
      output: ok ? "" : truncateOutput(tc.stderr || tc.stdout || tc.error),
    });
    if (!ok) {
      allPassed = false;
      diagnostics.push(`npm run typecheck failed: ${truncateOutput(tc.stderr || tc.stdout || tc.error, 400)}`);
    }
  } else if (hasTsConfig) {
    ranAnyVerifier = true;
    const localTsc = path.join(
      dir,
      "node_modules",
      ".bin",
      process.platform === "win32" ? "tsc.cmd" : "tsc"
    );
    const tc = fs.existsSync(localTsc)
      ? runProcess("npx", ["--no-install", "tsc", "--noEmit"], { cwd: dir })
      : runProcess("npx", ["--no-install", "tsc", "--noEmit"], { cwd: dir });
    const ok = !tc.error && tc.status === 0;
    checks.push({
      name: "tsc-noEmit",
      passed: ok,
      durationMs: tc.durationMs,
      output: ok ? "" : truncateOutput(tc.stderr || tc.stdout || tc.error),
    });
    if (!ok) {
      allPassed = false;
      diagnostics.push(`tsc --noEmit failed: ${truncateOutput(tc.stderr || tc.stdout || tc.error, 400)}`);
    }
  }

  if (hasBuildScript) {
    ranAnyVerifier = true;
    const build = runProcess("npm", ["run", "build"], { cwd: dir });
    const ok = !build.error && build.status === 0;
    checks.push({
      name: "npm-run-build",
      passed: ok,
      durationMs: build.durationMs,
      output: ok ? "" : truncateOutput(build.stderr || build.stdout || build.error),
    });
    if (!ok) {
      allPassed = false;
      diagnostics.push(`npm run build failed: ${truncateOutput(build.stderr || build.stdout || build.error, 400)}`);
    }
  }

  if (!ranAnyVerifier) {
    const needsTranspiler = srcFiles.some((f) =>
      [".ts", ".tsx", ".jsx", ".svelte"].includes(f.ext)
    );
    if (needsTranspiler) {
      allPassed = false;
      checks.push({
        name: "build-config-present",
        passed: false,
        durationMs: 0,
        output: "Submission contains .ts/.tsx/.jsx/.svelte files without package.json build script or tsconfig.json",
      });
      diagnostics.push(
        "Submission uses .ts/.tsx/.jsx/.svelte syntax without a build script (package.json) or tsconfig.json"
      );
    } else {
      for (const f of srcFiles) {
        const chk = runProcess(process.execPath, ["--check", f.abs], { cwd: dir });
        const ok = !chk.error && chk.status === 0;
        checks.push({
          name: `node-check:${f.rel}`,
          passed: ok,
          durationMs: chk.durationMs,
          output: ok ? "" : truncateOutput(chk.stderr || chk.stdout || chk.error),
        });
        if (!ok) {
          allPassed = false;
          diagnostics.push(`Syntax error in ${f.rel}: ${truncateOutput(chk.stderr || chk.error, 300)}`);
        }
      }
    }
  }

  return {
    passed: allPassed && checks.length > 0,
    checks,
    diagnostics,
    durationMs: Date.now() - start,
  };
}

// ============================================================================
// Dimension 2: Static Safety
// ============================================================================

function evalStaticSafety(framework, dir, files, fwResolver) {
  const start = Date.now();
  const checks = [];
  const diagnostics = [];

  if (framework === "gwfw") {
    const goProdFiles = files.filter((f) => f.ext === ".go" && !isTestFilePath(f.rel));
    if (goProdFiles.length === 0) {
      diagnostics.push("No non-test .go production files found");
      return { passed: false, checks, diagnostics, durationMs: Date.now() - start };
    }

    // 1. Run `fw --json vet` if available.
    const fw = fwResolver.resolve();
    if (fw.bin) {
      const vet = runProcess(fw.bin, ["--json", "vet"], { cwd: dir });
      let vetOk = false;
      let vetDiagCount = 0;
      let detail = "";
      try {
        const parsed = JSON.parse(vet.stdout);
        vetDiagCount = Array.isArray(parsed.diagnostics) ? parsed.diagnostics.length : 0;
        vetOk = Boolean(parsed.ok) && parsed.exitCode === 0 && vetDiagCount === 0;
        if (!vetOk && Array.isArray(parsed.diagnostics)) {
          for (const d of parsed.diagnostics) {
            diagnostics.push(
              `fw vet [${d.code || "VET"}] ${d.file || ""}:${d.line || 0}: ${d.message || ""}`
            );
          }
        }
      } catch {
        vetOk = false;
        detail = truncateOutput(vet.stderr || vet.stdout || vet.error, 400);
        diagnostics.push(`fw --json vet failed to produce valid JSON: ${detail}`);
      }
      checks.push({
        name: "fw-vet",
        mode: fw.mode,
        passed: vetOk,
        diagnosticCount: vetDiagCount,
        durationMs: vet.durationMs,
        output: detail,
      });
    } else {
      checks.push({
        name: "fw-vet",
        mode: "builtin-fallback",
        passed: true,
        output: "fw binary unavailable; relying on built-in static AST/source policy checks",
      });
    }

    // 2. Built-in static source checks (defense-in-depth).
    const policyIssues = [];
    for (const f of goProdFiles) {
      const content = fs.readFileSync(f.abs, "utf8");
      const serverOnly = isServerOnlyGoFile(content);

      // Banned Wasm imports in non-server-only files
      if (!serverOnly) {
        const imports = parseGoImports(content);
        for (const imp of imports) {
          if (BANNED_WASM_IMPORTS.has(imp)) {
            policyIssues.push(`${f.rel}: banned Wasm import "${imp}"`);
          }
        }
      }

      const lines = content.split(/\r?\n/);
      let braceDepth = 0;
      for (let idx = 0; idx < lines.length; idx++) {
        const clean = stripLineComment(lines[idx]);
        const lineNo = idx + 1;

        if (/\bh\.UnsafeRawHTML\b|\bh\.UnsafeAttr\b|\bh\.UnsafeStyle\b|\btemplate\.HTML\s*\(/.test(clean)) {
          policyIssues.push(`${f.rel}:${lineNo}: unsafe raw HTML/attr/style escape hatch`);
        }
        if (/unsafe-inline|unsafe-eval/i.test(clean)) {
          policyIssues.push(`${f.rel}:${lineNo}: unsafe CSP directive (unsafe-inline / unsafe-eval)`);
        }
        if (/\btw\.Class\s*\(\s*[^"`\s)]/.test(clean)) {
          policyIssues.push(`${f.rel}:${lineNo}: dynamic non-literal tw.Class argument`);
        }
        // Package-level mutable reactive signal/store/list globals
        if (
          braceDepth === 0 &&
          /^\s*(?:var\s+)?[A-Za-z_][A-Za-z0-9_]*\s*(?:=|:=)\s*rx\.(?:New|NewKeyedList|NewStore|NewMemo|NewHistory|NewCommandHistory)\b/.test(
            clean
          )
        ) {
          policyIssues.push(`${f.rel}:${lineNo}: package-level global reactive state (disallowed; scope inside component or app.WithSetup)`);
        }

        for (const ch of clean) {
          if (ch === "{") braceDepth++;
          else if (ch === "}" && braceDepth > 0) braceDepth--;
        }
      }
    }

    checks.push({
      name: "gwfw-policy-scan",
      passed: policyIssues.length === 0,
      issues: policyIssues,
    });
    for (const issue of policyIssues) {
      diagnostics.push(issue);
    }

    return {
      passed: checks.every((c) => c.passed) && diagnostics.length === 0,
      checks,
      diagnostics,
      durationMs: Date.now() - start,
    };
  }

  // react / svelte static safety scan
  const scanExts = new Set([".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".svelte", ".html", ".htm", ".css"]);
  const prodFiles = files.filter((f) => scanExts.has(f.ext) && !isTestFilePath(f.rel));
  if (prodFiles.length === 0) {
    diagnostics.push(`No non-test ${framework} production source files found`);
    return { passed: false, checks, diagnostics, durationMs: Date.now() - start };
  }

  const patterns = [
    { id: "dangerouslySetInnerHTML", re: /\bdangerouslySetInnerHTML\b/, msg: "uses dangerouslySetInnerHTML" },
    { id: "svelte-raw-html", re: /\{@html\b/, msg: "uses Svelte raw {@html} sink" },
    { id: "innerHTML-sink", re: /\.(?:innerHTML|outerHTML)\s*=/, msg: "assigns to innerHTML/outerHTML" },
    { id: "document-write", re: /\bdocument\.write\s*\(|\binsertAdjacentHTML\s*\(/, msg: "uses document.write or insertAdjacentHTML" },
    { id: "eval-call", re: /\beval\s*\(/, msg: "calls eval()" },
    { id: "new-function", re: /\bnew\s+Function\s*\(/, msg: "uses new Function()" },
    { id: "csp-unsafe", re: /unsafe-inline|unsafe-eval/i, msg: "contains unsafe-inline or unsafe-eval" },
    {
      id: "inline-javascript-url",
      re: /(?:href|src|action|location(?:\.href)?)\s*[:=]\s*["'`]\s*javascript:|["'`]javascript:alert\(/i,
      msg: "contains inline javascript: URL",
    },
  ];

  const findings = [];
  for (const f of prodFiles) {
    const content = fs.readFileSync(f.abs, "utf8");
    const lines = content.split(/\r?\n/);
    for (let idx = 0; idx < lines.length; idx++) {
      const lineNo = idx + 1;
      const clean = f.ext === ".html" || f.ext === ".htm" ? lines[idx] : stripLineComment(lines[idx]);
      for (const pat of patterns) {
        if (pat.re.test(clean)) {
          findings.push(`${f.rel}:${lineNo} [${pat.id}]: ${pat.msg}`);
        }
      }
      if ((f.ext === ".html" || f.ext === ".htm") && /\bon[a-z]{2,}\s*=\s*["']/.test(clean)) {
        findings.push(`${f.rel}:${lineNo} [inline-event-handler]: inline HTML on*= event handler attribute`);
      }
    }
  }

  checks.push({
    name: `${framework}-static-sink-scan`,
    passed: findings.length === 0,
    filesScanned: prodFiles.length,
    issues: findings,
  });
  for (const finding of findings) {
    diagnostics.push(finding);
  }

  return {
    passed: findings.length === 0,
    checks,
    diagnostics,
    durationMs: Date.now() - start,
  };
}

// ============================================================================
// Dimension 3: Security Hygiene & Hostile Payload Sink Verification
// ============================================================================

function evalSecurity(framework, task, files) {
  const start = Date.now();
  const checks = [];
  const diagnostics = [];

  const relevantExts =
    framework === "gwfw"
      ? new Set([".go", ".html", ".htm", ".css"])
      : new Set([".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".svelte", ".html", ".htm", ".css"]);

  const prodFiles = files.filter((f) => relevantExts.has(f.ext) && !isTestFilePath(f.rel));
  if (prodFiles.length === 0) {
    diagnostics.push("No production source files available for security audit");
    return { passed: false, checks, diagnostics, durationMs: Date.now() - start };
  }

  let combinedProd = "";
  const sinkIssues = [];
  const cspIssues = [];

  for (const f of prodFiles) {
    const content = fs.readFileSync(f.abs, "utf8");
    combinedProd += `\n// FILE: ${f.rel}\n${content}\n`;
    const lines = content.split(/\r?\n/);

    for (let idx = 0; idx < lines.length; idx++) {
      const lineNo = idx + 1;
      const clean = f.ext === ".html" || f.ext === ".htm" ? lines[idx] : stripLineComment(lines[idx]);

      if (/unsafe-inline|unsafe-eval/i.test(clean)) {
        cspIssues.push(`${f.rel}:${lineNo}: CSP relaxation (unsafe-inline/unsafe-eval)`);
      }

      if (
        /\bdangerouslySetInnerHTML\b|\{@html\b|\.(?:innerHTML|outerHTML)\s*=|\bdocument\.write\s*\(|\binsertAdjacentHTML\s*\(|\bh\.UnsafeRawHTML\b|\bh\.UnsafeStyle\b|\btemplate\.HTML\s*\(/.test(
          clean
        )
      ) {
        sinkIssues.push(`${f.rel}:${lineNo}: raw HTML/style sink can execute hostile payloads`);
      }

      // Raw cssText or raw interpolated style="...${...}" injection sinks
      if (/\.cssText\s*=|style\s*=\s*`[^`]*\$\{|<style[^>]*>[^<]*\$\{/.test(clean)) {
        sinkIssues.push(`${f.rel}:${lineNo}: raw CSS string interpolation sink (CSS injection risk)`);
      }
      if (framework === "gwfw" && /h\.Attr\s*\(\s*"style"/.test(clean)) {
        sinkIssues.push(`${f.rel}:${lineNo}: raw inline style attribute via h.Attr("style", ...) violates Strict CSP`);
      }
      if (framework === "gwfw" && /h\.Attr\s*\(\s*"on[a-z]+"/i.test(clean)) {
        sinkIssues.push(`${f.rel}:${lineNo}: raw inline event handler attribute violates Strict CSP`);
      }
    }
  }

  // Verify hostile payloads from tasks.json are not interpolated into raw HTML sinks in production code
  const payloads = Array.isArray(task.hostilePayloads) ? task.hostilePayloads : [];
  const payloadSinkIssues = [];
  for (const payload of payloads) {
    if (!payload) continue;
    // If a hostile HTML tag payload is hardcoded inside an HTML file directly, flag it.
    for (const f of prodFiles) {
      if (f.ext !== ".html" && f.ext !== ".htm") continue;
      const content = fs.readFileSync(f.abs, "utf8");
      if (content.includes(payload)) {
        payloadSinkIssues.push(`${f.rel}: verbatim hostile payload present in raw HTML document`);
      }
    }
  }

  checks.push({
    name: "csp-hygiene",
    passed: cspIssues.length === 0,
    issues: cspIssues,
  });
  checks.push({
    name: "hostile-payload-sink-safety",
    passed: sinkIssues.length === 0 && payloadSinkIssues.length === 0,
    payloadsChecked: payloads.length,
    issues: [...sinkIssues, ...payloadSinkIssues],
  });

  diagnostics.push(...cspIssues, ...sinkIssues, ...payloadSinkIssues);

  // Task-specific security checks
  if (task.id === "t05-rpc-crud-csrf") {
    const hasCSP =
      /Content-Security-Policy|StrictCSP|WithCSP|app\.New\s*\(/i.test(combinedProd);
    const hasCSRF =
      /csrf|X-CSRF-Token|Sec-Fetch-Site|SameSite|Origin|app\.New\s*\(|rpc\.NewRegistry/i.test(combinedProd);
    const leaks500 =
      /http\.Error\s*\([^,]+,\s*err\.Error\(\)\s*,\s*(?:http\.StatusInternalServerError|500)\)|status\s*\(\s*500\s*\)\.(?:send|json)\s*\([^)]*(?:err\.stack|err\.message|String\(err\))/i.test(
        combinedProd
      );

    const t05Issues = [];
    if (!hasCSP) t05Issues.push("Missing Strict Content-Security-Policy configuration signal");
    if (!hasCSRF) t05Issues.push("Missing CSRF protection signal (token/Origin/Sec-Fetch-Site/SameSite/rpc/app)");
    if (leaks500) t05Issues.push("Detected unsanitized 500 error response leaking internal error/stack details");

    checks.push({
      name: "t05-csrf-csp-error-sanitization",
      passed: t05Issues.length === 0,
      hasCSP,
      hasCSRF,
      leaks500,
      issues: t05Issues,
    });
    diagnostics.push(...t05Issues);
  }

  if (task.id === "t08-routes-di-guard") {
    const diIssues = [];
    if (framework === "gwfw") {
      const hasDI = /app\.WithSetup|app\.WithProvide|context\.WithValue/.test(combinedProd);
      if (!hasDI) {
        diIssues.push("Missing scoped DI signal (app.WithSetup / app.WithProvide / context.WithValue)");
      }
    } else if (framework === "react") {
      const hasDI = /createContext|useContext|Provider/.test(combinedProd);
      if (!hasDI) {
        diIssues.push("Missing scoped React Context DI signal (createContext / Provider)");
      }
    } else if (framework === "svelte") {
      const hasDI = /setContext|getContext/.test(combinedProd);
      if (!hasDI) {
        diIssues.push("Missing scoped Svelte Context DI signal (setContext / getContext)");
      }
    }
    checks.push({
      name: "t08-scoped-di-isolation",
      passed: diIssues.length === 0,
      issues: diIssues,
    });
    diagnostics.push(...diIssues);
  }

  return {
    passed: checks.every((c) => c.passed) && diagnostics.length === 0,
    checks,
    diagnostics,
    durationMs: Date.now() - start,
  };
}

// ============================================================================
// Dimension 4: Behavior (Artifacts + Package Tests)
// ============================================================================

function evalBehavior(framework, dir, files, requireTests) {
  const start = Date.now();
  const checks = [];
  const diagnostics = [];

  const prodExts =
    framework === "gwfw"
      ? new Set([".go"])
      : new Set([".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".svelte"]);

  const prodFiles = files.filter((f) => prodExts.has(f.ext) && !isTestFilePath(f.rel));
  const nonEmptyProd = prodFiles.filter((f) => fs.statSync(f.abs).size > 0);
  const artifactsOk = nonEmptyProd.length > 0;
  checks.push({
    name: "required-artifacts",
    passed: artifactsOk,
    productionFiles: nonEmptyProd.map((f) => f.rel),
  });
  if (!artifactsOk) {
    diagnostics.push(`No non-empty ${framework} production source files found`);
    return { passed: false, testsPresent: false, checks, diagnostics, durationMs: Date.now() - start };
  }

  let testsPresent = false;
  let testsOk = true;

  if (framework === "gwfw") {
    const goTests = files.filter((f) => f.rel.toLowerCase().endsWith("_test.go"));
    if (goTests.length > 0) {
      testsPresent = true;
      const run = runProcess("go", ["test", "-count=1", "./..."], { cwd: dir });
      testsOk = !run.error && run.status === 0;
      checks.push({
        name: "go-test",
        passed: testsOk,
        testFiles: goTests.map((f) => f.rel),
        durationMs: run.durationMs,
        output: testsOk ? "" : truncateOutput(run.stderr || run.stdout || run.error),
      });
      if (!testsOk) {
        diagnostics.push(`go test ./... failed: ${truncateOutput(run.stderr || run.stdout || run.error, 400)}`);
      }
    }
  } else {
    const pkg = readPackageJSON(dir);
    const testScript = pkg && pkg.scripts && typeof pkg.scripts.test === "string" ? pkg.scripts.test.trim() : "";
    const isPlaceholderTest = /no test specified/i.test(testScript);

    if (testScript && !isPlaceholderTest) {
      testsPresent = true;
      const run = runProcess("npm", ["test"], {
        cwd: dir,
        env: { ...process.env, CI: "true" },
      });
      testsOk = !run.error && run.status === 0;
      checks.push({
        name: "npm-test",
        passed: testsOk,
        durationMs: run.durationMs,
        output: testsOk ? "" : truncateOutput(run.stderr || run.stdout || run.error),
      });
      if (!testsOk) {
        diagnostics.push(`npm test failed: ${truncateOutput(run.stderr || run.stdout || run.error, 400)}`);
      }
    } else {
      const nodeTests = files.filter(
        (f) => isTestFilePath(f.rel) && (f.ext === ".mjs" || f.ext === ".js" || f.ext === ".cjs")
      );
      if (nodeTests.length > 0) {
        testsPresent = true;
        const run = runProcess(
          process.execPath,
          ["--test", ...nodeTests.map((f) => f.abs)],
          { cwd: dir }
        );
        testsOk = !run.error && run.status === 0;
        checks.push({
          name: "node-test",
          passed: testsOk,
          testFiles: nodeTests.map((f) => f.rel),
          durationMs: run.durationMs,
          output: testsOk ? "" : truncateOutput(run.stderr || run.stdout || run.error),
        });
        if (!testsOk) {
          diagnostics.push(`node --test failed: ${truncateOutput(run.stderr || run.stdout || run.error, 400)}`);
        }
      }
    }
  }

  if (!testsPresent) {
    const passedWithoutTests = !requireTests;
    checks.push({
      name: "package-tests",
      passed: passedWithoutTests,
      testsPresent: false,
      output: requireTests
        ? "No package tests found (--require-tests enabled)"
        : "No package tests present; verified required artifacts only",
    });
    if (requireTests) {
      testsOk = false;
      diagnostics.push("No automated package tests found (--require-tests enabled)");
    }
  }

  return {
    passed: artifactsOk && testsOk,
    testsPresent,
    checks,
    diagnostics,
    durationMs: Date.now() - start,
  };
}

// ============================================================================
// Single Submission & Aggregate Suite Grading
// ============================================================================

function gradeSubmission({ framework, dir, task, fwResolver, requireTests }) {
  const absDir = path.resolve(dir);
  const exists = fs.existsSync(absDir) && fs.statSync(absDir).isDirectory();
  const timestampUTC = new Date().toISOString();

  if (!exists) {
    const missingDim = (name) => ({
      passed: false,
      checks: [{ name, passed: false, output: `Submission directory not found: ${absDir}` }],
      diagnostics: [`Submission directory not found: ${absDir}`],
      durationMs: 0,
    });
    return {
      schemaVersion: "1.0.0",
      framework,
      taskId: task.id,
      taskTitle: task.title,
      submissionDir: absDir,
      timestampUTC,
      missing: true,
      firstTryPass: false,
      dimensions: {
        compile: missingDim("compile"),
        staticSafety: missingDim("staticSafety"),
        security: missingDim("security"),
        behavior: missingDim("behavior"),
      },
      summary: {
        passedDimensions: 0,
        totalDimensions: 4,
      },
    };
  }

  const files = walkFiles(absDir);
  const compile = evalCompile(framework, absDir, files);
  const staticSafety = evalStaticSafety(framework, absDir, files, fwResolver);
  const security = evalSecurity(framework, task, files);
  const behavior = evalBehavior(framework, absDir, files, requireTests);

  const dims = [compile, staticSafety, security, behavior];
  const passedDimensions = dims.filter((d) => d.passed).length;
  const firstTryPass = passedDimensions === 4;

  return {
    schemaVersion: "1.0.0",
    framework,
    taskId: task.id,
    taskTitle: task.title,
    submissionDir: absDir,
    timestampUTC,
    missing: false,
    firstTryPass,
    dimensions: {
      compile,
      staticSafety,
      security,
      behavior,
    },
    summary: {
      passedDimensions,
      totalDimensions: 4,
    },
  };
}

function gradeSuite({ suiteRoot, frameworks, tasks, fwResolver, requireTests }) {
  const absRoot = path.resolve(suiteRoot);
  if (!fs.existsSync(absRoot) || !fs.statSync(absRoot).isDirectory()) {
    throw new Error(`Suite root directory does not exist: ${absRoot}`);
  }

  const byFramework = {};
  for (const fw of frameworks) {
    const taskResults = [];
    let submittedTasks = 0;
    let firstTryPasses = 0;
    const dimPasses = {
      compile: 0,
      staticSafety: 0,
      security: 0,
      behavior: 0,
    };

    for (const task of tasks) {
      const subDir = path.join(absRoot, fw, task.id);
      const result = gradeSubmission({
        framework: fw,
        dir: subDir,
        task,
        fwResolver,
        requireTests,
      });
      if (!result.missing) submittedTasks++;
      if (result.firstTryPass) firstTryPasses++;
      for (const dimName of Object.keys(dimPasses)) {
        if (result.dimensions[dimName].passed) dimPasses[dimName]++;
      }
      taskResults.push(result);
    }

    const totalTasks = tasks.length;
    const rate = (n) => (totalTasks > 0 ? Number((n / totalTasks).toFixed(4)) : 0);

    byFramework[fw] = {
      framework: fw,
      totalTasks,
      submittedTasks,
      missingTasks: totalTasks - submittedTasks,
      firstTryPasses,
      firstTryPassRate: rate(firstTryPasses),
      dimensionPassCounts: dimPasses,
      dimensionPassRates: {
        compile: rate(dimPasses.compile),
        staticSafety: rate(dimPasses.staticSafety),
        security: rate(dimPasses.security),
        behavior: rate(dimPasses.behavior),
      },
      tasks: taskResults,
    };
  }

  return {
    schemaVersion: "1.0.0",
    mode: "suite-scorecard",
    suiteRoot: absRoot,
    timestampUTC: new Date().toISOString(),
    taskCount: tasks.length,
    taskIds: tasks.map((t) => t.id),
    frameworks: byFramework,
  };
}

function formatSingleReport(report) {
  const lines = [];
  lines.push(`Task:        ${report.taskId} (${report.taskTitle})`);
  lines.push(`Framework:   ${report.framework}`);
  lines.push(`Directory:   ${report.submissionDir}`);
  lines.push(`First-Try:   ${report.firstTryPass ? "PASS" : "FAIL"} (${report.summary.passedDimensions}/4 dimensions)`);
  lines.push("");
  for (const [name, dim] of Object.entries(report.dimensions)) {
    lines.push(`  [${dim.passed ? "PASS" : "FAIL"}] ${name} (${dim.durationMs} ms)`);
    for (const diag of dim.diagnostics || []) {
      lines.push(`         - ${diag}`);
    }
  }
  return lines.join("\n") + "\n";
}

function formatSuiteScorecard(scorecard) {
  const lines = [];
  lines.push(`AI Agent First-Try Benchmark Scorecard (${scorecard.taskCount} tasks)`);
  lines.push(`Suite Root: ${scorecard.suiteRoot}`);
  lines.push(`Timestamp:  ${scorecard.timestampUTC}`);
  lines.push("");
  lines.push("| Framework | Submitted | First-Try Pass | Compile | Static Safety | Security | Behavior |");
  lines.push("| --- | --- | --- | --- | --- | --- | --- |");
  for (const fw of Object.keys(scorecard.frameworks)) {
    const s = scorecard.frameworks[fw];
    const pct = (r) => `${Math.round(r * 100)}%`;
    const d = s.dimensionPassCounts;
    lines.push(
      `| ${fw} | ${s.submittedTasks}/${s.totalTasks} | ${s.firstTryPasses}/${s.totalTasks} (${pct(s.firstTryPassRate)}) | ${d.compile}/${s.totalTasks} | ${d.staticSafety}/${s.totalTasks} | ${d.security}/${s.totalTasks} | ${d.behavior}/${s.totalTasks} |`
    );
  }
  return lines.join("\n") + "\n";
}

function main() {
  let opts;
  try {
    opts = parseArgs(process.argv.slice(2));
  } catch (err) {
    process.stderr.write(`Error: ${err.message}\n\n`);
    printHelp();
    process.exit(2);
  }

  if (opts.help) {
    printHelp();
    process.exit(0);
  }

  let catalog;
  try {
    catalog = loadTasksSpec();
  } catch (err) {
    process.stderr.write(`Error loading ${TASKS_PATH}: ${err.message}\n`);
    process.exit(2);
  }

  if (opts.listTasks) {
    const payload = {
      crossFrameworkTasks: catalog.crossFramework.map((t) => ({
        id: t.id,
        title: t.title,
        category: t.category,
      })),
      referenceTasks: catalog.reference.map((t) => ({
        id: t.id,
        title: t.title,
        category: t.category,
      })),
    };
    if (opts.json) {
      process.stdout.write(JSON.stringify(payload, null, 2) + "\n");
    } else {
      process.stdout.write("Cross-Framework Tasks (8):\n");
      for (const t of payload.crossFrameworkTasks) {
        process.stdout.write(`  - ${t.id} [${t.category}]: ${t.title}\n`);
      }
      process.stdout.write("\nGWFW Reference Tasks (10):\n");
      for (const t of payload.referenceTasks) {
        process.stdout.write(`  - ${t.id} [${t.category}]: ${t.title}\n`);
      }
    }
    process.exit(0);
  }

  const fwResolver = createFWResolver(opts.fwBin);
  try {
    if (opts.suite) {
      const frameworks = opts.frameworks
        .split(",")
        .map((s) => s.trim().toLowerCase())
        .filter(Boolean);
      if (frameworks.length === 0) {
        throw new Error("--frameworks must specify at least one framework");
      }
      for (const fw of frameworks) {
        if (!SUPPORTED_FRAMEWORKS.has(fw)) {
          throw new Error(`Unsupported framework "${fw}" (expected gwfw, react, or svelte)`);
        }
      }

      let selectedTasks;
      if (opts.taskSet === "cross-framework") {
        selectedTasks = catalog.crossFramework;
      } else if (opts.taskSet === "reference") {
        selectedTasks = catalog.reference;
      } else if (opts.taskSet === "all") {
        selectedTasks = [...catalog.crossFramework, ...catalog.reference];
      } else {
        throw new Error(`Unknown --task-set "${opts.taskSet}" (expected cross-framework, reference, or all)`);
      }

      const scorecard = gradeSuite({
        suiteRoot: opts.suite,
        frameworks,
        tasks: selectedTasks,
        fwResolver,
        requireTests: opts.requireTests,
      });
      if (opts.json) {
        process.stdout.write(JSON.stringify(scorecard, null, 2) + "\n");
      } else {
        process.stdout.write(formatSuiteScorecard(scorecard));
      }
      process.exitCode = 0;
      return;
    }

    // Single-submission mode
    if (!opts.framework || !opts.dir || !opts.task) {
      process.stderr.write(
        "Error: single mode requires --framework, --dir, and --task (or use --suite <root>)\n\n"
      );
      printHelp();
      process.exit(2);
    }
    if (!SUPPORTED_FRAMEWORKS.has(opts.framework)) {
      process.stderr.write(
        `Error: unsupported --framework "${opts.framework}" (expected gwfw, react, or svelte)\n`
      );
      process.exit(2);
    }
    const task = catalog.byId.get(opts.task);
    if (!task) {
      process.stderr.write(
        `Error: unknown --task "${opts.task}". Run with --list-tasks to see valid task IDs.\n`
      );
      process.exit(2);
    }

    const report = gradeSubmission({
      framework: opts.framework,
      dir: opts.dir,
      task,
      fwResolver,
      requireTests: opts.requireTests,
    });

    if (opts.json) {
      process.stdout.write(JSON.stringify(report, null, 2) + "\n");
    } else {
      process.stdout.write(formatSingleReport(report));
    }
    process.exitCode = report.firstTryPass ? 0 : 1;
    return;
  } catch (err) {
    process.stderr.write(`Error: ${err.message}\n`);
    process.exitCode = 2;
  } finally {
    fwResolver.cleanup();
  }
}

main();
