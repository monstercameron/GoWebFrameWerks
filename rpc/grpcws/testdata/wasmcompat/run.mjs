// Runs one Wasm client in Node, which provides the WebSocket global the
// grpcws Wasm client uses. Usage: node run.mjs WASM_EXEC.js CLIENT.wasm WS_URL
import fs from "node:fs";
import vm from "node:vm";

const [wasmExecPath, wasmPath, wsURL] = process.argv.slice(2);
vm.runInThisContext(fs.readFileSync(wasmExecPath, "utf8"));
globalThis.__fwCompatURL = wsURL;
globalThis.__fwCompatDone = (json) => {
  process.stdout.write(json + "\n");
  process.exit(0);
};
const go = new globalThis.Go();
const { instance } = await WebAssembly.instantiate(fs.readFileSync(wasmPath), go.importObject);
go.run(instance);
