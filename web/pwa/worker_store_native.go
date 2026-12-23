//go:build !js || !wasm

package pwa

// workerStoreJS is the part of the service worker that installs a version,
// activates it and answers requests from its store.
const workerStoreJS = `// fwHref returns the absolute address of raw without its fragment.
function fwHref(raw) {
  try {
    const url = new URL(raw, self.location.href);
    url.hash = "";
    return url.href;
  } catch (_) {
    return raw;
  }
}

const FW_FILES = new Map(FW_SW_CONFIG.files.map((file) => [fwHref(file.url), file]));
const FW_SHELL = FW_SW_CONFIG.shell ? FW_FILES.get(fwHref(FW_SW_CONFIG.shell)) : undefined;
const FW_NETWORK = FW_SW_CONFIG.network.map((prefix) => {
  try {
    return new URL(prefix, self.location.href).pathname;
  } catch (_) {
    return prefix;
  }
});

// fwReason describes an error for the page, such as a full disk.
function fwReason(err) {
  const name = err && err.name;
  const text = String((err && err.message) || err);
  return name && name !== "Error" ? name + ": " + text : text;
}

// fwAnswerProblem says why an answer cannot be the file, or returns "".
function fwAnswerProblem(file, resp) {
  if (resp.status !== 200) {
    return "the server answered " + resp.status;
  }
  if (resp.redirected) {
    return "the server redirected to " + resp.url;
  }
  const type = (resp.headers.get("content-type") || "").split(";")[0].trim().toLowerCase();
  const html = type === "text/html" || type === "application/xhtml+xml";
  if (html && file.html === "no") {
    return "the server answered with an HTML page, such as a login or error page";
  }
  if (file.gzip) {
    return ""; // the type is that of the .gz file; its first bytes are checked
  }
  if (!html && file.html === "must") {
    return "the server answered with " + (type || "no content type") + " in place of an HTML page";
  }
  if (/^(application\/(wasm|pdf|zip)|image|font|audio|video|model)\b/.test(file.type || "") &&
      (type.startsWith("text/") || type === "application/json")) {
    return "the server answered with " + type + " in place of " + file.type;
  }
  if (html && !file.sha256 && /\b(private|no-store)\b/i.test(resp.headers.get("cache-control") || "")) {
    return "the server marks the page private or no-store, so it may be personal";
  }
  return "";
}

// fwPut stores an answer as the server sent it, so that the browser can keep
// compiled code with it. Only an answer that no store accepts is built anew.
async function fwPut(cache, file, resp) {
  if (!(resp.headers.get("vary") || "").includes("*")) {
    return cache.put(fwHref(file.url), resp);
  }
  const headers = new Headers(resp.headers);
  headers.delete("vary");
  return cache.put(fwHref(file.url), new Response(resp.body, { status: 200, headers: headers }));
}

// fwStore downloads one file, stores it and checks what is in the store. The
// caller drops the whole store when it throws.
async function fwStore(cache, file) {
  if (file.problem) {
    throw new Error(file.problem);
  }
  if (file.gzip && typeof DecompressionStream === "undefined") {
    throw new Error("this browser cannot unpack " + file.from);
  }
  let resp;
  try {
    // The HTTP cache may still hold the file of an older version.
    resp = await fetch(fwHref(file.from), { cache: "no-cache", credentials: "same-origin" });
  } catch (err) {
    throw new Error("cannot load " + file.from + ": " + fwReason(err));
  }
  const problem = fwAnswerProblem(file, resp);
  if (problem) {
    throw new Error("cannot use " + file.from + ": " + problem);
  }
  const encoded = resp.headers.get("content-encoding");
  try {
    await fwPut(cache, file, resp);
  } catch (err) {
    throw new Error("cannot store " + file.from + ": " + fwReason(err));
  }
  if (!file.gzip && !file.sha256) {
    return;
  }
  const stored = await cache.match(fwHref(file.url), { ignoreVary: true });
  if (!stored) {
    throw new Error("cannot store " + file.from + ": the browser dropped it");
  }
  const body = await stored.blob();
  if (file.gzip) {
    const magic = new Uint8Array(await body.slice(0, 2).arrayBuffer());
    if (magic[0] !== 0x1f || magic[1] !== 0x8b) {
      throw new Error("cannot use " + file.from + ": it did not arrive as gzip data" +
        (encoded ? "; the server must send it without Content-Encoding" : ""));
    }
  }
  if (file.sha256) {
    const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", await body.arrayBuffer()));
    const got = Array.from(digest, (b) => b.toString(16).padStart(2, "0")).join("");
    if (got !== file.sha256) {
      throw new Error("cannot use " + file.from + ": its SHA-256 is " + got + ", want " + file.sha256);
    }
  }
}

// FW_COMPLETE is stored last, so a store without it was left by an
// installation that the browser stopped.
const FW_COMPLETE = fwHref("/_fw/store-complete");

async function fwIsComplete(cache) {
  const hrefs = [FW_COMPLETE, ...FW_FILES.keys()];
  const found = await Promise.all(hrefs.map((href) => cache.match(href, { ignoreVary: true })));
  return found.every(Boolean);
}

async function fwFill() {
  const cache = await caches.open(FW_SW_CONFIG.cacheName);
  if (await fwIsComplete(cache)) {
    return; // the same worker registered again; a page may be using the store
  }
  const queue = FW_SW_CONFIG.files.slice();
  const failures = [];
  const work = async () => {
    while (queue.length > 0 && failures.length === 0) {
      try {
        await fwStore(cache, queue.shift());
      } catch (err) {
        failures.push(err);
      }
    }
  };
  await Promise.all([work(), work(), work(), work()]);
  if (failures.length > 0) {
    throw failures[0];
  }
  await cache.put(FW_COMPLETE, new Response(""));
  // Writing into a store that was deleted meanwhile raises no error.
  if (!(await caches.has(FW_SW_CONFIG.cacheName))) {
    throw new Error("the store was deleted during the installation");
  }
}

// fwInstall stores every file or none, and tells the pages of the app why it
// failed: the browser reports only that the worker is gone.
async function fwInstall() {
  try {
    await fwFill();
  } catch (err) {
    await caches.delete(FW_SW_CONFIG.cacheName).catch(() => false);
    const scope = self.registration.scope;
    const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true }).catch(() => []);
    for (const client of windows) {
      if (client.url.startsWith(scope)) {
        client.postMessage({ type: "fw-sw-failed", reason: fwReason(err) });
      }
    }
    throw err;
  }
}

self.addEventListener("install", (event) => {
  event.waitUntil(fwInstall());
});

// fwCleanUp deletes the stores of the other versions of this app. While a newer
// worker is installing or waiting, one of them is its store, so they stay until
// that worker activates.
async function fwCleanUp() {
  if (self.registration.installing || self.registration.waiting) {
    return;
  }
  const names = await caches.keys();
  await Promise.all(names
    .filter((name) => name.startsWith(FW_SW_CONFIG.cachePrefix) && name !== FW_SW_CONFIG.cacheName)
    .map((name) => caches.delete(name)));
}

self.addEventListener("activate", (event) => {
  event.waitUntil(fwCleanUp().catch(() => undefined).then(() => self.clients.claim()));
});

self.addEventListener("message", (event) => {
  if (event.data && event.data.type === "SKIP_WAITING") {
    self.skipWaiting();
  }
});

// fwStored looks an address up in the store of this version only.
function fwStored(href) {
  return caches.match(href, { cacheName: FW_SW_CONFIG.cacheName, ignoreVary: true }).catch(() => undefined);
}

// fwServe turns a stored answer into the one for the page. An answer that needs
// no change is passed on as it is.
function fwServe(file, stored) {
  if (!file) {
    return stored;
  }
  const type = (stored.headers.get("content-type") || "").split(";")[0].trim().toLowerCase();
  const wrongType = file.type && type !== file.type &&
    (file.type === "application/wasm" || !type || type === "application/octet-stream");
  if (!file.gzip && !wrongType) {
    return stored;
  }
  const headers = new Headers(stored.headers);
  for (const name of ["content-encoding", "content-length", "content-disposition", "accept-ranges", "vary"]) {
    headers.delete(name); // these describe the file as the server sent it
  }
  headers.set("content-type", file.type || "application/octet-stream");
  const body = file.gzip ? stored.body.pipeThrough(new DecompressionStream("gzip")) : stored.body;
  return new Response(body, { status: 200, headers: headers });
}

// fwOneVersion reports whether an address can only ever mean one version of a
// file, so that a stored copy fits the page of any version.
function fwOneVersion(url, resp) {
  return /\.[0-9a-f]{8,}\./.test(url.pathname) ||
    /\bimmutable\b/i.test(resp.headers.get("cache-control") || "");
}

function fwOffline() {
  return new Response("<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\">" +
    "<meta name=\"viewport\" content=\"width=device-width\"><title>Offline</title></head>" +
    "<body><h1>You are offline</h1><p>This page is not stored on this device. " +
    "Connect to the network and load it again.</p></body></html>", {
    status: 503,
    statusText: "Offline",
    headers: { "Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-store" }
  });
}

// fwPage answers a navigation with Shell. If the browser lost the store, the
// page comes from the network.
async function fwPage(req) {
  const stored = await fwStored(fwHref(FW_SHELL.url));
  return stored ? fwServe(FW_SHELL, stored) : fetch(req).catch(fwOffline);
}

// fwFile answers a stored file, or a file of the framework that may be stored
// now because its address belongs to one version.
async function fwFile(event, url, file) {
  const req = event.request;
  const stored = await fwStored(url.href);
  if (stored && ((file && FW_SHELL) || fwOneVersion(url, stored))) {
    return fwServe(file, stored);
  }
  let resp;
  try {
    resp = await fetch(req);
  } catch (_) {
    if (stored) {
      return fwServe(file, stored);
    }
    return req.mode === "navigate" ? fwOffline() : Response.error();
  }
  if (stored && !resp.ok && file && file.from !== file.url) {
    return fwServe(file, stored); // the server may have only the file at From
  }
  if (!file && resp.status === 200 && !resp.redirected && fwOneVersion(url, resp)) {
    const copy = resp.clone();
    event.waitUntil(caches.has(FW_SW_CONFIG.cacheName)
      .then((here) => here && caches.open(FW_SW_CONFIG.cacheName).then((cache) => cache.put(url.href, copy)))
      .catch(() => undefined));
  }
  return resp;
}

self.addEventListener("fetch", (event) => {
  const req = event.request;
  if (req.method !== "GET") {
    return;
  }
  const url = new URL(req.url);
  if (url.origin !== self.location.origin || FW_NETWORK.some((prefix) => url.pathname.startsWith(prefix))) {
    return;
  }
  url.hash = "";
  const file = FW_FILES.get(url.href);
  if (req.mode === "navigate" && FW_SHELL && !(file && file.own) && !url.pathname.startsWith("/_fw/")) {
    event.respondWith(fwPage(req));
  } else if (file || url.pathname.startsWith("/_fw/assets/")) {
    event.respondWith(fwFile(event, url, file));
  } else if (req.mode === "navigate") {
    event.respondWith(fetch(req).catch(fwOffline));
  }
});

`
