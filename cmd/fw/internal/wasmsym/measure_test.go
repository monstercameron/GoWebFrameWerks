package wasmsym

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestMeasureCoarseness reports how precise Lookup is on real modules: for
// every instruction of every Go function it records whether the position is
// an exact resumed call, or a block whose source lines are ambiguous. It runs
// only when FW_WASMSYM_MEASURE lists module paths separated by commas, because
// the numbers come from modules the caller builds, and it logs the table that
// docs/wasm-line-mapping.md records.
func TestMeasureCoarseness(t *testing.T) {
	list := os.Getenv("FW_WASMSYM_MEASURE")
	if list == "" {
		t.Skip("set FW_WASMSYM_MEASURE to comma-separated .wasm paths to measure")
	}
	for _, path := range strings.Split(list, ",") {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		m, err := Open(data)
		if err != nil {
			t.Fatalf("%s: Open: %v", path, err)
		}
		st := measure(m)
		t.Logf("%s version=%s funcs=%d decodable=%d instrs=%d lookupErrors=%d calls=%d exactCalls=%d inexact=%d",
			filepath.Base(path), m.Version(), len(m.bodies), st.funcs, st.instrs, st.errs, st.calls, st.exactCalls, st.inexact)
		t.Logf("  inexact lines per block: 1=%d 2-3=%d 4-7=%d 8+=%d maxLines=%d maxBlockInstrs=%d",
			st.hist[0], st.hist[1], st.hist[2], st.hist[3], st.maxLines, st.maxBlock)
		for _, msg := range st.skipped {
			t.Logf("  skipped function: %s", msg)
		}
		for kind, n := range st.errKinds {
			t.Logf("  lookup error x%d: %s", n, kind)
		}
		t.Logf("  %s", fmt.Sprintf("exact %.1f%% of instructions; exact calls %.1f%% of calls; one-line blocks %.1f%% of inexact",
			pct(st.exact, st.instrs), pct(st.exactCalls, st.calls), pct(st.hist[0], st.inexact)))
	}
}

type measureStats struct {
	funcs, instrs, errs, calls, exactCalls, exact, inexact int
	hist                                                   [4]int
	maxLines, maxBlock                                     int
	errKinds                                               map[string]int
	skipped                                                []string
}

// errKind groups an error by its message with the numbers removed.
func errKind(err error) string {
	return regexp.MustCompile(`[0-9]+`).ReplaceAllString(err.Error(), "N")
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}

func measure(m *Module) measureStats {
	st := measureStats{errKinds: map[string]int{}}
	for k := range m.bodies {
		fi, ok := m.pcl.funcIndex(uint32(funcValueOffset + k))
		if !ok {
			st.skipped = append(st.skipped, fmt.Sprintf("wasm %d: not in the Go function table", m.numImports+k))
			continue
		}
		fn, err := m.pcl.function(fi)
		if err != nil {
			st.skipped = append(st.skipped, fmt.Sprintf("wasm %d: %v", m.numImports+k, err))
			continue
		}
		cb, err := m.body(k, fn)
		if err != nil {
			st.skipped = append(st.skipped, fmt.Sprintf("wasm %d %s: %v", m.numImports+k, fn.name, err))
			continue
		}
		st.funcs++
		// blockInstrs counts instructions per segment, the block-granular
		// unit a position falls in.
		blockInstrs := map[int32]int{}
		for _, in := range cb.instrs {
			blockInstrs[in.seg]++
		}
		for _, in := range cb.instrs {
			st.instrs++
			isCall := in.op == 0x10 || in.op == 0x11
			if isCall {
				st.calls++
			}
			frames, err := m.Lookup(uint32(m.numImports+k), in.off)
			if err != nil {
				st.errs++
				st.errKinds[errKind(err)]++
				continue
			}
			if frames[0].Exact {
				st.exact++
				if isCall {
					st.exactCalls++
				}
				continue
			}
			st.inexact++
			n := len(frames[0].Lines)
			if b := blockInstrs[in.seg]; b > st.maxBlock {
				st.maxBlock = b
			}
			if n > st.maxLines {
				st.maxLines = n
			}
			switch {
			case n <= 1:
				st.hist[0]++
			case n <= 3:
				st.hist[1]++
			case n <= 7:
				st.hist[2]++
			default:
				st.hist[3]++
			}
		}
	}
	return st
}
