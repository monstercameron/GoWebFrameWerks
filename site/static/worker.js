"use strict";

self.onmessage = async function (ev) {
  const msg = ev.data;
  if (!msg || msg.type !== "fw-init") return;
  try {
    if (msg.wasmExecURL) importScripts(msg.wasmExecURL);
    const go = new Go();
    const inst = await WebAssembly.instantiate(msg.module, go.importObject);
    go.run(inst);
  } catch (err) {
    self.postMessage({ ready: false, code: "FW-PARALLEL-WORKER-DIED", error: String(err) });
  }
};
