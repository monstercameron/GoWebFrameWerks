// Real-Chrome run of the panel. The extension is loaded with Extensions.loadUnpacked over
// a pipe (Chrome 130+ with --enable-unsafe-extension-debugging). The inspected page is the
// fwdev fixture (test/fixture), built here with -tags fwdev, served from a local port.
// The panel page is opened as a tab with a mocked chrome.devtools (mock-devtools.js);
// everything else, including window.__FW_DEVTOOLS__ and the panel's reads and writes, is real.
//
// Run through the repo wrapper so the right Go is on PATH:
//   scripts/... gw node --test devtools-extension/test/e2e/
// Set FW_DEVTOOLS_E2E_REQUIRED=1 (CI does) to fail instead of skipping when Chrome is absent.
import { describe, test, before, after } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { Cdp, findChrome, launchChrome, until } from "./cdp.mjs";
import { readRuntime } from "../../scripts/shared.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, "../../..");
const mockSource = fs.readFileSync(path.join(here, "mock-devtools.js"), "utf8");
const required = process.env.FW_DEVTOOLS_E2E_REQUIRED === "1";
const chromeBin = findChrome();

const FIXTURE_HTML = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>fixture</title></head>
<body><div id="app"></div><script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`;
const BOOT_JS = `const go = new Go();
WebAssembly.instantiateStreaming(fetch("/main.wasm"), go.importObject).then((r) => go.run(r.instance));`;

if (!chromeBin) {
  test("panel e2e needs Chrome", { skip: !required && "no Chrome found (set FW_CHROME)" }, () => {
    throw new Error("no Chrome found: set FW_CHROME");
  });
} else {
  describe("GoWebFrameWerks DevTools panel in Chrome", { timeout: 300000 }, () => {
    let chrome, cdp, tmp, server, baseURL, extID, fixtureSession, fixtureTarget, panelSession, panelTarget;
    const cspViolations = [];

    before(async () => {
      tmp = fs.mkdtempSync(path.join(os.tmpdir(), "fw-devtools-e2e-"));
      // Build the fixture the way fw dev does. GOOS/GOARCH are set here; the go binary comes from PATH.
      const wasm = path.join(tmp, "main.wasm");
      execFileSync("go", ["build", "-tags", "fwdev", "-o", wasm, "./devtools-extension/test/fixture"], {
        cwd: repo,
        env: { ...process.env, GOOS: "js", GOARCH: "wasm" },
        stdio: "pipe"
      });
      const wasmExec = path.join(execFileSync("go", ["env", "GOROOT"], { encoding: "utf8" }).trim(), "lib", "wasm", "wasm_exec.js");

      server = http.createServer((req, res) => {
        const url = new URL(req.url, "http://x");
        if (url.pathname === "/" || url.pathname === "/index.html") {
          res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
          return res.end(FIXTURE_HTML);
        }
        if (url.pathname === "/boot.js") {
          res.writeHead(200, { "Content-Type": "text/javascript" });
          return res.end(BOOT_JS);
        }
        if (url.pathname === "/wasm_exec.js") {
          res.writeHead(200, { "Content-Type": "text/javascript" });
          return res.end(fs.readFileSync(wasmExec));
        }
        if (url.pathname === "/main.wasm") {
          res.writeHead(200, { "Content-Type": "application/wasm" });
          return res.end(fs.readFileSync(wasm));
        }
        res.writeHead(404).end();
      });
      await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
      baseURL = "http://127.0.0.1:" + server.address().port;

      // Stage only the files the store package ships, then load that folder unpacked.
      const ext = path.join(tmp, "extension");
      for (const f of readRuntime()) {
        fs.mkdirSync(path.dirname(path.join(ext, f.rel)), { recursive: true });
        fs.writeFileSync(path.join(ext, f.rel), f.data);
      }

      chrome = await launchChrome(chromeBin, { profileDir: path.join(tmp, "profile") });
      cdp = chrome.cdp;
      const load = await cdp.send("Extensions.loadUnpacked", { path: ext });
      extID = load.id;
      assert.ok(extID, "Extensions.loadUnpacked returned no id");

      const fx = await cdp.send("Target.createTarget", { url: "about:blank" });
      fixtureTarget = fx.targetId;
      fixtureSession = (await cdp.send("Target.attachToTarget", { targetId: fixtureTarget, flatten: true })).sessionId;
      await cdp.send("Runtime.enable", {}, fixtureSession);
      await cdp.send("DOM.enable", {}, fixtureSession);
      await cdp.send("Overlay.enable", {}, fixtureSession);
      await cdp.send("Page.navigate", { url: baseURL + "/" }, fixtureSession);
      await until(() => evalFixture('Boolean(window.__FW_DEVTOOLS__ && document.getElementById("count"))'), "the fixture to start");

      const pn = await cdp.send("Target.createTarget", { url: "about:blank" });
      panelTarget = pn.targetId;
      panelSession = (await cdp.send("Target.attachToTarget", { targetId: panelTarget, flatten: true })).sessionId;
      await cdp.send("Runtime.enable", {}, panelSession);
      await cdp.send("Page.enable", {}, panelSession);
      await cdp.send("Runtime.addBinding", { name: "__fwEval" }, panelSession);
      await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: mockSource }, panelSession);
      // The bridge: each panel eval runs in the fixture's main world with the command-line API ($0, inspect).
      cdp.on(panelSession, "Runtime.bindingCalled", async (ev) => {
        if (ev.name !== "__fwEval") return;
        const { id, expression } = JSON.parse(ev.payload);
        const res = await cdp.send("Runtime.evaluate", {
          expression,
          includeCommandLineAPI: true,
          returnByValue: true
        }, fixtureSession).catch((err) => ({ exceptionDetails: { text: err.message } }));
        let raw = null;
        let exc = null;
        if (res.exceptionDetails) {
          const ex = res.exceptionDetails.exception;
          exc = { isError: true, value: (ex && (ex.description || ex.value)) || res.exceptionDetails.text || "error" };
        } else {
          raw = res.result && res.result.value !== undefined ? res.result.value : null;
        }
        await cdp.send("Runtime.evaluate", {
          expression: `window.__fwEvalReply(${Number(id)}, ${JSON.stringify(raw)}, ${JSON.stringify(exc)})`
        }, panelSession);
      });
      // inspect() in the page reaches DevTools as Runtime.inspectRequested with the object.
      cdp.on(fixtureSession, "Runtime.inspectRequested", (ev) => inspected.push(ev.object && ev.object.objectId));
      cdp.on(panelSession, "Runtime.exceptionThrown", (ev) => panelExceptions.push(ev.exceptionDetails && ev.exceptionDetails.text));
      await cdp.send("Page.navigate", { url: `chrome-extension://${extID}/panel.html` }, panelSession);
      await until(() => panelEval('document.getElementById("status") && document.getElementById("status").textContent.startsWith("Connected")'), "the panel to connect to the page bridge", 30000);
    });

    const inspected = [];
    const panelExceptions = [];

    after(async () => {
      if (chrome) {
        // The panel's CSP violations are collected by the mock; a non-zero count fails the run.
        const v = await panelEval("window.__cspViolations.slice()").catch(() => []);
        cspViolations.push(...(v || []));
        await chrome.close();
      }
      if (server) await new Promise((resolve) => server.close(resolve));
      if (tmp) fs.rmSync(tmp, { recursive: true, force: true });
    });

    function evalFixture(expr) {
      return cdp.send("Runtime.evaluate", { expression: expr, returnByValue: true, includeCommandLineAPI: true }, fixtureSession)
        .then((r) => {
          if (r.exceptionDetails) throw new Error(r.exceptionDetails.text);
          return r.result.value;
        });
    }

    function panelEval(expr) {
      return cdp.send("Runtime.evaluate", { expression: expr, returnByValue: true, awaitPromise: true }, panelSession)
        .then((r) => {
          if (r.exceptionDetails) throw new Error(r.exceptionDetails.text);
          return r.result.value;
        });
    }

    async function clickTab(name) {
      await panelEval(`document.querySelector('.tabs button[data-tab="${name}"]').click()`);
      await until(() => panelEval(`!document.getElementById("${name}").hidden`), "the " + name + " tab to show");
    }

    test("the panel lists the component tree with names, keys and source lines", async () => {
      await until(() => panelEval('document.querySelectorAll("#tree [data-owner]").length >= 5'), "components in the tree");
      const text = await panelEval('Array.from(document.querySelectorAll("#tree button")).map((b) => b.textContent)');
      const joined = text.join("\n");
      assert.match(joined, /FixtureApp/);
      assert.match(joined, /CartRow[\s\S]*key 41/);
      assert.match(joined, /CartRow[\s\S]*key 42/);
      assert.match(joined, /CartRow[\s\S]*key 43/);
      const line = await panelEval('Array.from(document.querySelectorAll("#tree .file")).map((s) => s.textContent)');
      assert.ok(line.some((t) => /main\.go:\d+/.test(t)), "a source file and line: " + JSON.stringify(line));
    });

    test("page data is shown as text: a component named with markup creates no element", async () => {
      const found = await panelEval('Array.from(document.querySelectorAll("#tree button")).map((b) => b.textContent).join("|")');
      assert.match(found, /<img src=x/, "the markup name is shown literally");
      assert.equal(await panelEval('document.querySelectorAll("#tree img, #detail img").length'), 0, "no img element was created");
      assert.equal(await panelEval("window.__pwned"), undefined, "the markup handler did not run in the panel");
    });

    test("Show in Elements reveals the selected component's element (panel to Elements)", async () => {
      const owner = await panelEval('Array.from(document.querySelectorAll("#tree button")).find((b) => b.textContent.includes("key 42")).dataset.owner');
      await panelEval(`Array.from(document.querySelectorAll("#tree button")).find((b) => b.textContent.includes("key 42")).click()`);
      await until(() => panelEval('document.querySelector("#detail h2") && document.querySelector("#detail h2").textContent === "CartRow"'), "the CartRow details");
      assert.equal(inspected.length, 0, "selecting alone does not switch DevTools to Elements");
      await panelEval('document.getElementById("reveal").click()');
      // Overlay.inspectNodeRequested is the DevTools side of inspect(el). The node must be key 42's row.
      await until(() => inspected.length > 0, "Elements to receive the inspect request");
      const described = await cdp.send("DOM.describeNode", { objectId: inspected[inspected.length - 1] }, fixtureSession);
      const attrs = described.node.attributes || [];
      const map = {};
      for (let i = 0; i < attrs.length; i += 2) map[attrs[i]] = attrs[i + 1];
      assert.equal(map["data-row"], "cart", "the revealed element is a cart row");
      const rowText = await evalFixture(`document.querySelector('[data-fw-owner="${owner}"]').textContent`);
      assert.equal(rowText, "pears", "the revealed owner is the key 42 row");
    });

    test("selecting an element in Elements selects its component in the panel (Elements to panel)", async () => {
      // $0 is the counter's span. Its closest owner is the root component.
      const nodeId = await cdp.send("DOM.getDocument", { depth: 0 }, fixtureSession)
        .then((d) => cdp.send("DOM.querySelector", { nodeId: d.root.nodeId, selector: "#count" }, fixtureSession))
        .then((q) => q.nodeId);
      await cdp.send("DOM.setInspectedNode", { nodeId }, fixtureSession);
      await panelEval("window.__fwSelectionChanged()");
      await until(() => panelEval('document.querySelector("#detail h2") && document.querySelector("#detail h2").textContent === "FixtureApp"'), "FixtureApp to be selected from Elements");
    });

    test("a dev-keyed signal can be edited, and the page updates", async () => {
      await clickTab("signals");
      await until(() => panelEval('document.querySelectorAll("#signal-rows tr").length >= 1'), "signal rows");
      const keys = await panelEval('Array.from(document.querySelectorAll("#signal-rows code")).map((c) => c.textContent)');
      assert.ok(keys.includes("fixture.count"), "fixture.count is listed: " + keys.join(","));
      // Set the signal to 7 through the same input and Save button a person would use.
      await panelEval(`(function () {
        var row = Array.from(document.querySelectorAll("#signal-rows tr")).find((r) => r.querySelector("code").textContent === "fixture.count");
        var input = row.querySelector("input");
        input.value = "7";
        row.querySelector("button").click();
      })()`);
      await until(() => evalFixture('document.getElementById("count").textContent === "7"'), "the page count to become 7");
    });

    test("the component details edit a dev-keyed signal the component reads", async () => {
      await clickTab("components");
      // FixtureApp reads fixture.count (dev-keyed) and status (auto-named, read-only).
      await panelEval(`Array.from(document.querySelectorAll("#tree button")).find((b) => b.textContent.startsWith("FixtureApp")).click()`);
      await until(() => panelEval('document.querySelector("#detail h2") && document.querySelector("#detail h2").textContent === "FixtureApp"'), "FixtureApp details");
      await until(() => panelEval('Array.from(document.querySelectorAll("#detail li")).some((li) => li.textContent.includes("fixture.count"))'), "the count read");
      await panelEval(`(function () {
        var li = Array.from(document.querySelectorAll("#detail li")).find((x) => x.textContent.includes("fixture.count"));
        li.querySelector("input").value = "9";
        li.querySelector("button").click();
      })()`);
      await until(() => evalFixture('document.getElementById("count").textContent === "9"'), "the page count to become 9 from the details");
      const autoEditable = await panelEval(`Array.from(document.querySelectorAll("#detail li")).some((li) => li.textContent.includes("status") && li.querySelector("input"))`);
      assert.equal(autoEditable, false, "an auto-named read has no input");
    });

    test("a refused edit in the details says so in the details", async () => {
      await panelEval(`(function () {
        var li = Array.from(document.querySelectorAll("#detail li")).find((x) => x.textContent.includes("fixture.count"));
        var input = li.querySelector("input");
        input.focus();
        input.value = '"text"';
        li.querySelector("button").click();
      })()`);
      await until(() => panelEval('(document.getElementById("detail-note") || {}).textContent?.startsWith("Not updated")'), "the refusal in the details");
      await panelEval("document.activeElement.blur()");
    });

    test("invalid JSON and a type mismatch are refused with a visible message", async () => {
      await panelEval(`(function () {
        var row = Array.from(document.querySelectorAll("#signal-rows tr")).find((r) => r.querySelector("code").textContent === "fixture.count");
        var input = row.querySelector("input");
        input.value = "not json";
        row.querySelector("button").click();
      })()`);
      await until(() => panelEval('document.getElementById("signal-note").textContent.startsWith("Not valid JSON")'), "a JSON error");
      await panelEval(`(function () {
        var row = Array.from(document.querySelectorAll("#signal-rows tr")).find((r) => r.querySelector("code").textContent === "fixture.count");
        var input = row.querySelector("input");
        input.value = '"text"';
        row.querySelector("button").click();
      })()`);
      await until(() => panelEval('document.getElementById("signal-note").textContent.startsWith("Not updated")'), "a type-mismatch refusal");
      assert.equal(await evalFixture('document.getElementById("count").textContent'), "9", "the page value did not change");
    });

    test("auto-named signals are listed but not editable", async () => {
      await clickTab("signals");
      await until(() => panelEval('document.querySelectorAll("#signal-rows tr").length >= 2'), "signal rows");
      // Every row is either a dev-keyed signal with an input, or an auto-named one with no input.
      const rows = await panelEval(`Array.from(document.querySelectorAll("#signal-rows tr")).map((r) => ({
        key: r.querySelector("code").textContent,
        hasInput: Boolean(r.querySelector("input")),
        note: r.textContent
      }))`);
      const auto = rows.filter((r) => !r.hasInput);
      assert.ok(auto.length >= 1, "the fixture has an auto-named signal: " + JSON.stringify(rows));
      for (const r of auto) assert.match(r.note, /auto-named: not editable/);
      assert.deepEqual(rows.filter((r) => r.hasInput).map((r) => r.key), ["fixture.count"]);
    });

    test("causality shows the signal write as a timeline entry", async () => {
      await clickTab("causality");
      await until(() => panelEval('document.querySelectorAll("#causal li").length > 0 && !document.querySelector("#causal li.muted")'), "causal events");
      const text = await panelEval('document.getElementById("causal").textContent');
      assert.match(text, /fixture/);
    });

    test("breaks: a break point can be switched to record, and a hit is listed", async () => {
      // A break point exists once its Break has run, so the page is clicked first.
      await evalFixture('document.getElementById("inc").click()');
      await clickTab("breaks");
      await until(() => panelEval('document.querySelectorAll("#break-points li").length > 0 && !document.querySelector("#break-points li.muted")'), "break points");
      await panelEval(`(function () {
        var li = Array.from(document.querySelectorAll("#break-points li")).find((x) => x.textContent.includes("fixture.inc"));
        var select = li.querySelector("select");
        select.focus();
        select.value = "record";
        window.__select = select;
        window.__polls = 0;
        var evaluate = chrome.devtools.inspectedWindow.eval;
        chrome.devtools.inspectedWindow.eval = function (e, cb) { if (e.includes("breakPoints")) window.__polls++; return evaluate(e, cb); };
      })()`);
      // Two polls pass. They must not reset the mode that is being chosen.
      await until(() => panelEval("window.__polls >= 3"), "the panel to poll");
      assert.equal(await panelEval('window.__select.isConnected && window.__select.value'), "record");
      await panelEval('window.__select.closest("li").querySelector("button").click()');
      await until(() => panelEval('!!Array.from(document.querySelectorAll("#break-points li")).find((x) => x.textContent.includes("fixture.inc") && x.textContent.includes("record"))'), "the record mode to apply");
      await evalFixture('document.getElementById("inc").click()');
      await until(() => panelEval('!!Array.from(document.querySelectorAll("#break-snaps li")).find((x) => x.textContent.includes("fixture.inc"))'), "a break snapshot");
    });

    test("probes: a pattern can be enabled, and its records are read", async () => {
      await clickTab("probes");
      await panelEval(`document.getElementById("probe-pattern").value = "fixture.*"`);
      await panelEval(`document.getElementById("probe-enable").click()`);
      await until(() => panelEval('document.getElementById("probe-patterns").textContent.includes("fixture.*")'), "the pattern to be enabled");
      await evalFixture('document.getElementById("inc").click()');
      await panelEval(`document.getElementById("probe-pattern").value = "fixture.probe"`);
      await panelEval(`document.getElementById("probe-read").click()`);
      await until(() => panelEval('!!document.querySelector("#probe-records li") && !document.querySelector("#probe-records li.muted")'), "probe records");
      const text = await panelEval('document.getElementById("probe-records").textContent');
      assert.match(text, /fixture\.probe/);
    });

    test("an unsafe editor template produces no link; the safe default does", async () => {
      await clickTab("components");
      await panelEval(`Array.from(document.querySelectorAll("#tree button")).find((b) => b.textContent.includes("key 42")).click()`);
      await until(() => panelEval('document.querySelector("#detail h2") && document.querySelector("#detail h2").textContent === "CartRow"'), "CartRow details");
      const good = await panelEval('document.querySelector("#detail a") ? document.querySelector("#detail a").getAttribute("href") : ""');
      // An editor can open only an absolute path, so the link must name the real file.
      const main = path.join(repo, "devtools-extension", "test", "fixture", "main.go").split(path.sep).join("/").replace(/^\//, "");
      assert.ok(decodeURI(good).startsWith("vscode://file/" + main + ":"), "the default link is the absolute path: " + good);
      await panelEval(`(function () {
        var e = document.getElementById("editor");
        e.value = "javascript:alert(document.cookie)//{file}:{line}";
        e.dispatchEvent(new Event("change"));
      })()`);
      await until(() => panelEval('!document.querySelector("#detail a") && document.getElementById("detail").textContent.includes("no safe editor link")'), "the unsafe template to be refused");
      await panelEval(`(function () {
        var e = document.getElementById("editor");
        e.value = "vscode://file/{path}:{line}";
        e.dispatchEvent(new Event("change"));
      })()`);
      await until(() => panelEval('!!document.querySelector("#detail a")'), "the default link to return");
    });

    test("the panel runs under its strict CSP with no violations", async () => {
      const v = await panelEval("window.__cspViolations.slice()");
      assert.deepEqual(v, [], "securitypolicyviolation events");
      assert.deepEqual(panelExceptions, [], "uncaught exceptions in the panel");
    });

    test("the panel has no permissions and a strict CSP in its manifest", () => {
      const manifest = JSON.parse(fs.readFileSync(path.join(repo, "devtools-extension", "manifest.json"), "utf8"));
      assert.deepEqual(manifest.permissions, []);
      assert.match(manifest.content_security_policy.extension_pages, /script-src 'self'/);
    });

    test("the panel reports an unavailable bridge when the page has no __FW_DEVTOOLS__", async () => {
      // A build without -tags fwdev has no __FW_DEVTOOLS__ (the fixture compiles both ways).
      // The page is changed in place here, so this runs last.
      await evalFixture("delete window.__FW_DEVTOOLS__");
      await until(() => panelEval('document.getElementById("status").textContent.includes("-tags fwdev")'), "the unavailable status line");
    });
  });
}
