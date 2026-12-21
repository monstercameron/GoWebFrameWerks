package devserver

// stateRPCJS is the part of ClientJS that answers the RPCs behind fw_signal_list,
// fw_signal_get, fw_signal_set, fw_owner_tree and fw_trace_causal (signals,
// signalSet, ownerTree and causal). The dev server asks the page for this state
// when a tool needs it, so it is always current. It reads window.__FW_DEVTOOLS__,
// which a -tags fwdev app exposes, and it must not contain a backtick.
const stateRPCJS = `
  const OWNER_TREE_LIMIT = 2000;

  function handleSignalsRPC() {
    const dt = requireDT("signals");
    return { signals: sanitizeSignals(dt.signals()) };
  }

  // handleSignalSetRPC restores one signal from JSON, so the value is decoded
  // into the signal's own Go type. setSignal would hand a JSON number to an
  // int signal as a float64, which the signal rejects.
  function handleSignalSetRPC(params) {
    const dt = requireDT("restoreSignals");
    const key = typeof params.key === "string" ? params.key : "";
    const snapshot = {};
    snapshot[key] = { fingerprint: "", value: params.value === undefined ? null : params.value };
    if (dt.restoreSignals(JSON.stringify(snapshot)) !== 1) {
      throw new Error("signal " + JSON.stringify(key) + " was not updated: no dev-keyed signal has that key, or the value does not fit its type");
    }
    const found = sanitizeSignals(requireDT("signals").signals()).find((s) => s.key === key);
    return { signal: found || { key: key, value: params.value } };
  }

  // handleOwnerTreeRPC builds the live rx.Owner hierarchy, naming the owners the
  // component registry knows. The registry also holds components whose owners
  // are not tracked as lifetimes, such as keyed list rows, so both are merged.
  function handleOwnerTreeRPC() {
    const dt = requireDT("ownerLifetimes");
    const live = (dt.ownerLifetimes() || []).filter((o) => o && !o.disposed);
    const owners = new Map();
    for (let i = 0; i < live.length; i++) {
      const o = live[i];
      owners.set(o.ownerId, { parentId: o.parentId, label: o.label });
    }
    const registered = typeof dt.components === "function" ? (dt.components() || []) : [];
    for (let i = 0; i < registered.length; i++) {
      const c = registered[i];
      const o = owners.get(c.ownerId) || { parentId: c.parentId, label: c.kind };
      o.component = c;
      owners.set(c.ownerId, o);
    }

    const nodes = new Map();
    for (const [id, o] of owners) {
      if (nodes.size >= OWNER_TREE_LIMIT) break;
      const c = o.component;
      nodes.set(id, {
        id: String(id),
        name: c ? c.name : (o.label || "owner"),
        kind: c ? c.kind : (o.label || "owner"),
        children: []
      });
    }
    const roots = [];
    for (const [id, node] of nodes) {
      const parent = nodes.get(owners.get(id).parentId);
      if (parent && parent !== node) parent.children.push(node);
      else roots.push(node);
    }
    return roots.length === 1 ? roots[0] : { id: "0", name: "runtime", kind: "root", children: roots };
  }

  function handleCausalRPC() {
    const dt = requireDT("causalTrace");
    const events = dt.causalTrace() || [];
    return {
      events: events.map((ev) => ({
        kind: String((ev && ev.kind) || ""),
        target: String((ev && ev.target) || ""),
        detail: String((ev && ev.detail) || "")
      }))
    };
  }
`
