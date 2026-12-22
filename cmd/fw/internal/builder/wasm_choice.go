package builder

import (
	"bytes"
	"fmt"

	"github.com/andybalholm/brotli"
)

// brotliLevel is the compression level of every .br file. Only tests change it.
var brotliLevel = brotli.BestCompression

// wasmOptResult is the Wasm the build ships, with the symbol map that matches
// it, and the notes and warnings the build reports.
type wasmOptResult struct {
	// Bytes is the module to serve. It is the Binaryen output or the raw module,
	// whichever is smaller after Brotli.
	Bytes []byte
	// Sym maps the function indices of Bytes. It is nil when the raw module is
	// shipped, because the raw module has no symbol map of its own.
	Sym      []byte
	Notes    []string
	Warnings []string
}

// brotliSize returns the length of data after Brotli at the quality the release
// precompresses with, so the comparison matches what a browser downloads.
func brotliSize(data []byte) (int, error) {
	var buf bytes.Buffer
	bw := brotli.NewWriterLevel(&buf, brotliLevel)
	if _, err := bw.Write(data); err != nil {
		return 0, err
	}
	if err := bw.Close(); err != nil {
		return 0, err
	}
	return buf.Len(), nil
}

// chooseWasm keeps the Binaryen output only when it is smaller than the raw
// module after Brotli. A Binaryen pass can shrink the raw binary and still
// grow the download, and the download is what the visitor pays for. The note
// reports both sizes.
func chooseWasm(raw, optimized, sym []byte) (wasmOptResult, error) {
	rawBr, err := brotliSize(raw)
	if err != nil {
		return wasmOptResult{}, fmt.Errorf("brotli size of raw wasm: %w", err)
	}
	optBr, err := brotliSize(optimized)
	if err != nil {
		return wasmOptResult{}, fmt.Errorf("brotli size of wasm-opt output: %w", err)
	}
	if optBr < rawBr {
		return wasmOptResult{
			Bytes: optimized,
			Sym:   sym,
			Notes: []string{fmt.Sprintf("wasm: %d bytes raw, %d bytes brotli without wasm-opt; %d bytes raw, %d bytes brotli with wasm-opt -Oz; shipped wasm-opt -Oz",
				len(raw), rawBr, len(optimized), optBr)},
		}, nil
	}
	return wasmOptResult{
		Bytes: raw,
		Notes: []string{fmt.Sprintf("wasm: %d bytes raw, %d bytes brotli without wasm-opt; %d bytes raw, %d bytes brotli with wasm-opt -Oz; shipped without wasm-opt, which is the smaller download",
			len(raw), rawBr, len(optimized), optBr)},
	}, nil
}
