package tools

import (
	"bytes"
	"strings"
	"testing"
)

func testLEB(n int) []byte {
	var out []byte
	for {
		b := byte(n & 0x7f)
		n >>= 7
		if n == 0 {
			return append(out, b)
		}
		out = append(out, b|0x80)
	}
}

func testSection(id byte, content []byte) []byte {
	out := []byte{id}
	out = append(out, testLEB(len(content))...)
	return append(out, content...)
}

// testModule builds a tiny module with one function, named by the name
// section when name is not empty.
func testModule(name string, bodyPad int) []byte {
	mod := []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}
	mod = append(mod, testSection(1, []byte{0x01, 0x60, 0x00, 0x00})...)
	mod = append(mod, testSection(3, []byte{0x01, 0x00})...)
	body := append([]byte{0x00}, bytes.Repeat([]byte{0x01}, bodyPad)...) // locals, nops
	body = append(body, 0x0b)
	code := append([]byte{0x01}, testLEB(len(body))...)
	code = append(code, body...)
	mod = append(mod, testSection(10, code)...)
	if name == "" {
		return mod
	}
	// name section: "name" custom section with subsection 1 (function names).
	var sub []byte
	sub = append(sub, 0x01)                  // one function name
	sub = append(sub, 0x00)                  // index 0
	sub = append(sub, testLEB(len(name))...) // name length
	sub = append(sub, name...)
	nameSec := append([]byte{0x04, 'n', 'a', 'm', 'e', 0x01}, testLEB(len(sub))...)
	nameSec = append(nameSec, sub...)
	mod = append(mod, testSection(0, nameSec)...)
	return mod
}

func TestParseWasmBreakdownRowsSumToTotal(t *testing.T) {
	const pkg = "example.com/app/pkg"
	mod := testModule(MangleSymbolName(pkg)+".Fn", 40)
	got, err := ParseWasmBreakdown(mod, []string{pkg, "example.com/other"})
	if err != nil {
		t.Fatalf("ParseWasmBreakdown: %v", err)
	}
	if got.TotalBytes != int64(len(mod)) {
		t.Fatalf("TotalBytes = %d, want %d", got.TotalBytes, len(mod))
	}
	if !got.NamesPresent {
		t.Fatal("NamesPresent = false, want true for a module with a name section")
	}
	var sum int64
	var found bool
	for _, row := range got.Packages {
		sum += row.Bytes
		if row.Package == pkg {
			found = true
			if row.Bytes <= 0 {
				t.Fatalf("package row %q has %d bytes", pkg, row.Bytes)
			}
		}
	}
	if !found {
		t.Fatalf("no row for %q in %+v", pkg, got.Packages)
	}
	if sum != got.TotalBytes {
		t.Fatalf("rows sum to %d, total is %d", sum, got.TotalBytes)
	}
}

func TestParseWasmBreakdownUnnamedModuleHasOtherOnly(t *testing.T) {
	mod := testModule("", 8)
	got, err := ParseWasmBreakdown(mod, []string{"example.com/app/pkg"})
	if err != nil {
		t.Fatalf("ParseWasmBreakdown: %v", err)
	}
	if got.NamesPresent {
		t.Fatal("NamesPresent = true for a module without a name section")
	}
	var sum int64
	for _, row := range got.Packages {
		sum += row.Bytes
	}
	if sum != got.TotalBytes {
		t.Fatalf("rows sum to %d, total is %d", sum, got.TotalBytes)
	}
}

func TestParseWasmBreakdownRejectsNonWasm(t *testing.T) {
	if _, err := ParseWasmBreakdown([]byte("not wasm at all"), nil); err == nil {
		t.Fatal("expected an error for a non-wasm input")
	}
}

func TestSizeTableShowsTotalAndWarnsOnMismatch(t *testing.T) {
	rep := SizeReport{RawBytes: 300, Packages: []PackageSize{{Package: "a", Bytes: 100}, {Package: "b", Bytes: 200}}}
	out := SizeTable(rep)
	if !strings.Contains(out, "TOTAL") || strings.Contains(out, "warning") {
		t.Fatalf("balanced table: %q", out)
	}
	rep.RawBytes = 301
	if out := SizeTable(rep); !strings.Contains(out, "warning: rows sum to 300 but the module is 301 bytes") {
		t.Fatalf("mismatch not reported: %q", out)
	}
	if SizeTable(SizeReport{}) != "" {
		t.Fatal("empty report should print nothing")
	}
}
