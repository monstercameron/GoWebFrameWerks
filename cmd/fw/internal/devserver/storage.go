package devserver

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// Bounds on one storage read.
const (
	defaultStorageLimit = 100
	maxStorageLimit     = 500
)

// storageScript reads or clears the page's own storage. It returns raw values:
// every one is redacted in Go before it leaves the dev server.
const storageScript = `(async (q) => {
  const out = { origin: location.origin };
  const CAP = 65536;
  const cut = (s) => s.length > CAP ? s.slice(0, CAP) : s;
  const json = (v) => { try { return cut(JSON.stringify(v, (k, x) => typeof x === "bigint" ? String(x) : x) ?? String(v)); } catch (e) { return String(v); } };
  const req = (r) => new Promise((ok, no) => { r.onsuccess = () => ok(r.result); r.onerror = () => no(r.error); r.onblocked = () => no(new Error("blocked by an open connection")); });
  const open = (name) => req(indexedDB.open(name));
  if (q.area === "localStorage" || q.area === "sessionStorage") {
    const s = window[q.area];
    if (q.op === "clear") {
      if (q.key) { out.cleared = s.getItem(q.key) === null ? 0 : 1; s.removeItem(q.key); }
      else {
        // The dev client's own keys stay: they name this managed session.
        const mine = Object.keys(s).filter((k) => !k.startsWith("fw_"));
        out.cleared = mine.length;
        mine.forEach((k) => s.removeItem(k));
      }
      return out;
    }
    let keys = [];
    for (let i = 0; i < s.length; i++) keys.push(s.key(i));
    if (q.key) keys = keys.filter((k) => k === q.key);
    keys.sort();
    out.truncated = keys.length > q.limit;
    out.entries = keys.slice(0, q.limit).map((k) => ({ key: k, size: s.getItem(k).length, value: q.op === "get" ? cut(s.getItem(k)) : "" }));
    return out;
  }
  if (q.area === "indexedDB") {
    const all = await indexedDB.databases();
    if (q.op === "clear") {
      let n = 0;
      if (q.store) {
        if (!all.some((d) => d.name === q.database)) return out;
        const db = await open(q.database);
        try {
          const tx = db.transaction(q.store, "readwrite");
          n = await req(tx.objectStore(q.store).count());
          await req(tx.objectStore(q.store).clear());
        } finally { db.close(); }
      } else {
        for (const d of all) {
          if (q.database && d.name !== q.database) continue;
          await req(indexedDB.deleteDatabase(d.name));
          n++;
        }
      }
      out.cleared = n;
      return out;
    }
    if (q.op === "get") {
      if (!q.database || !q.store) throw new Error("get needs database and store");
      if (!all.some((d) => d.name === q.database)) return out;
      const db = await open(q.database);
      try {
        const st = db.transaction(q.store, "readonly").objectStore(q.store);
        const keys = await req(st.getAllKeys());
        const values = await req(st.getAll());
        let rows = keys.map((k, i) => ({ key: typeof k === "string" ? k : json(k), value: json(values[i]) }));
        if (q.key) rows = rows.filter((r) => r.key === q.key);
        out.truncated = rows.length > q.limit;
        out.entries = rows.slice(0, q.limit);
      } finally { db.close(); }
      return out;
    }
    out.databases = [];
    for (const d of all.slice(0, q.limit)) {
      const db = await open(d.name);
      try {
        const stores = [];
        for (const name of Array.from(db.objectStoreNames)) {
          stores.push({ name, count: await req(db.transaction(name, "readonly").objectStore(name).count()) });
        }
        out.databases.push({ name: d.name, version: db.version, stores });
      } finally { db.close(); }
    }
    return out;
  }
  if (q.area === "cacheStorage") {
    const names = (await caches.keys()).filter((n) => !q.cache || n === q.cache);
    if (q.op === "clear") {
      let n = 0;
      for (const name of names) {
        if (q.key) { if (await (await caches.open(name)).delete(q.key)) n++; }
        else if (await caches.delete(name)) n++;
      }
      out.cleared = n;
      return out;
    }
    if (q.op === "get") {
      if (!q.key) throw new Error("get needs key, the cached URL");
      out.entries = [];
      for (const name of names) {
        const res = await (await caches.open(name)).match(q.key);
        if (!res) continue;
        const type = res.headers.get("content-type") || "";
        const text = /json|text|javascript|xml|urlencoded/.test(type) ? cut(await res.text()) : "";
        out.entries.push({ key: res.url || q.key, status: res.status, value: text, size: text.length });
      }
      return out;
    }
    out.caches = [];
    for (const name of names) {
      const urls = (await (await caches.open(name)).keys()).map((r) => r.url);
      out.truncated = out.truncated || urls.length > q.limit;
      out.caches.push({ name, urls: urls.slice(0, q.limit) });
    }
    return out;
  }
  const regs = navigator.serviceWorker ? await navigator.serviceWorker.getRegistrations() : [];
  if (q.op === "clear") {
    let n = 0;
    for (const r of regs) if (await r.unregister()) n++;
    out.cleared = n;
    return out;
  }
  out.serviceWorkers = regs.map((r) => {
    const newest = r.installing || r.waiting || r.active;
    return {
      scope: r.scope, state: newest ? newest.state : "",
      installing: r.installing ? r.installing.scriptURL : "",
      waiting: r.waiting ? r.waiting.scriptURL : "",
      active: r.active ? r.active.scriptURL : "",
    };
  });
  return out;
})`

// evaluateState runs expression in the page, awaiting a promise, and decodes its
// value into out. A thrown exception is an error.
func evaluateState(ctx context.Context, page *cdp.Session, expression string, out any) error {
	ev, err := page.Evaluate(ctx, expression, true)
	if err != nil {
		return err
	}
	if ev.Exception != "" {
		line, _, _ := strings.Cut(ev.Exception, "\n")
		return newBrowserError("FW-MCP-BROWSER-STATE", "the page could not do it: "+telemetry.RedactText(line), nil)
	}
	return json.Unmarshal(ev.Value, out)
}

// redactValue applies the telemetry redaction rules to a stored value: a
// secret-named key hides the whole value, anything else is scrubbed and cut.
func redactValue(key, value string) string {
	if value == "" {
		return ""
	}
	if telemetry.IsSensitiveName(key) {
		return telemetry.Redacted
	}
	return telemetry.RedactBody(value)
}

// Storage implements mcpserver.AgentStateHub.
func (h *AgentHub) Storage(ctx context.Context, sessionID string, req mcpserver.StorageRequest) (mcpserver.StorageResult, error) {
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return mcpserver.StorageResult{}, err
	}
	if req.Limit <= 0 {
		req.Limit = defaultStorageLimit
	}
	req.Limit = min(req.Limit, maxStorageLimit)
	var res mcpserver.StorageResult
	if req.Area == mcpserver.AreaCookies {
		res, err = cookieStorage(ctx, mb.page, req)
	} else {
		var arg []byte
		if arg, err = json.Marshal(req); err == nil {
			err = evaluateState(ctx, mb.page, storageScript+"("+string(arg)+")", &res)
		}
	}
	if err != nil {
		return mcpserver.StorageResult{}, err
	}
	res.SessionID, res.Area, res.Op = mb.sessionID, req.Area, req.Op
	redactStorage(&res)
	return res, nil
}

// redactStorage scrubs everything a storage read returns.
func redactStorage(res *mcpserver.StorageResult) {
	for i := range res.Entries {
		e := &res.Entries[i]
		e.Value = redactValue(e.Key, e.Value)
		if res.Area == mcpserver.AreaCacheStorage {
			e.Key = telemetry.RedactURL(e.Key)
		} else {
			e.Key = telemetry.RedactText(e.Key)
		}
	}
	for i := range res.Caches {
		for j, u := range res.Caches[i].URLs {
			res.Caches[i].URLs[j] = telemetry.RedactURL(u)
		}
	}
	for i := range res.ServiceWorkers {
		w := &res.ServiceWorkers[i]
		w.Scope, w.Installing = telemetry.RedactURL(w.Scope), telemetry.RedactURL(w.Installing)
		w.Waiting, w.Active = telemetry.RedactURL(w.Waiting), telemetry.RedactURL(w.Active)
	}
}

// cookieStorage lists, reads or deletes the cookies the page's URL receives.
// Only the protocol sees HttpOnly cookies.
func cookieStorage(ctx context.Context, page *cdp.Session, req mcpserver.StorageRequest) (mcpserver.StorageResult, error) {
	var res mcpserver.StorageResult
	var out struct {
		Cookies []struct {
			Name     string `json:"name"`
			Value    string `json:"value"`
			Domain   string `json:"domain"`
			Path     string `json:"path"`
			HTTPOnly bool   `json:"httpOnly"`
			Secure   bool   `json:"secure"`
		} `json:"cookies"`
	}
	if err := page.Call(ctx, "Network.getCookies", nil, &out); err != nil {
		return res, err
	}
	for _, c := range out.Cookies {
		if req.Key != "" && c.Name != req.Key {
			continue
		}
		if req.Op == "clear" {
			err := page.Call(ctx, "Network.deleteCookies", map[string]any{"name": c.Name, "domain": c.Domain, "path": c.Path}, nil)
			if err != nil {
				return res, err
			}
			res.Cleared++
			continue
		}
		if len(res.Entries) == req.Limit {
			res.Truncated = true
			break
		}
		e := mcpserver.StorageEntry{Key: c.Name, Size: len(c.Value), Domain: c.Domain, Path: c.Path, HTTPOnly: c.HTTPOnly, Secure: c.Secure}
		if req.IncludeValues {
			e.Value = c.Value
		}
		res.Entries = append(res.Entries, e)
	}
	return res, nil
}
