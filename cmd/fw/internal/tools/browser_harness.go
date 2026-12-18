package tools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// ErrMissingDependency indicates a required external runtime dependency (such as
// Node.js or Chromium) was not found on the local machine.
var ErrMissingDependency = errors.New("missing external runtime dependency")

// BrowserTestOptions configures the bundled browser test runner (`fw test --browser`).
type BrowserTestOptions struct {
	URL     string        `json:"url,omitempty"`
	Script  string        `json:"script,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`
}

// BrowserHarnessJS returns the bundled zero-dependency ESM browser test harness
// written to a temporary directory and exposed via FW_HARNESS_PATH (and preloaded
// onto globalThis.fwHarness) during `fw test --browser`.
func BrowserHarnessJS() string {
	return `// GoWebFrameWerks bundled browser test harness (fw test --browser).
// Zero external npm dependencies; compatible with Playwright Page and CDP clients.

const DISALLOWED_HOOK_NAMES = new Set(["__proto__", "constructor", "prototype"]);

async function evalInPage(page, fn, arg) {
  if (page && typeof page.evaluate === "function") {
    return await page.evaluate(fn, arg);
  }
  if (page && typeof page.evalAsync === "function") {
    const expr = "(" + fn.toString() + ")(" + JSON.stringify(arg) + ")";
    return await page.evalAsync(expr);
  }
  if (page && typeof page.send === "function") {
    const expr = "(" + fn.toString() + ")(" + JSON.stringify(arg) + ")";
    const res = await page.send("Runtime.evaluate", {
      expression: expr,
      awaitPromise: true,
      returnByValue: true
    });
    if (res && res.exceptionDetails) {
      const desc =
        (res.exceptionDetails.exception && res.exceptionDetails.exception.description) ||
        res.exceptionDetails.text ||
        "Runtime.evaluate failed";
      throw new Error(desc);
    }
    return res && res.result ? res.result.value : undefined;
  }
  throw new TypeError(
    "fw browser harness: page must implement evaluate(fn, arg), evalAsync(expr), or send('Runtime.evaluate', ...)"
  );
}

/**
 * Safely invokes an exposed Go hook (window.__FW_EXPOSED__[name] or window[name])
 * and returns its resolved value.
 */
export async function seed(page, name, payload) {
  if (typeof name !== "string" || !name.trim()) {
    throw new TypeError("seed(page, name, payload): hook name must be a non-empty string");
  }
  const hookName = name.trim();
  if (DISALLOWED_HOOK_NAMES.has(hookName) || hookName in Object.prototype) {
    throw new TypeError('seed(page, name, payload): disallowed hook name "' + hookName + '"');
  }

  const outcome = await evalInPage(
    page,
    async ({ hookName: targetName, hasPayload, data }) => {
      const win = typeof window !== "undefined" ? window : globalThis;
      const exposed =
        win && win.__FW_EXPOSED__ && typeof win.__FW_EXPOSED__ === "object"
          ? win.__FW_EXPOSED__
          : null;
      let fn = null;
      if (
        exposed &&
        Object.prototype.hasOwnProperty.call(exposed, targetName) &&
        typeof exposed[targetName] === "function"
      ) {
        fn = exposed[targetName];
      } else if (
        win &&
        Object.prototype.hasOwnProperty.call(win, targetName) &&
        typeof win[targetName] === "function"
      ) {
        fn = win[targetName];
      }
      if (!fn) {
        return {
          ok: false,
          error: 'Exposed Go hook "' + targetName + '" not found on window.__FW_EXPOSED__ or window'
        };
      }
      try {
        const value = hasPayload ? await fn(data) : await fn();
        return { ok: true, value };
      } catch (err) {
        return {
          ok: false,
          error: err instanceof Error ? err.message : String(err)
        };
      }
    },
    { hookName, hasPayload: arguments.length >= 3 && payload !== undefined, data: payload }
  );

  if (!outcome || !outcome.ok) {
    throw new Error((outcome && outcome.error) || 'seed("' + hookName + '") failed');
  }
  return outcome.value;
}

/**
 * Waits for DOM mutation quiescence (idleMs) followed by ` + "`frames`" + ` consecutive
 * requestAnimationFrame ticks, bounded by timeoutMs.
 */
export async function waitForStable(page, options = {}) {
  const frames = Math.max(1, Number(options && options.frames !== undefined ? options.frames : 2) || 2);
  const idleMs = Math.max(0, Number(options && options.idleMs !== undefined ? options.idleMs : 50));
  const timeoutMs = Math.max(1, Number(options && options.timeoutMs !== undefined ? options.timeoutMs : 5000) || 5000);

  return await evalInPage(
    page,
    ({ frames: targetFrames, idleMs: targetIdleMs, timeoutMs: targetTimeoutMs }) => {
      return new Promise((resolve, reject) => {
        const startTime = Date.now();
        let settled = false;
        let mutations = 0;
        let idleTimer = null;
        let rafToken = null;
        let rafPending = false;
        let observer = null;

        const scheduleFrame =
          typeof requestAnimationFrame === "function"
            ? (cb) => requestAnimationFrame(cb)
            : (cb) => setTimeout(cb, 16);
        const cancelFrame =
          typeof cancelAnimationFrame === "function"
            ? (id) => cancelAnimationFrame(id)
            : (id) => clearTimeout(id);

        const cleanup = () => {
          if (idleTimer !== null) {
            clearTimeout(idleTimer);
            idleTimer = null;
          }
          if (rafToken !== null) {
            cancelFrame(rafToken);
            rafToken = null;
          }
          rafPending = false;
          if (observer) {
            try {
              observer.disconnect();
            } catch {}
            observer = null;
          }
        };

        const timeoutTimer = setTimeout(() => {
          if (settled) return;
          settled = true;
          cleanup();
          reject(new Error("waitForStable timed out after " + targetTimeoutMs + "ms"));
        }, targetTimeoutMs);

        const finish = () => {
          if (settled) return;
          settled = true;
          clearTimeout(timeoutTimer);
          cleanup();
          resolve({
            stable: true,
            frames: targetFrames,
            idleMs: targetIdleMs,
            mutations,
            elapsedMs: Date.now() - startTime
          });
        };

        const runFrames = (remaining) => {
          if (settled) return;
          if (remaining <= 0) {
            finish();
            return;
          }
          rafPending = true;
          rafToken = scheduleFrame(() => {
            rafToken = null;
            if (settled || !rafPending) return;
            runFrames(remaining - 1);
          });
        };

        const scheduleIdle = () => {
          if (settled) return;
          if (idleTimer !== null) {
            clearTimeout(idleTimer);
            idleTimer = null;
          }
          if (rafToken !== null) {
            cancelFrame(rafToken);
            rafToken = null;
          }
          rafPending = false;
          idleTimer = setTimeout(() => {
            idleTimer = null;
            runFrames(targetFrames);
          }, targetIdleMs);
        };

        const root =
          typeof document !== "undefined"
            ? document.documentElement || document.body
            : null;
        if (typeof MutationObserver === "function" && root) {
          observer = new MutationObserver((records) => {
            mutations += records ? records.length : 1;
            scheduleIdle();
          });
          observer.observe(root, {
            childList: true,
            subtree: true,
            attributes: true,
            characterData: true
          });
        }

        scheduleIdle();
      });
    },
    { frames, idleMs, timeoutMs }
  );
}

const FW_EXIT_INSTALL_SCRIPT = [
  "(() => {",
  "  if (typeof window === 'undefined' || window.__FW_HARNESS_EXIT_HOOKED__) return;",
  "  window.__FW_HARNESS_EXIT_HOOKED__ = true;",
  "  window.__FW_EXIT_EVENTS__ = window.__FW_EXIT_EVENTS__ || [];",
  "  window.addEventListener('fw:exit', (ev) => {",
  "    const detail = ev && ev.detail !== undefined ? ev.detail : null;",
  "    window.__FW_EXIT_EVENTS__.push(detail);",
  "    let msg = 'wasm runtime exited';",
  "    try {",
  "      msg = typeof detail === 'string' ? detail : JSON.stringify(detail);",
  "    } catch {}",
  "    console.error('[fw:exit] ' + msg);",
  "  });",
  "})();"
].join("\n");

/**
 * Attaches listeners for pageerror, console errors, and fw:exit window events,
 * returning { errors, assertNoErrors(), dispose() }.
 */
export function createErrorCollector(page) {
  const errors = [];
  const cleanups = [];

  const pushError = (source, message, detail) => {
    const entry = { source, message: String(message || "unknown error") };
    if (detail !== undefined) {
      entry.detail = detail;
    }
    errors.push(entry);
  };

  const formatFwExit = (ev) => {
    const detail = ev && typeof ev === "object" && "detail" in ev ? ev.detail : ev;
    if (typeof detail === "string" && detail) return detail;
    if (detail === undefined || detail === null) return "wasm runtime exited";
    try {
      return JSON.stringify(detail);
    } catch {
      return String(detail);
    }
  };

  const onPageError = (err) => {
    const msg = err && typeof err === "object" && err.message ? err.message : String(err);
    pushError("pageerror", msg);
  };

  const onConsole = (msg) => {
    const msgType =
      msg && typeof msg.type === "function"
        ? msg.type()
        : msg && typeof msg.type === "string"
        ? msg.type
        : "";
    if (msgType !== "error") return;
    const text =
      msg && typeof msg.text === "function"
        ? msg.text()
        : msg && msg.text !== undefined
        ? String(msg.text)
        : String(msg);
    if (text.startsWith("[fw:exit]")) {
      pushError("fw:exit", text.replace(/^\[fw:exit\]\s*/, "") || "wasm runtime exited");
      return;
    }
    pushError("console", text);
  };

  const onFwExit = (ev) => {
    pushError("fw:exit", formatFwExit(ev));
  };

  const onCdpException = (params) => {
    const desc =
      (params &&
        params.exceptionDetails &&
        params.exceptionDetails.exception &&
        params.exceptionDetails.exception.description) ||
      (params && params.exceptionDetails && params.exceptionDetails.text) ||
      "uncaught page exception";
    pushError("pageerror", desc);
  };

  const onCdpConsole = (params) => {
    if (!params || params.type !== "error") return;
    const text = (params.args || [])
      .map((a) => (a && a.value !== undefined ? a.value : a && a.description !== undefined ? a.description : ""))
      .join(" ")
      .trim();
    if (text.startsWith("[fw:exit]")) {
      pushError("fw:exit", text.replace(/^\[fw:exit\]\s*/, "") || "wasm runtime exited");
      return;
    }
    pushError("console", text || "console.error");
  };

  const bindOn = (event, handler) => {
    if (!page || typeof page.on !== "function") return;
    page.on(event, handler);
    cleanups.push(() => {
      if (typeof page.off === "function") {
        page.off(event, handler);
      } else if (typeof page.removeListener === "function") {
        page.removeListener(event, handler);
      }
    });
  };

  bindOn("pageerror", onPageError);
  bindOn("console", onConsole);
  bindOn("fw:exit", onFwExit);
  bindOn("Runtime.exceptionThrown", onCdpException);
  bindOn("Runtime.consoleAPICalled", onCdpConsole);

  if (page && typeof page.addEventListener === "function") {
    page.addEventListener("fw:exit", onFwExit);
    cleanups.push(() => {
      if (typeof page.removeEventListener === "function") {
        page.removeEventListener("fw:exit", onFwExit);
      }
    });
  }

  // Install fw:exit bridge inside the page context for Playwright or CDP targets.
  if (page && typeof page.addInitScript === "function") {
    try {
      Promise.resolve(page.addInitScript(FW_EXIT_INSTALL_SCRIPT)).catch(() => {});
    } catch {}
  }
  if (page && typeof page.send === "function") {
    try {
      Promise.resolve(
        page.send("Page.addScriptToEvaluateOnNewDocument", { source: FW_EXIT_INSTALL_SCRIPT })
      ).catch(() => {});
      Promise.resolve(
        page.send("Runtime.evaluate", { expression: FW_EXIT_INSTALL_SCRIPT })
      ).catch(() => {});
    } catch {}
  } else if (page && typeof page.evaluate === "function" && typeof page.addEventListener !== "function") {
    try {
      Promise.resolve(
        page.evaluate(() => {
          if (typeof window === "undefined" || window.__FW_HARNESS_EXIT_HOOKED__) return;
          window.__FW_HARNESS_EXIT_HOOKED__ = true;
          window.__FW_EXIT_EVENTS__ = window.__FW_EXIT_EVENTS__ || [];
          window.addEventListener("fw:exit", (ev) => {
            const detail = ev && ev.detail !== undefined ? ev.detail : null;
            window.__FW_EXIT_EVENTS__.push(detail);
            let msg = "wasm runtime exited";
            try {
              msg = typeof detail === "string" ? detail : JSON.stringify(detail);
            } catch {}
            console.error("[fw:exit] " + msg);
          });
        })
      ).catch(() => {});
    } catch {}
  }

  function assertNoErrors() {
    if (errors.length === 0) return true;
    const summary = errors.map((e) => "- [" + e.source + "] " + e.message).join("\n");
    const err = new Error("Expected 0 browser errors, captured " + errors.length + ":\n" + summary);
    err.browserErrors = errors.slice();
    throw err;
  }

  function dispose() {
    while (cleanups.length > 0) {
      const fn = cleanups.pop();
      try {
        fn();
      } catch {}
    }
  }

  return { errors, assertNoErrors, dispose };
}

/**
 * Collects JS heap (performance.memory), DOM node count, and Go heap/goroutine
 * metrics (window.__FW_SOAK_MEM__ and/or window.__FW_DEVTOOLS__.memory()).
 */
export async function collectMetrics(page) {
  return await evalInPage(page, () => {
    const win = typeof window !== "undefined" ? window : globalThis;
    const perf = typeof performance !== "undefined" ? performance : win && win.performance;
    const mem = perf && perf.memory ? perf.memory : null;
    const doc = typeof document !== "undefined" ? document : win && win.document;

    let domNodes = 0;
    if (doc && typeof doc.querySelectorAll === "function") {
      domNodes = doc.querySelectorAll("*").length;
    }

    let goHeapAllocBytes = null;
    let goHeapSysBytes = null;
    let goroutines = null;
    let numGC = null;
    let wasmLinearBytes = null;

    const readNum = (obj, key) => {
      if (!obj || typeof obj !== "object") return null;
      const v = Number(obj[key]);
      return Number.isFinite(v) ? v : null;
    };

    if (win && typeof win.__FW_SOAK_MEM__ === "function") {
      try {
        const raw = win.__FW_SOAK_MEM__();
        if (raw && typeof raw === "object") {
          const alloc = readNum(raw, "heapAllocBytes");
          const sys = readNum(raw, "heapSysBytes");
          const gc = readNum(raw, "numGC");
          const gr = readNum(raw, "goroutines");
          if (alloc !== null) goHeapAllocBytes = alloc;
          if (sys !== null) goHeapSysBytes = sys;
          if (gc !== null) numGC = gc;
          if (gr !== null) goroutines = gr;
        }
      } catch {}
    }

    if (win && win.__FW_DEVTOOLS__ && typeof win.__FW_DEVTOOLS__.memory === "function") {
      try {
        const raw = win.__FW_DEVTOOLS__.memory();
        if (raw && typeof raw === "object") {
          const alloc = readNum(raw, "heapAllocBytes");
          const sys = readNum(raw, "heapSysBytes");
          const gc = readNum(raw, "numGC");
          const gr = readNum(raw, "goroutines");
          const lin = readNum(raw, "wasmLinearBytes");
          if (goHeapAllocBytes === null && alloc !== null) goHeapAllocBytes = alloc;
          if (goHeapSysBytes === null && sys !== null) goHeapSysBytes = sys;
          if (numGC === null && gc !== null) numGC = gc;
          if (goroutines === null && gr !== null) goroutines = gr;
          if (lin !== null) wasmLinearBytes = lin;
        }
      } catch {}
    }

    return {
      jsHeapUsedBytes: mem ? Number(mem.usedJSHeapSize) || 0 : null,
      jsHeapTotalBytes: mem ? Number(mem.totalJSHeapSize) || 0 : null,
      jsHeapLimitBytes: mem ? Number(mem.jsHeapSizeLimit) || 0 : null,
      domNodes,
      goHeapAllocBytes,
      goHeapSysBytes,
      goroutines,
      numGC,
      wasmLinearBytes
    };
  });
}

export default {
  seed,
  waitForStable,
  createErrorCollector,
  collectMetrics
};
`
}

// FindChromiumBinary locates a local Chromium, Chrome, or Edge executable.
// Returns an empty string if none is found.
func FindChromiumBinary() string {
	if envBin := strings.TrimSpace(os.Getenv("CHROME_BIN")); envBin != "" {
		if info, err := os.Stat(envBin); err == nil && !info.IsDir() {
			return envBin
		}
	}

	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "chrome", "msedge"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}

	// Playwright browser cache directories across Windows/Linux/macOS.
	var roots []string
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		roots = append(roots, filepath.Join(la, "ms-playwright"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(
			roots,
			filepath.Join(home, ".cache", "ms-playwright"),
			filepath.Join(home, "Library", "Caches", "ms-playwright"),
		)
	}
	playwrightGlobs := []string{
		filepath.Join("chromium-*", "chrome-*", "chrome.exe"),
		filepath.Join("chromium-*", "chrome-*", "chrome"),
		filepath.Join("chromium-*", "chrome-mac*", "Chromium.app", "Contents", "MacOS", "Chromium"),
		filepath.Join("chromium_headless_shell-*", "chrome-headless-shell-*", "chrome-headless-shell.exe"),
		filepath.Join("chromium_headless_shell-*", "chrome-headless-shell-*", "chrome-headless-shell"),
	}
	for _, root := range roots {
		for _, pattern := range playwrightGlobs {
			matches, _ := filepath.Glob(filepath.Join(root, pattern))
			sort.Sort(sort.Reverse(sort.StringSlice(matches)))
			for _, m := range matches {
				if info, err := os.Stat(m); err == nil && !info.IsDir() {
					return m
				}
			}
		}
	}

	var osCandidates []string
	switch runtime.GOOS {
	case "windows":
		osCandidates = []string{
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		}
	case "darwin":
		osCandidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
	default:
		osCandidates = []string{
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/usr/bin/google-chrome",
			"/usr/bin/microsoft-edge",
		}
	}
	for _, p := range osCandidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// RunBrowserTests executes user `.mjs` browser test scripts (defaulting to
// `./tests/browser/*.test.mjs` or `opts.Script`) with Node.js and the bundled
// browser harness exposed via `FW_HARNESS_PATH` and preloaded automatically.
func RunBrowserTests(ctx context.Context, projectDir string, cfg config.Config, opts BrowserTestOptions) LaneResult {
	_ = cfg
	start := time.Now()

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		return LaneResult{
			Lane:    "browser",
			OK:      true,
			Skipped: true,
			Note:    "node not found in PATH; install Node.js 22+ to run fw test --browser",
		}
	}

	scripts, skipNote, diagErr := discoverBrowserTestScripts(projectDir, opts.Script)
	if diagErr != nil {
		return LaneResult{
			Lane: "browser",
			OK:   false,
			Diagnostics: []diag.Diagnostic{{
				Code:     "FW-TEST-BROWSER",
				Severity: "error",
				Message:  diagErr.Error(),
				Hint:     "Verify --script points to an existing .mjs file or create ./tests/browser/*.test.mjs.",
			}},
		}
	}
	if skipNote != "" {
		return LaneResult{
			Lane:    "browser",
			OK:      true,
			Skipped: true,
			Note:    skipNote,
		}
	}

	chromiumBin := FindChromiumBinary()
	if chromiumBin == "" && os.Getenv("FW_BROWSER_ALLOW_NO_CHROMIUM") != "1" {
		return LaneResult{
			Lane:    "browser",
			OK:      true,
			Skipped: true,
			Note:    "Chromium/Chrome/Edge not found (set CHROME_BIN or install Chromium/Playwright to run browser tests)",
		}
	}

	tmpDir, err := os.MkdirTemp("", "fw-browser-harness-*")
	if err != nil {
		return LaneResult{
			Lane: "browser",
			OK:   false,
			Diagnostics: []diag.Diagnostic{{
				Code:     "FW-TEST-BROWSER",
				Severity: "error",
				Message:  fmt.Sprintf("create temp dir for browser harness: %v", err),
			}},
		}
	}
	defer os.RemoveAll(tmpDir)

	harnessPath := filepath.Join(tmpDir, "fw-harness.mjs")
	if err := os.WriteFile(harnessPath, []byte(BrowserHarnessJS()), 0o600); err != nil {
		return LaneResult{
			Lane: "browser",
			OK:   false,
			Diagnostics: []diag.Diagnostic{{
				Code:     "FW-TEST-BROWSER",
				Severity: "error",
				Message:  fmt.Sprintf("write browser harness: %v", err),
			}},
		}
	}

	harnessURL := pathToFileURL(harnessPath)
	preloadSrc := fmt.Sprintf(`import * as fwHarness from %q;
globalThis.__FW_HARNESS__ = fwHarness;
globalThis.fwHarness = fwHarness;
if (typeof globalThis.seed === "undefined") globalThis.seed = fwHarness.seed;
if (typeof globalThis.waitForStable === "undefined") globalThis.waitForStable = fwHarness.waitForStable;
if (typeof globalThis.createErrorCollector === "undefined") globalThis.createErrorCollector = fwHarness.createErrorCollector;
if (typeof globalThis.collectMetrics === "undefined") globalThis.collectMetrics = fwHarness.collectMetrics;
`, harnessURL)
	preloadPath := filepath.Join(tmpDir, "fw-preload.mjs")
	if err := os.WriteFile(preloadPath, []byte(preloadSrc), 0o600); err != nil {
		return LaneResult{
			Lane: "browser",
			OK:   false,
			Diagnostics: []diag.Diagnostic{{
				Code:     "FW-TEST-BROWSER",
				Severity: "error",
				Message:  fmt.Sprintf("write browser harness preload: %v", err),
			}},
		}
	}
	preloadURL := pathToFileURL(preloadPath)

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}

	baseEnv := append([]string{}, os.Environ()...)
	baseEnv = append(baseEnv,
		"FW_HARNESS_PATH="+harnessPath,
		"FW_HARNESS_URL="+harnessURL,
	)
	if opts.URL != "" {
		baseEnv = append(baseEnv, "FW_TEST_URL="+opts.URL)
	}
	if chromiumBin != "" && strings.TrimSpace(os.Getenv("CHROME_BIN")) == "" {
		baseEnv = append(baseEnv, "CHROME_BIN="+chromiumBin)
	}

	var sum diag.TestSummary
	var diags []diag.Diagnostic
	for _, script := range scripts {
		runCtx, cancel := context.WithTimeout(ctx, timeout)
		cmd := exec.CommandContext(runCtx, nodeBin, "--import", preloadURL, script)
		cmd.Dir = projectDir
		cmd.Env = baseEnv
		out, runErr := cmd.CombinedOutput()
		timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded)
		cancel()

		relScript := script
		if projectDir != "" {
			if r, relErr := filepath.Rel(projectDir, script); relErr == nil {
				relScript = filepath.ToSlash(r)
			}
		}

		if runErr != nil {
			sum.Failed++
			code := "FW-TEST-BROWSER"
			msg := compactBrowserOutput(string(out))
			if timedOut {
				code = "FW-TEST-TIMEOUT"
				if msg != "" {
					msg = fmt.Sprintf("browser test timed out after %s: %s", timeout, msg)
				} else {
					msg = fmt.Sprintf("browser test timed out after %s", timeout)
				}
			} else if msg == "" {
				msg = runErr.Error()
			}
			diags = append(diags, diag.Diagnostic{
				Code:     code,
				Severity: "error",
				File:     relScript,
				Message:  msg,
				Hint:     fmt.Sprintf("Re-run `fw test --browser --script %s` to inspect full output.", relScript),
			})
			continue
		}
		sum.Passed++
	}
	sum.Elapsed = time.Since(start).Seconds()

	return LaneResult{
		Lane:        "browser",
		OK:          sum.Failed == 0,
		Summary:     sum,
		Diagnostics: diags,
	}
}

func discoverBrowserTestScripts(projectDir, explicitScript string) (scripts []string, skipNote string, err error) {
	if strings.TrimSpace(explicitScript) != "" {
		target := explicitScript
		if !filepath.IsAbs(target) && projectDir != "" {
			target = filepath.Join(projectDir, target)
		}
		info, statErr := os.Stat(target)
		if statErr != nil {
			return nil, "", fmt.Errorf("browser test script %q not found: %w", explicitScript, statErr)
		}
		if info.IsDir() {
			return nil, "", fmt.Errorf("browser test script %q is a directory, expected a .mjs file", explicitScript)
		}
		return []string{target}, "", nil
	}

	pattern := filepath.Join(projectDir, "tests", "browser", "*.test.mjs")
	matches, globErr := filepath.Glob(pattern)
	if globErr != nil {
		return nil, "", fmt.Errorf("discover browser tests: %w", globErr)
	}
	sort.Strings(matches)
	if len(matches) == 0 {
		return nil, "no browser test scripts found matching ./tests/browser/*.test.mjs (pass --script <file.mjs> to run a specific test)", nil
	}
	return matches, "", nil
}

func pathToFileURL(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	slashed := filepath.ToSlash(abs)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	return (&url.URL{Scheme: "file", Path: slashed}).String()
}

func compactBrowserOutput(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	if len(lines) > 8 {
		lines = lines[len(lines)-8:]
	}
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.Join(lines, " | ")
}
