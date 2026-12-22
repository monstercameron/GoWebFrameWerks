#!/usr/bin/env node
// Zero-dependency headless Chromium smoke test for examples 01-14.
// Launches each example via `go run ./examples/<dir>/server`, verifies:
//   1. Strict CSP header is emitted and 0 securitypolicyviolation events occur.
//   2. The Wasm client loads (HTTP 200, application/wasm) and hydrates.
//   3. Zero uncaught exceptions and zero console.error messages occur.
//   4. Two distinct real user interactions mutate the DOM as expected.
//
// Usage:
//   node examples/smoke.mjs          # run all 14 examples
//   node examples/smoke.mjs 01 14    # run selected examples by prefix

import { spawn, execFileSync } from "node:child_process";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..");

const CSP_LISTENER_SCRIPT = `
  window.__fwCSPViolations = [];
  document.addEventListener("securitypolicyviolation", (e) => {
    window.__fwCSPViolations.push({
      violatedDirective: e.violatedDirective,
      effectiveDirective: e.effectiveDirective,
      blockedURI: e.blockedURI
    });
  });
`;

// Track active child processes and temp directories so failure paths and
// interrupts always terminate Chromium/servers and remove temporary profiles.
const activeResources = new Set();

function registerCleanup(cleanupFn) {
  activeResources.add(cleanupFn);
  return () => {
    if (!activeResources.has(cleanupFn)) return;
    activeResources.delete(cleanupFn);
    try { cleanupFn(); } catch {}
  };
}

function cleanupAllActive() {
  for (const fn of [...activeResources]) {
    activeResources.delete(fn);
    try { fn(); } catch {}
  }
}

for (const sig of ["SIGINT", "SIGTERM"]) {
  process.on(sig, () => {
    cleanupAllActive();
    process.exit(130);
  });
}
// Every exit path (a watchdog or an uncaught error included) kills what is still
// running and deletes its profile and temp directories.
process.on("exit", cleanupAllActive);

// removeDir deletes dir after its owner has been killed. Windows keeps a browser
// profile locked until the whole process tree is gone, hence the retries.
function removeDir(dir) {
  try { fs.rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }); } catch {}
}

// Single ready-wait hook so switching to the upcoming post-hydration marker is
// a one-line change.
const ERROR_OUTPUT_RE = /\b(error|exception|panic|failed)\b|FW-[A-Z0-9-]+/i;

function assertCleanText(label, text) {
  const s = String(text ?? "").trim();
  if (!s) {
    throw new Error(`${label} is empty`);
  }
  if (ERROR_OUTPUT_RE.test(s)) {
    throw new Error(`${label} contains error text: ${s}`);
  }
  return s;
}

function assertMatches(label, text, re) {
  const s = String(text ?? "").trim();
  if (!s) {
    throw new Error(`${label} is empty`);
  }
  if (ERROR_OUTPUT_RE.test(s)) {
    throw new Error(`${label} contains error text: ${s}`);
  }
  if (!re.test(s)) {
    throw new Error(`${label} did not match ${re}: got ${JSON.stringify(s)}`);
  }
  return s;
}

// waitForAppReady blocks until the framework reports that the first mount has
// hydrated and flushed its initial effects (window.__FW_WASM_READY__, set in
// app/app_runtime_wasm.go). It waits on that marker rather than a fixed delay, so a slow
// machine gets the full budget and a fast one does not wait. A timeout names the
// example so the failing page is identifiable in the report.
async function waitForAppReady(pageCDP, exampleDir) {
  try {
    await pageCDP.waitFor(`Boolean(window.__FW_LOADER__ && window.__FW_LOADER__.module)`, 20000);
    await pageCDP.waitFor(`window.__FW_WASM_READY__ === true`, 20000);
  } catch (err) {
    throw new Error(`${exampleDir}: app never reported __FW_WASM_READY__: ${err.message}`);
  }
  await pageCDP.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
}

async function setInputValue(ctx, selector, value) {
  return ctx.evalAsync(`(() => {
    const el = document.querySelector(${JSON.stringify(selector)});
    if (!el) throw new Error("missing input: " + ${JSON.stringify(selector)});
    const proto = el.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
    if (setter) setter.call(el, ${JSON.stringify(value)});
    else el.value = ${JSON.stringify(value)};
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
    return true;
  })()`);
}

async function setSelectValue(ctx, selector, value) {
  return ctx.evalAsync(`(() => {
    const el = document.querySelector(${JSON.stringify(selector)});
    if (!el) throw new Error("missing select: " + ${JSON.stringify(selector)});
    el.value = ${JSON.stringify(value)};
    el.dispatchEvent(new Event("change", { bubbles: true }));
    return true;
  })()`);
}

async function setChecked(ctx, selector, checked) {
  return ctx.evalAsync(`(() => {
    const el = document.querySelector(${JSON.stringify(selector)});
    if (!el) throw new Error("missing checkbox: " + ${JSON.stringify(selector)});
    el.checked = ${JSON.stringify(Boolean(checked))};
    el.dispatchEvent(new Event("change", { bubbles: true }));
    return true;
  })()`);
}

async function clickEl(ctx, selector) {
  return ctx.evalAsync(`(() => {
    const el = document.querySelector(${JSON.stringify(selector)});
    if (!el) throw new Error("missing element: " + ${JSON.stringify(selector)});
    el.click();
    return true;
  })()`);
}

async function submitForm(ctx, selector) {
  return ctx.evalAsync(`(() => {
    const form = document.querySelector(${JSON.stringify(selector)});
    if (!form) throw new Error("missing form: " + ${JSON.stringify(selector)});
    if (typeof form.requestSubmit === "function") form.requestSubmit();
    else form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    return true;
  })()`);
}

const EXAMPLES = [
  {
    id: "01",
    dir: "01-counter",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector("#inc") && !!document.querySelector("#reset")`);
      const before = assertMatches("count(before)", await ctx.evalAsync(`document.querySelector("#count").textContent.trim()`), /^0$/);
      await clickEl(ctx, "#inc");
      await ctx.waitFor(`document.querySelector("#count").textContent.trim() === "1"`);
      const doubled = assertMatches("doubled", await ctx.evalAsync(`document.querySelector("#doubled").textContent.trim()`), /^2$/);
      await clickEl(ctx, "#reset");
      await ctx.waitFor(`document.querySelector("#count").textContent.trim() === "0" && document.querySelector("#doubled").textContent.trim() === "0"`);
      return `inc ${before}->1 (doubled=${doubled}), reset->0`;
    }
  },
  {
    id: "02",
    dir: "02-todo-typed-css",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="todo-form"] input')`);
      const beforeText = assertMatches("total-count(before)", await ctx.evalAsync(`document.querySelector('[data-testid="total-count"]').textContent.trim()`), /^(\d+)\s+total$/);
      const beforeN = Number(beforeText.match(/^(\d+)/)[1]);
      await setInputValue(ctx, '[data-testid="todo-form"] input', "Smoke todo");
      await submitForm(ctx, '[data-testid="todo-form"]');
      const wantAfter = `${beforeN + 1} total`;
      await ctx.waitFor(`
        Boolean(document.querySelector('[data-testid="todo-list"]')?.textContent?.includes("Smoke todo")) &&
        document.querySelector('[data-testid="total-count"]')?.textContent?.trim() === ${JSON.stringify(wantAfter)}
      `);
      assertCleanText("todo-list", await ctx.evalAsync(`document.querySelector('[data-testid="todo-list"]').textContent`));
      await clickEl(ctx, '[data-testid="filter-completed"]');
      await ctx.waitFor(`!document.querySelector('[data-testid="todo-list"]')?.textContent?.includes("Smoke todo")`);
      return `added (${beforeText}->${wantAfter}), completed filter hid active todo`;
    }
  },
  {
    id: "03",
    dir: "03-forms-validation",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="submit-btn"]')`);
      await clickEl(ctx, '[data-testid="submit-btn"]');
      await ctx.waitFor(`document.querySelector('[data-testid="error-name"]')?.textContent?.trim() === "name is required"`);

      await setInputValue(ctx, 'input[name="name"]', "Alice Gopher");
      await setInputValue(ctx, 'input[name="email"]', "alice@example.com");
      await setInputValue(ctx, 'input[name="password"]', "SuperSecret99!");
      await setInputValue(ctx, 'input[name="age"]', "30");
      await setSelectValue(ctx, 'select[name="role"]', "developer");
      await setChecked(ctx, 'input[name="terms"]', true);
      await clickEl(ctx, '[data-testid="submit-btn"]');
      await ctx.waitFor(`
        document.querySelectorAll('[data-testid^="error-"]').length === 0 &&
        Boolean(document.querySelector('[data-testid="form-status"]')?.textContent?.trim())
      `);
      const status = assertMatches(
        "form-status",
        await ctx.evalAsync(`document.querySelector('[data-testid="form-status"]').textContent.trim()`),
        /saved.*Alice Gopher/i
      );
      return `error="name is required", fixed submit="${status}"`;
    }
  },
  {
    id: "04",
    dir: "04-i18n-rtl-dashboard",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="locale-ar"]') && !!document.querySelector('[data-testid="alerts-inc"]')`);
      const dirBefore = assertMatches("dir(before)", await ctx.evalAsync(`document.querySelector('[data-testid="dashboard-root"]').getAttribute("dir")`), /^(ltr|rtl)$/);
      await clickEl(ctx, '[data-testid="locale-ar"]');
      await ctx.waitFor(`
        document.querySelector('[data-testid="dashboard-root"]').getAttribute("dir") === "rtl" &&
        document.querySelector('[data-testid="dir-value"]')?.textContent?.trim() === "rtl"
      `);
      const alertsBefore = assertCleanText("alerts-plural(before)", await ctx.evalAsync(`document.querySelector('[data-testid="alerts-plural"]').textContent`));
      await clickEl(ctx, '[data-testid="alerts-inc"]');
      await ctx.waitFor(`document.querySelector('[data-testid="alerts-plural"]').textContent.trim() !== ${JSON.stringify(alertsBefore)}`);
      const alertsAfter = assertCleanText("alerts-plural(after)", await ctx.evalAsync(`document.querySelector('[data-testid="alerts-plural"]').textContent`));
      return `dir ${dirBefore}->rtl, alerts "${alertsBefore}"->"${alertsAfter}"`;
    }
  },
  {
    id: "05",
    dir: "05-router-layouts-guards",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('a[href="/items/42?sort=asc"]')`);
      const startPath = await ctx.evalAsync(`location.pathname`);
      await clickEl(ctx, 'a[href="/items/42?sort=asc"]');
      await ctx.waitFor(`location.pathname === "/items/42" && Boolean(document.querySelector("main")?.textContent?.includes("42"))`);
      assertCleanText("item main", await ctx.evalAsync(`document.querySelector("main").textContent`));
      await ctx.evalAsync(`history.back()`);
      await ctx.waitFor(`location.pathname === ${JSON.stringify(startPath)}`);
      assertCleanText("home main", await ctx.evalAsync(`document.querySelector("main").textContent`));
      return `route ${startPath}->/items/42->back(${startPath})`;
    }
  },
  {
    id: "06",
    dir: "06-fullstack-rpc-ssr",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('input[placeholder="Write a post..."]')`);
      // The feed must be on screen before the form is used: a refetch issued while the first
      // load is still in flight races it, and the page text alone cannot tell the two apart.
      await ctx.waitFor(`document.querySelectorAll("ul li").length >= 2`);
      await setInputValue(ctx, 'input[placeholder="Author"]', "smoke");
      await setInputValue(ctx, 'input[placeholder="Write a post..."]', "Hello from smoke");
      await submitForm(ctx, "form");
      try {
        await ctx.waitFor(`
          /Created post p-\\d+/.test(document.body.textContent) &&
          Boolean(document.querySelector("ul")?.textContent?.includes("smoke: Hello from smoke"))
        `);
      } catch (err) {
        // The generic page snapshot stops before the feed, so name the feed itself.
        const feed = await ctx.evalAsync(`JSON.stringify([...document.querySelectorAll("ul li")].map((li) => li.textContent))`);
        throw new Error(`${err.message}; feed items: ${feed}`);
      }
      assertCleanText("feed list", await ctx.evalAsync(`document.querySelector("ul").textContent`));
      await clickEl(ctx, 'header button[type="button"]');
      await ctx.waitFor(`
        document.querySelector('header button[type="button"]')?.textContent?.includes("Theme: Dark") &&
        document.querySelector('[data-theme]')?.getAttribute("data-theme") === "dark"
      `);
      return `CreatePost refetched feed ("smoke: Hello from smoke") + theme->Dark`;
    }
  },
  {
    id: "07",
    dir: "07-animations-flip-virtual",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="toggle-drawer-btn"]') && !!document.querySelector('[data-testid="flip-add-btn"]')`);
      const existedBefore = await ctx.evalAsync(`!!document.querySelector('[data-testid="presence-drawer"]')`);
      await clickEl(ctx, '[data-testid="toggle-drawer-btn"]');
      await ctx.waitFor(`Boolean(document.querySelector('[data-testid="presence-drawer"]')) !== ${existedBefore}`);
      assertCleanText("presence-drawer", await ctx.evalAsync(`document.querySelector('[data-testid="presence-drawer"]').textContent`));
      const countBeforeText = assertMatches("flip-count(before)", await ctx.evalAsync(`document.querySelector('[data-testid="flip-count"]').textContent.trim()`), /^(\d+)\s+cards?$/);
      const countBefore = Number(countBeforeText.match(/^(\d+)/)[1]);
      await clickEl(ctx, '[data-testid="flip-add-btn"]');
      const wantAfter = `${countBefore + 1} cards`;
      await ctx.waitFor(`document.querySelector('[data-testid="flip-count"]')?.textContent?.trim() === ${JSON.stringify(wantAfter)}`);
      return `drawer ${existedBefore}->${!existedBefore}, flip-count ${countBeforeText}->${wantAfter}`;
    }
  },
  {
    id: "08",
    dir: "08-offline-pwa-idb",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="save-note"]') && !!document.querySelector('[data-testid="theme-toggle"]')`);
      await ctx.send("Network.emulateNetworkConditions", {
        offline: true,
        latency: 0,
        downloadThroughput: -1,
        uploadThroughput: -1
      });
      try {
        await setInputValue(ctx, '[data-testid="note-title"]', "Offline note");
        await setInputValue(ctx, '[data-testid="note-body"]', "Saved while offline");
        await clickEl(ctx, '[data-testid="save-note"]');
        await ctx.waitFor(`
          Boolean(document.querySelector('[data-testid="notes-list"]')?.textContent?.includes("Offline note")) &&
          Boolean(document.querySelector('[data-testid="notes-list"]')?.textContent?.includes("Saved while offline"))
        `);
        assertCleanText("notes-list", await ctx.evalAsync(`document.querySelector('[data-testid="notes-list"]').textContent`));
        const themeBefore = assertMatches("data-theme(before)", await ctx.evalAsync(`document.querySelector("main").getAttribute("data-theme")`), /^(light|dark)$/);
        await clickEl(ctx, '[data-testid="theme-toggle"]');
        const wantTheme = themeBefore === "light" ? "dark" : "light";
        await ctx.waitFor(`document.querySelector("main").getAttribute("data-theme") === ${JSON.stringify(wantTheme)}`);
        return `offline note saved + theme ${themeBefore}->${wantTheme}`;
      } finally {
        await ctx.send("Network.emulateNetworkConditions", {
          offline: false,
          latency: 0,
          downloadThroughput: -1,
          uploadThroughput: -1
        }).catch(() => {});
      }
    }
  },
  {
    id: "09",
    dir: "09-enterprise-1k-grid",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="btn-swap"]') && !!document.querySelector('[data-testid="grid-container"]')`);
      const widgetErr = await ctx.evalAsync(`document.querySelector('[data-testid="widget-error"]')?.textContent?.trim() || ""`);
      if (widgetErr) {
        throw new Error(`unexpected widget error: ${widgetErr}`);
      }
      const firstRowBefore = assertMatches("first row id(before)", await ctx.evalAsync(`document.querySelector('[data-row-id]')?.getAttribute("data-row-id") || ""`), /^\d+$/);
      await clickEl(ctx, '[data-testid="btn-swap"]');
      await ctx.waitFor(`(document.querySelector('[data-row-id]')?.getAttribute("data-row-id") || "") !== ${JSON.stringify(firstRowBefore)}`);
      const firstRowAfter = assertMatches("first row id(after)", await ctx.evalAsync(`document.querySelector('[data-row-id]')?.getAttribute("data-row-id") || ""`), /^\d+$/);
      const scrollAfter = await ctx.evalAsync(`(() => {
        const el = document.querySelector('[data-testid="grid-container"]');
        el.scrollTop = 400;
        el.dispatchEvent(new Event("scroll"));
        return el.scrollTop;
      })()`);
      if (!(scrollAfter > 0)) {
        throw new Error(`grid-container did not scroll (scrollTop=${scrollAfter})`);
      }
      return `swap row ${firstRowBefore}->${firstRowAfter}, scrollTop=${scrollAfter}`;
    }
  },
  {
    id: "10",
    dir: "10-parallel-workers",
    async check(ctx, diag) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="btn-prime-map"]') && !!document.querySelector('[data-testid="btn-hash-chunk"]')`);

      const streamErr = await ctx.evalAsync(`document.querySelector('[data-testid="stream-error"]')?.textContent?.trim() || ""`);
      if (streamErr) {
        throw new Error(`worker stream error: ${streamErr}`);
      }
      const banner = await ctx.evalAsync(`document.querySelector('[data-testid="worker-status-banner"]')?.textContent?.trim() || ""`);
      if (banner && ERROR_OUTPUT_RE.test(banner)) {
        throw new Error(`worker status banner error: ${banner}`);
      }
      if (diag.networkFailures.length > 0) {
        throw new Error(`worker/network load failures: ${diag.networkFailures.join(" | ")}`);
      }
      if (diag.consoleWarnings.some((w) => w.includes("FW-PAR-FALLBACK") || w.includes("FW-PARALLEL-"))) {
        throw new Error(`parallel fallback warning: ${diag.consoleWarnings.join(" | ")}`);
      }

      const primeBefore = await ctx.evalAsync(`document.querySelector('[data-testid="prime-map-result"]').textContent.trim()`);
      await clickEl(ctx, '[data-testid="btn-prime-map"]');
      await ctx.waitFor(`(() => {
        const txt = document.querySelector('[data-testid="prime-map-result"]').textContent.trim();
        return txt !== ${JSON.stringify(primeBefore)} && txt.length > 0 && !txt.toLowerCase().includes("running");
      })()`, 25000);
      const primeAfter = assertMatches(
        "prime-map-result",
        await ctx.evalAsync(`document.querySelector('[data-testid="prime-map-result"]').textContent.trim()`),
        /^counts=\[303, 550, 783, 1007\] total=2643$/
      );

      const hashBefore = await ctx.evalAsync(`document.querySelector('[data-testid="hash-chunk-result"]').textContent.trim()`);
      await clickEl(ctx, '[data-testid="btn-hash-chunk"]');
      await ctx.waitFor(`(() => {
        const txt = document.querySelector('[data-testid="hash-chunk-result"]').textContent.trim();
        return txt !== ${JSON.stringify(hashBefore)} && txt.length > 0 && !txt.toLowerCase().includes("running");
      })()`, 25000);
      const hashAfter = assertMatches(
        "hash-chunk-result",
        await ctx.evalAsync(`document.querySelector('[data-testid="hash-chunk-result"]').textContent.trim()`),
        /^[0-9a-f]{64} \(cleared=true\)$/
      );
      if (diag.networkFailures.length > 0) {
        throw new Error(`worker/network load failures: ${diag.networkFailures.join(" | ")}`);
      }
      if (diag.consoleWarnings.some((w) => w.includes("FW-PAR-FALLBACK") || w.includes("FW-PARALLEL-"))) {
        throw new Error(`parallel fallback warning: ${diag.consoleWarnings.join(" | ")}`);
      }
      return `prime="${primeAfter}", hash="${hashAfter}"`;
    }
  },
  {
    id: "11",
    dir: "11-fullstack-crud-app",
    extraEnv(tmpDir) {
      return { DATA_FILE: path.join(tmpDir, "tasks.json") };
    },
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="login-form"]')`);
      await setInputValue(ctx, 'input[name="username"]', "admin");
      await setInputValue(ctx, 'input[name="password"]', "admin123");
      await submitForm(ctx, '[data-testid="login-form"]');
      await ctx.waitFor(`location.pathname === "/" && !!document.querySelector('[data-testid="open-create-dialog"]')`, 20000);

      const totalBefore = Number(assertMatches("kpi-total(before)", await ctx.evalAsync(`document.querySelector('[data-testid="kpi-total"]')?.textContent?.trim() || ""`), /^\d+$/));
      await clickEl(ctx, '[data-testid="open-create-dialog"]');
      await ctx.waitFor(`!!document.querySelector('[data-testid="create-task-form"] input[name="title"]')`);
      await setInputValue(ctx, '[data-testid="create-task-form"] input[name="title"]', "Smoke CRUD task");
      await setInputValue(ctx, '[data-testid="create-task-form"] input[name="assignee"]', "admin");
      await submitForm(ctx, '[data-testid="create-task-form"]');
      await ctx.waitFor(`
        Number(document.querySelector('[data-testid="kpi-total"]')?.textContent?.trim() || "0") === ${totalBefore + 1} &&
        Boolean(document.querySelector('[data-testid="task-list"]')?.textContent?.includes("Smoke CRUD task"))
      `, 15000);
      assertCleanText("task-list", await ctx.evalAsync(`document.querySelector('[data-testid="task-list"]').textContent`));
      return `login -> /, created task (total ${totalBefore}->${totalBefore + 1})`;
    }
  },
  {
    id: "12",
    dir: "12-notepad-journal",
    async check(ctx) {
      // The new-entry button stays disabled until the example finishes loading its
      // IndexedDB journal (status "Ready"). Framework READY only means the first
      // mount finished, so wait for the example's own gate before clicking.
      await ctx.waitFor(`(() => { const b = document.querySelector('[data-testid="sidebar-new-btn"]'); return !!b && !b.disabled && document.querySelector('[data-testid="status-text"]')?.textContent?.trim() === "Ready"; })()`);
      const before = assertMatches("entry-count(before)", await ctx.evalAsync(`document.querySelector('[data-testid="entry-count"]').textContent.trim()`), /^0 entries$/);
      await clickEl(ctx, '[data-testid="sidebar-new-btn"]');
      await ctx.waitFor(`document.querySelector('[data-testid="entry-count"]')?.textContent?.trim() === "1 entry"`);
      await ctx.waitFor(`!!document.querySelector('[data-testid="note-body"]')`);
      await setInputValue(ctx, '[data-testid="note-body"]', "One two three words");
      await ctx.waitFor(`document.querySelector('[data-testid="status-words"]')?.textContent?.trim() === "4 words"`);
      return `entries ${before}->1 entry, status="4 words"`;
    }
  },
  {
    id: "13",
    dir: "13-js-widget-wrappers",
    async check(ctx) {
      await ctx.waitFor(`
        !!document.querySelector('[data-fw-widget-summary="chart"]') &&
        !!document.querySelector('textarea[aria-label="Code editor input"]') &&
        !!document.querySelector('[data-fw-widget-summary="map"]') &&
        !!document.querySelector('[data-fw-widget-summary="data-grid"]')
      `, 15000);
      await clickEl(ctx, '[data-testid="update-widgets"]');
      await ctx.waitFor(`
        document.querySelector('[data-testid="snapshot-label"]').textContent.trim() === "Snapshot: Q2" &&
        document.querySelector('[data-fw-widget-summary="map"]').textContent.includes("New York")
      `);
      assertMatches("chart-summary", await ctx.evalAsync(`document.querySelector('[data-fw-widget-summary="chart"]').textContent`), /^00s: 460, 10s: 575, 20s: 548$/);
      assertMatches("map-summary", await ctx.evalAsync(`document.querySelector('[data-fw-widget-summary="map"]').textContent`), /^New York - 40\.7128, -74\.0060 \(zoom 11\)$/);
      await setInputValue(ctx, 'textarea[aria-label="Code editor input"]', "package smoke\nfunc ok() {}");
      await ctx.waitFor(`document.querySelector('textarea[aria-label="Code editor input"]')?.value === "package smoke\\nfunc ok() {}"`);
      return `Q1->Q2 + chart/map exact + editor value synced`;
    }
  },
  {
    id: "14",
    dir: "14-islands-auto-derived",
    async check(ctx, diag) {
      await ctx.waitFor(`window.__FW_WASM_READY__ === true`, 20000);
      await ctx.waitFor(`!!document.querySelector('[data-testid="catalog-search"]') && !!document.querySelector('[data-testid="catalog-sort"]') && !!document.querySelector('[data-testid="catalog-list"] > div')`);

      const spacerHeight = await ctx.evalAsync(`document.querySelector('[data-testid="catalog-list"] > div').getBoundingClientRect().height`);
      if (!(spacerHeight > 0)) {
        throw new Error(`virtual list spacer height must be > 0, got ${spacerHeight}`);
      }

      const autoBefore = diag.autoRequests.length;
      await setInputValue(ctx, '[data-testid="catalog-search"]', "Lighting");
      await ctx.waitFor(`document.querySelector('[data-testid="catalog-count"]')?.textContent?.trim() === "250 items"`, 15000);
      const autoAfter = diag.autoRequests.length;
      if (autoAfter !== autoBefore) {
        throw new Error(`expected 0 requests to /_fw/auto after Wasm ready, saw ${autoAfter - autoBefore}`);
      }

      const firstRowBefore = assertCleanText(
        "first product row(before sort)",
        await ctx.evalAsync(`document.querySelector('[data-testid^="product-row-"]')?.getAttribute("data-testid") || ""`)
      );
      await setSelectValue(ctx, '[data-testid="catalog-sort"]', "price-desc");
      await ctx.waitFor(`(document.querySelector('[data-testid^="product-row-"]')?.getAttribute("data-testid") || "") !== ${JSON.stringify(firstRowBefore)}`, 15000);
      const firstRowAfter = assertCleanText(
        "first product row(after sort)",
        await ctx.evalAsync(`document.querySelector('[data-testid^="product-row-"]')?.getAttribute("data-testid") || ""`)
      );

      await ctx.waitFor(`!!document.querySelector('[data-testid="cart-add"]') && !!document.querySelector('[data-testid="cart-dec"]') && !!document.querySelector('[data-testid="cart-reset"]') && !!document.querySelector('[data-testid="cart-count"]')`, 5000);
      const cartCount = () => ctx.evalAsync(`document.querySelector('[data-testid="cart-count"]')?.textContent?.trim() ?? null`);
      const c0 = await cartCount();
      if (c0 !== "0") {
        throw new Error(`expected initial cart count 0, got ${JSON.stringify(c0)}`);
      }
      await clickEl(ctx, '[data-testid="cart-add"]');
      await ctx.waitFor(`document.querySelector('[data-testid="cart-count"]')?.textContent?.trim() === "1"`, 5000);
      await clickEl(ctx, '[data-testid="cart-add"]');
      await ctx.waitFor(`document.querySelector('[data-testid="cart-count"]')?.textContent?.trim() === "2"`, 5000);
      await clickEl(ctx, '[data-testid="cart-dec"]');
      await ctx.waitFor(`document.querySelector('[data-testid="cart-count"]')?.textContent?.trim() === "1"`, 5000);
      await clickEl(ctx, '[data-testid="cart-reset"]');
      await ctx.waitFor(`document.querySelector('[data-testid="cart-count"]')?.textContent?.trim() === "0"`, 5000);
      const islandNote = "island=+(1,2) -(1) Reset(0)";

      return `spacer=${spacerHeight}px, Lighting->250 items (autoReqs=0), sort ${firstRowBefore}->${firstRowAfter}, ${islandNote}`;
    }
  }
];

function findPlaywrightChromium(cacheDir) {
  if (!cacheDir || !fs.existsSync(cacheDir)) return null;
  const entries = fs
    .readdirSync(cacheDir)
    .filter((d) => d.startsWith("chromium-") || d.startsWith("chromium_headless_shell-"))
    .sort()
    .reverse();
  for (const dir of entries) {
    const base = path.join(cacheDir, dir);
    const subpaths =
      process.platform === "win32"
        ? [
            path.join("chrome-win64", "chrome.exe"),
            path.join("chrome-win", "chrome.exe"),
            path.join("chrome-headless-shell-win64", "chrome-headless-shell.exe")
          ]
        : process.platform === "darwin"
          ? [
              path.join("chrome-mac-arm64", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"),
              path.join("chrome-mac-x64", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing")
            ]
          : [
              path.join("chrome-linux64", "chrome"),
              path.join("chrome-linux", "chrome"),
              path.join("chrome-headless-shell-linux64", "chrome-headless-shell")
            ];
    for (const sub of subpaths) {
      const full = path.join(base, sub);
      if (fs.existsSync(full)) return full;
    }
  }
  return null;
}

function findChromiumBinary() {
  if (process.env.FW_CHROME_BIN && fs.existsSync(process.env.FW_CHROME_BIN)) {
    return process.env.FW_CHROME_BIN;
  }
  const localAppData = process.env.LOCALAPPDATA || path.join(os.homedir(), "AppData", "Local");
  const pwFound =
    findPlaywrightChromium(path.join(localAppData, "ms-playwright")) ||
    findPlaywrightChromium(path.join(os.homedir(), ".cache", "ms-playwright")) ||
    findPlaywrightChromium(path.join(os.homedir(), "Library", "Caches", "ms-playwright"));
  if (pwFound) return pwFound;

  const candidates =
    process.platform === "win32"
      ? [
          "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
          "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe",
          "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe"
        ]
      : process.platform === "darwin"
        ? [
            "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
            "/Applications/Chromium.app/Contents/MacOS/Chromium"
          ]
        : [
            "/usr/bin/google-chrome",
            "/usr/bin/chromium",
            "/usr/bin/chromium-browser"
          ];
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("Could not find a local Chromium/Chrome/Edge executable (set FW_CHROME_BIN).");
}

function killProcessTree(proc) {
  if (!proc || !proc.pid || proc.exitCode !== null || proc.signalCode !== null) return;
  try {
    if (process.platform === "win32") {
      execFileSync("taskkill", ["/PID", String(proc.pid), "/T", "/F"], { stdio: "ignore" });
    } else {
      // The child leads its own process group (spawned detached).
      process.kill(-proc.pid, "SIGKILL");
    }
  } catch {
    try {
      proc.kill("SIGKILL");
    } catch {}
  }
}

function reservePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address();
      srv.close(() => resolve(addr.port));
    });
    srv.on("error", reject);
  });
}

async function waitForHTTP(url, timeoutMs = 90000) {
  const deadline = Date.now() + timeoutMs;
  let lastErr = null;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(url, { redirect: "manual" });
      if (res.status >= 200 && res.status < 400) {
        return res;
      }
      lastErr = new Error(`HTTP ${res.status}`);
    } catch (err) {
      lastErr = err;
    }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`Timed out waiting for ${url}: ${lastErr?.message || "unknown"}`);
}

function launchChromium(binaryPath) {
  return new Promise((resolve, reject) => {
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-smoke-chrome-"));
    const isHeadlessShell = binaryPath.toLowerCase().includes("headless-shell");
    const args = [
      ...(isHeadlessShell ? [] : ["--headless=new"]),
      ...(process.platform === "linux" ? ["--no-sandbox", "--disable-dev-shm-usage"] : []),
      "--remote-debugging-port=0",
      `--user-data-dir=${userDataDir}`,
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-background-timer-throttling",
      "--disable-backgrounding-occluded-windows",
      "--disable-renderer-backgrounding",
      "--disable-extensions",
      "--disable-sync",
      "--mute-audio",
      "about:blank"
    ];

    const proc = spawn(binaryPath, args, { stdio: ["ignore", "pipe", "pipe"], detached: process.platform !== "win32" });
    const release = registerCleanup(() => {
      killProcessTree(proc);
      removeDir(userDataDir);
    });

    let stderr = "";
    let settled = false;
    const fail = (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      release();
      reject(err);
    };
    const timer = setTimeout(() => {
      fail(new Error(`Timed out waiting for Chromium DevTools port. stderr:\n${stderr}`));
    }, 15000);

    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString();
      const m = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m && !settled) {
        settled = true;
        clearTimeout(timer);
        const wsUrl = new URL(m[1]);
        resolve({ proc, port: Number(wsUrl.port), userDataDir, release });
      }
    });
    proc.on("error", (err) => fail(new Error(`Chromium spawn error: ${err.message}`)));
    proc.on("exit", (code) => fail(new Error(`Chromium exited early (${code}). stderr:\n${stderr}`)));
  });
}

class CDPClient {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.nextId = 1;
    this.pending = new Map();
    this.events = new Map();
    this.ready = new Promise((resolve, reject) => {
      this.ws.addEventListener("open", () => resolve());
      this.ws.addEventListener("error", (err) => reject(err));
    });
    this.ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(typeof ev.data === "string" ? ev.data : ev.data.toString());
      if (msg.id !== undefined) {
        const entry = this.pending.get(msg.id);
        if (entry) {
          this.pending.delete(msg.id);
          if (msg.error) entry.reject(new Error(`CDP error ${msg.error.code}: ${msg.error.message}`));
          else entry.resolve(msg.result);
        }
      } else if (msg.method) {
        const listeners = this.events.get(msg.method);
        if (listeners) {
          for (const fn of listeners) fn(msg.params);
        }
      }
    });
  }

  async send(method, params = {}) {
    await this.ready;
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  on(method, fn) {
    if (!this.events.has(method)) this.events.set(method, []);
    this.events.get(method).push(fn);
  }

  off(method, fn) {
    const list = this.events.get(method);
    if (!list) return;
    const idx = list.indexOf(fn);
    if (idx >= 0) list.splice(idx, 1);
  }

  async evalAsync(expression) {
    const res = await this.send("Runtime.evaluate", {
      expression,
      awaitPromise: true,
      returnByValue: true
    });
    if (res.exceptionDetails) {
      const desc = res.exceptionDetails.exception?.description || res.exceptionDetails.text || "Evaluation failed";
      throw new Error(desc);
    }
    return res.result?.value;
  }

  async waitFor(fnExpr, timeoutMs = 15000) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const val = await this.evalAsync(fnExpr);
      if (val) return val;
      await new Promise((r) => setTimeout(r, 40));
    }
    // Multi-line expressions start with a newline, which cut the message to nothing.
    const what = String(fnExpr).replace(/\s+/g, " ").trim().slice(0, 300);
    // Name the page state too, so a flaky wait can be told apart from a wrong page.
    let state = "";
    try {
      const snap = await this.evalAsync(`(document.location.pathname + " | " + (document.body?.innerText || "")).replace(/\\s+/g, " ").slice(0, 300)`);
      state = `; page: ${snap}`;
    } catch {}
    throw new Error(`Timed out after ${timeoutMs}ms waiting for: ${what}${state}`);
  }

  close() {
    this.ws.close();
  }
}

async function runExample(chrome, browserCDP, example) {
  const started = Date.now();
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), `fw-smoke-${example.dir}-`));
  const port = await reservePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  const env = {
    ...process.env,
    ADDR: `127.0.0.1:${port}`,
    ...(example.extraEnv ? example.extraEnv(tmpDir) : {})
  };

  let logs = "";
  const srv = spawn("go", ["run", `./examples/${example.dir}/server`], {
    cwd: REPO_ROOT,
    env,
    stdio: ["ignore", "pipe", "pipe"],
    detached: process.platform !== "win32"
  });
  const releaseServer = registerCleanup(() => {
    killProcessTree(srv);
    removeDir(tmpDir);
  });
  srv.stdout.on("data", (chunk) => { logs += chunk.toString(); });
  srv.stderr.on("data", (chunk) => { logs += chunk.toString(); });

  let targetId = null;
  let pageCDP = null;
  try {
    await waitForHTTP(`${baseUrl}/`, 90000);
    const docResp = await fetch(`${baseUrl}/`, { redirect: "follow" });
    const cspHeader = docResp.headers.get("content-security-policy") || "";
    if (!cspHeader) {
      throw new Error("missing Content-Security-Policy header on HTML response");
    }

    const created = await browserCDP.send("Target.createTarget", { url: "about:blank" });
    targetId = created.targetId;
    const targetsRes = await fetch(`http://127.0.0.1:${chrome.port}/json/list`);
    const targets = await targetsRes.json();
    const target = targets.find((t) => t.id === targetId && t.webSocketDebuggerUrl);
    if (!target) {
      throw new Error("missing CDP page target");
    }

    pageCDP = new CDPClient(target.webSocketDebuggerUrl);
    const consoleErrors = [];
    const consoleWarnings = [];
    const networkFailures = [];
    const wasmResponses = [];
    const autoRequests = [];

    pageCDP.on("Runtime.exceptionThrown", (params) => {
      const desc = params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "uncaught exception";
      consoleErrors.push(desc);
    });
    pageCDP.on("Runtime.consoleAPICalled", (params) => {
      const text = params.args.map((a) => a.value ?? a.description).join(" ");
      if (params.type === "error") {
        consoleErrors.push(text);
      } else if (params.type === "warning") {
        consoleWarnings.push(text);
      }
    });
    pageCDP.on("Network.loadingFailed", (params) => {
      if (params.blockedReason) {
        networkFailures.push(`${params.errorText} (${params.blockedReason})`);
      }
    });
    pageCDP.on("Network.requestWillBeSent", (params) => {
      try {
        const u = new URL(params.request?.url || "");
        if (u.pathname === "/_fw/auto") {
          autoRequests.push(u.pathname);
        }
      } catch {}
    });
    pageCDP.on("Network.responseReceived", (params) => {
      if (params.response?.url?.endsWith(".wasm")) {
        wasmResponses.push({
          url: params.response.url,
          status: params.response.status,
          mimeType: params.response.mimeType
        });
      }
    });

    await pageCDP.send("Page.enable");
    await pageCDP.send("Runtime.enable");
    await pageCDP.send("Network.enable");
    await pageCDP.send("Page.addScriptToEvaluateOnNewDocument", { source: CSP_LISTENER_SCRIPT });

    const loadPromise = new Promise((resolve) => {
      const handler = () => {
        pageCDP.off("Page.loadEventFired", handler);
        resolve();
      };
      pageCDP.on("Page.loadEventFired", handler);
    });
    await pageCDP.send("Page.navigate", { url: `${baseUrl}/` });
    await loadPromise;

    await waitForAppReady(pageCDP, example.dir);

    if (wasmResponses.length === 0) {
      throw new Error("no .wasm response observed");
    }
    const okWasm = wasmResponses.find((w) => w.status === 200 && w.mimeType === "application/wasm");
    if (!okWasm) {
      throw new Error(`invalid .wasm response: ${JSON.stringify(wasmResponses)}`);
    }

    const interaction = await example.check(pageCDP, { consoleWarnings, networkFailures, autoRequests });
    await pageCDP.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);

    const cspViolations = await pageCDP.evalAsync(`window.__fwCSPViolations || []`);
    if (cspViolations.length > 0) {
      throw new Error(`CSP violations (${cspViolations.length}): ${JSON.stringify(cspViolations)}`);
    }
    if (consoleErrors.length > 0) {
      throw new Error(`console/page errors (${consoleErrors.length}): ${consoleErrors.join(" | ")}`);
    }

    return {
      ok: true,
      dir: example.dir,
      ms: Date.now() - started,
      wasm: path.basename(new URL(okWasm.url).pathname),
      detail: interaction
    };
  } catch (err) {
    return {
      ok: false,
      dir: example.dir,
      ms: Date.now() - started,
      error: err.message,
      logs: logs.trim().split("\n").slice(-10).join("\n")
    };
  } finally {
    try { pageCDP?.close(); } catch {}
    if (targetId) {
      try { await browserCDP.send("Target.closeTarget", { targetId }); } catch {}
    }
    releaseServer();
  }
}

async function main() {
  const filters = process.argv.slice(2).filter(Boolean);
  const selected =
    filters.length === 0
      ? EXAMPLES
      : EXAMPLES.filter((ex) => filters.some((f) => ex.id === f || ex.dir.startsWith(f)));

  if (selected.length === 0) {
    console.error(`No examples matched filters: ${filters.join(", ")}`);
    process.exit(1);
  }

  const binaryPath = findChromiumBinary();
  console.log(`Using Chromium: ${binaryPath}`);
  const chrome = await launchChromium(binaryPath);
  let browserCDP = null;
  let failed = 0;

  try {
    const res = await fetch(`http://127.0.0.1:${chrome.port}/json/list`);
    const targets = await res.json();
    const first = targets.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    if (!first) throw new Error("no initial CDP page target found");
    browserCDP = new CDPClient(first.webSocketDebuggerUrl);
    await browserCDP.ready;

    for (const ex of selected) {
      const result = await runExample(chrome, browserCDP, ex);
      if (result.ok) {
        console.log(`PASS  ${result.dir.padEnd(28)} ${String(result.ms).padStart(5)}ms  ${result.wasm}  ${result.detail}`);
      } else {
        failed++;
        console.log(`FAIL  ${result.dir.padEnd(28)} ${String(result.ms).padStart(5)}ms  ${result.error}`);
        if (result.logs) {
          console.log(result.logs.split("\n").map((l) => `      | ${l}`).join("\n"));
        }
      }
    }
  } finally {
    try { browserCDP?.close(); } catch {}
    chrome.release();
    cleanupAllActive();
  }

  console.log(`SMOKE: ${selected.length - failed}/${selected.length} passed`);
  if (failed > 0) {
    process.exit(1);
  }
}

main().catch((err) => {
  cleanupAllActive();
  console.error(err);
  process.exit(1);
});
