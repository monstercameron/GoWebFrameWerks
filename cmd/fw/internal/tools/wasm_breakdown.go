package tools

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Row names for the rows that are not Go packages. Every breakdown ends with
// these, so the rows always add up to the file size.
const (
	wasmRowData  = "data section"
	wasmRowOther = "other (headers, tables, custom and unnamed)"
)

// WasmBreakdown attributes every byte of a Wasm module to a package. Function
// bodies are attributed by the name section; the data section and everything
// else are their own rows. The rows sum to TotalBytes exactly.

// The Go linker writes function names into the name section with every byte
// outside [A-Za-z0-9_.] replaced by "_", so "internal/abi.Name" is stored as
// "internal_abi.Name" and the package boundary of a path such as
// "github.com/x/app" cannot be read back. ParseWasmBreakdown therefore matches
// each name against the mangled import paths of the client's dependency
// graph, longest first, and puts a function that matches none into other.
type WasmBreakdown struct {
	TotalBytes int64
	// NamesPresent reports whether the name section named any function. A
	// release binary that was stripped has none, and then only the data and
	// other rows carry meaning.
	NamesPresent bool
	// Packages holds one row per Go package that owns a named function, sorted
	// by size. Their rows are followed by the data-section row and the other row.
	Packages []PackageSize
	// UnmatchedFunctions counts functions whose name matched no known package.
	UnmatchedFunctions int
}

// MangleSymbolName applies the Go linker's name-section rule to an import path
// or symbol.
func MangleSymbolName(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '_' || c == '.' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			b.WriteByte(c)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// packageForName returns the import path whose mangled form is the longest
// prefix of name followed by a dot. keys is sorted longest first.
func packageForName(name string, keys []string, byKey map[string]string) (string, bool) {
	for _, k := range keys {
		if len(name) > len(k) && name[len(k)] == '.' && strings.HasPrefix(name, k) {
			return byKey[k], true
		}
	}
	return "", false
}

// ParseWasmBreakdown reads a Wasm module and attributes its bytes. It walks the
// section table, counts imported functions so that function indexes line up with
// code bodies, and reads function names from the "name" custom section. It
// returns an error for anything that is not a version-1 module.
func ParseWasmBreakdown(data []byte, packages []string) (WasmBreakdown, error) {
	var out WasmBreakdown
	out.TotalBytes = int64(len(data))
	if len(data) < 8 || string(data[:4]) != "\x00asm" || binary.LittleEndian.Uint32(data[4:8]) != 1 {
		return out, errors.New("not a WebAssembly version 1 module")
	}

	var (
		importedFuncs int
		bodies        [][]byte // function bodies in code-section order, length prefix excluded
		bodyCost      []int64  // bytes each body costs in the file, length prefix included
		names         = map[int]string{}
		dataBytes     int64
	)
	pos := 8
	for pos < len(data) {
		id := data[pos]
		size, n, err := readULEB(data, pos+1)
		if err != nil {
			return out, fmt.Errorf("section at offset %d: %w", pos, err)
		}
		start := pos + 1 + n
		end := start + int(size)
		if size > uint64(len(data)) || end > len(data) {
			return out, fmt.Errorf("section %d at offset %d runs past the end of the module", id, pos)
		}
		payload := data[start:end]
		switch id {
		case 2: // import section
			count, err := countImportedFuncs(payload)
			if err != nil {
				return out, err
			}
			importedFuncs = count
		case 10: // code section
			bs, costs, err := readCodeBodies(payload)
			if err != nil {
				return out, err
			}
			bodies, bodyCost = bs, costs
		case 0: // custom section
			if name, sub, ok := splitCustomSection(payload); ok && name == "name" {
				readFunctionNames(sub, names)
			}
		case 11: // data section
			dataBytes += int64(end - pos)
		}
		pos = end
	}

	byKey := make(map[string]string, len(packages))
	keys := make([]string, 0, len(packages))
	for _, p := range packages {
		k := MangleSymbolName(p)
		if _, dup := byKey[k]; dup {
			continue
		}
		byKey[k] = p
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})

	funcSize := map[string]int64{}
	var attributed int64
	for i := range bodies {
		idx := importedFuncs + i
		name, ok := names[idx]
		if !ok || name == "" {
			continue
		}
		out.NamesPresent = true
		pkg, matched := packageForName(name, keys, byKey)
		if !matched {
			out.UnmatchedFunctions++
			continue
		}
		funcSize[pkg] += bodyCost[i]
		attributed += bodyCost[i]
	}

	for pkg, sz := range funcSize {
		out.Packages = append(out.Packages, PackageSize{Package: pkg, Bytes: sz})
	}
	sort.Slice(out.Packages, func(i, j int) bool {
		if out.Packages[i].Bytes != out.Packages[j].Bytes {
			return out.Packages[i].Bytes > out.Packages[j].Bytes
		}
		return out.Packages[i].Package < out.Packages[j].Package
	})
	out.Packages = append(out.Packages,
		PackageSize{Package: wasmRowData, Bytes: dataBytes},
		PackageSize{Package: wasmRowOther, Bytes: out.TotalBytes - dataBytes - attributed},
	)
	return out, nil
}

// readULEB decodes an unsigned LEB128 value at data[at:] and returns it with
// the number of bytes it used.
func readULEB(data []byte, at int) (uint64, int, error) {
	var v uint64
	var shift uint
	for i := 0; ; i++ {
		if at+i >= len(data) {
			return 0, 0, errors.New("truncated LEB128 value")
		}
		b := data[at+i]
		if shift >= 64 {
			return 0, 0, errors.New("LEB128 value is too long")
		}
		v |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return v, i + 1, nil
		}
		shift += 7
	}
}

// readName reads a length-prefixed UTF-8 name and returns it with the bytes used.
func readName(data []byte, at int) (string, int, error) {
	n, k, err := readULEB(data, at)
	if err != nil {
		return "", 0, err
	}
	if n > uint64(len(data)-at-k) {
		return "", 0, errors.New("name runs past its section")
	}
	return string(data[at+k : at+k+int(n)]), k + int(n), nil
}

// countImportedFuncs counts the function imports, which take the first function
// indexes before any defined function.
func countImportedFuncs(p []byte) (int, error) {
	count, n, err := readULEB(p, 0)
	if err != nil {
		return 0, err
	}
	at := n
	funcs := 0
	for i := uint64(0); i < count; i++ {
		_, k, err := readName(p, at)
		if err != nil {
			return 0, err
		}
		at += k
		_, k, err = readName(p, at)
		if err != nil {
			return 0, err
		}
		at += k
		if at >= len(p) {
			return 0, errors.New("truncated import entry")
		}
		kind := p[at]
		at++
		switch kind {
		case 0: // function: type index
			_, k, err := readULEB(p, at)
			if err != nil {
				return 0, err
			}
			at += k
			funcs++
		case 1: // table: reftype, limits
			at++
			k, err := skipLimits(p, at)
			if err != nil {
				return 0, err
			}
			at = k
		case 2: // memory: limits
			k, err := skipLimits(p, at)
			if err != nil {
				return 0, err
			}
			at = k
		case 3: // global: valtype, mutability
			at += 2
		default:
			return 0, fmt.Errorf("unknown import kind %d", kind)
		}
		if at > len(p) {
			return 0, errors.New("truncated import section")
		}
	}
	return funcs, nil
}

// skipLimits steps over a limits structure and returns the offset after it.
func skipLimits(p []byte, at int) (int, error) {
	if at >= len(p) {
		return 0, errors.New("truncated limits")
	}
	flag := p[at]
	at++
	_, k, err := readULEB(p, at)
	if err != nil {
		return 0, err
	}
	at += k
	if flag&1 != 0 {
		_, k, err := readULEB(p, at)
		if err != nil {
			return 0, err
		}
		at += k
	}
	return at, nil
}

// readCodeBodies splits the code section into function bodies and records what
// each one costs in the file: its length prefix plus its bytes.
func readCodeBodies(p []byte) ([][]byte, []int64, error) {
	count, n, err := readULEB(p, 0)
	if err != nil {
		return nil, nil, err
	}
	at := n
	bodies := make([][]byte, 0, count)
	costs := make([]int64, 0, count)
	for i := uint64(0); i < count; i++ {
		size, k, err := readULEB(p, at)
		if err != nil {
			return nil, nil, err
		}
		if size > uint64(len(p)-at-k) {
			return nil, nil, errors.New("function body runs past the code section")
		}
		start := at + k
		bodies = append(bodies, p[start:start+int(size)])
		costs = append(costs, int64(k)+int64(size))
		at = start + int(size)
	}
	return bodies, costs, nil
}

// splitCustomSection returns a custom section's name and the bytes after it.
func splitCustomSection(p []byte) (string, []byte, bool) {
	name, n, err := readName(p, 0)
	if err != nil {
		return "", nil, false
	}
	return name, p[n:], true
}

// readFunctionNames reads the function-name subsection (id 1) of the name
// section and fills names with function index to symbol name.
func readFunctionNames(p []byte, names map[int]string) {
	at := 0
	for at < len(p) {
		id := p[at]
		size, k, err := readULEB(p, at+1)
		if err != nil {
			return
		}
		start := at + 1 + k
		end := start + int(size)
		if size > uint64(len(p)) || end > len(p) {
			return
		}
		if id == 1 {
			count, c, err := readULEB(p, start)
			if err != nil {
				return
			}
			q := start + c
			for i := uint64(0); i < count; i++ {
				idx, c, err := readULEB(p, q)
				if err != nil {
					return
				}
				q += c
				name, c2, err := readName(p, q)
				if err != nil {
					return
				}
				q += c2
				names[int(idx)] = name
			}
		}
		at = end
	}
}
