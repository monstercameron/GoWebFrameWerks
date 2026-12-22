// Builds the store package: a zip of the runtime files only, with STORE-method entries
// and DEFLATE compression, written to dist/ (or the path given as the first argument).
// Runs the checks first and refuses to pack a failing tree. The zip is unsigned; the
// Chrome Web Store signs it on upload, so nothing here needs a key or an account.
import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";
import { execFileSync } from "node:child_process";
import { readRuntime, root } from "./shared.mjs";

execFileSync(process.execPath, [path.join(root, "scripts", "check.mjs")], { stdio: "inherit" });

function u16(n) { const b = Buffer.alloc(2); b.writeUInt16LE(n); return b; }
function u32(n) { const b = Buffer.alloc(4); b.writeUInt32LE(n >>> 0); return b; }

// zipEntries builds a zip archive in memory. Dates are fixed so the same tree always
// packs to the same bytes.
export function zipEntries(entries) {
  const DOS_DATE = ((2026 - 1980) << 9) | (1 << 5) | 1;
  const local = [];
  const central = [];
  let offset = 0;
  for (const { name, data } of entries) {
    const nameBuf = Buffer.from(name, "utf8");
    const comp = zlib.deflateRawSync(data, { level: 9 });
    const crc = zlib.crc32(data);
    const header = Buffer.concat([
      u32(0x04034b50), u16(20), u16(0x0800), u16(8), u16(0), u16(DOS_DATE),
      u32(crc), u32(comp.length), u32(data.length), u16(nameBuf.length), u16(0), nameBuf
    ]);
    local.push(header, comp);
    central.push(Buffer.concat([
      u32(0x02014b50), u16(20), u16(20), u16(0x0800), u16(8), u16(0), u16(DOS_DATE),
      u32(crc), u32(comp.length), u32(data.length), u16(nameBuf.length), u16(0), u16(0),
      u16(0), u16(0), u32(0), u32(offset), nameBuf
    ]));
    offset += header.length + comp.length;
  }
  const cd = Buffer.concat(central);
  const end = Buffer.concat([
    u32(0x06054b50), u16(0), u16(0), u16(entries.length), u16(entries.length),
    u32(cd.length), u32(offset), u16(0)
  ]);
  return Buffer.concat([...local, cd, end]);
}

const out = process.argv[2] || path.join(root, "dist", "gowebframewerks-devtools.zip");
const files = readRuntime().sort((a, b) => (a.rel < b.rel ? -1 : 1));
fs.mkdirSync(path.dirname(out), { recursive: true });
fs.writeFileSync(out, zipEntries(files.map((f) => ({ name: f.rel, data: f.data }))));
console.log("pack: wrote " + out + " (" + files.length + " files)");
