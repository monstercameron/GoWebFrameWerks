package perf

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/binary"
	"slices"
	"strings"
)

// CallFrame is the Runtime.CallFrame of a CPU profile node.
type CallFrame struct {
	FunctionName string `json:"functionName"`
	URL          string `json:"url"`
	LineNumber   int    `json:"lineNumber"`
	ColumnNumber int    `json:"columnNumber"`
}

// ProfileNode is one node of the call tree a CPU profile samples.
type ProfileNode struct {
	ID        int       `json:"id"`
	CallFrame CallFrame `json:"callFrame"`
	Children  []int     `json:"children,omitempty"`
}

// CPUProfile is the Profiler.Profile object Profiler.stop returns.
type CPUProfile struct {
	Nodes      []ProfileNode `json:"nodes"`
	StartTime  float64       `json:"startTime"`
	EndTime    float64       `json:"endTime"`
	Samples    []int         `json:"samples"`
	TimeDeltas []float64     `json:"timeDeltas"`
}

// FunctionCost is one function's share of the sampled CPU time.
type FunctionCost struct {
	Name string `json:"name"`
	// File and Line are the Go source position of a WebAssembly function that
	// the line table mapped: the line where most of its self time was sampled.
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	// SelfMs is time spent in the function itself.
	SelfMs float64 `json:"selfMs"`
	// TotalMs also counts the functions it called.
	TotalMs float64 `json:"totalMs"`
	SelfPct float64 `json:"selfPct"`
}

// ProfileSummary is the compact answer of fw_cpu_profile.
type ProfileSummary struct {
	DurationMs float64 `json:"durationMs"`
	// BusyMs is the sampled time the page was not idle.
	BusyMs  float64 `json:"busyMs"`
	Samples int     `json:"samples"`
	// Top ranks all functions by self time.
	Top []FunctionCost `json:"top"`
	// AppTop ranks the application module's own functions by total time, so the
	// function that made an interaction slow shows even when it spends the time
	// in library calls.
	AppTop []FunctionCost `json:"appTop"`
	// Warnings says why a part of the answer is missing, such as a WebAssembly
	// module whose Go line table could not be read. The answer still holds
	// the names.
	Warnings []string `json:"warnings,omitempty"`
}

// GoLocation is the Go source position of a WebAssembly frame.
type GoLocation struct {
	Function string
	File     string
	Line     int
}

// Names turns the names of a WebAssembly name section back into Go names. The Go
// linker replaces every character outside [A-Za-z0-9_.] with "_", which loses
// the slashes of import paths and the parentheses of method receivers.
type Names struct {
	// AppModule is the module path of the application.
	AppModule string
	// Modules are other module paths whose names should be restored.
	Modules []string
	// Locate maps a WebAssembly frame to its Go source position. It reports
	// false when the frame cannot be mapped, and the frame keeps its name.
	Locate func(CallFrame) (GoLocation, bool)
}

// sanitize applies the Go linker's replacement to a module path.
func sanitizeName(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '.':
			return r
		}
		return '_'
	}, s)
}

// Go restores a name section entry. A name from no known module is returned unchanged.
func (n Names) Go(name string) string {
	best, bestLen := "", 0
	for _, m := range append([]string{n.AppModule}, n.Modules...) {
		s := sanitizeName(m)
		if m == "" || len(s) <= bestLen || !strings.HasPrefix(name, s) {
			continue
		}
		rest := name[len(s):]
		if rest == "" || (rest[0] != '.' && rest[0] != '_') {
			continue
		}
		best, bestLen = m, len(s)
	}
	if bestLen == 0 {
		return restoreReceiver(name)
	}
	rest := name[bestLen:]
	// The rest of the import path ends at the first dot; its separators were slashes.
	if i := strings.IndexByte(rest, '.'); i > 0 {
		rest = strings.ReplaceAll(rest[:i], "_", "/") + rest[i:]
	}
	return restoreReceiver(best + rest)
}

// restoreReceiver rewrites "pkg.__T_.M" to "pkg.(*T).M".
func restoreReceiver(name string) string {
	i := strings.Index(name, ".__")
	if i < 0 {
		return name
	}
	rest := name[i+3:]
	j := strings.Index(rest, "_.")
	if j <= 0 {
		return name
	}
	return name[:i] + ".(*" + rest[:j] + ")." + rest[j+2:]
}

// isApp reports whether a restored name belongs to the application module.
func (n Names) isApp(name string) bool {
	if strings.HasPrefix(name, "main.") {
		return true
	}
	if n.AppModule == "" || !strings.HasPrefix(name, n.AppModule) {
		return false
	}
	rest := name[len(n.AppModule):]
	return rest != "" && (rest[0] == '.' || rest[0] == '/')
}

// Pseudo-frames V8 adds to every profile.
const (
	frameRoot    = "(root)"
	frameIdle    = "(idle)"
	frameProgram = "(program)"
)

type stack struct {
	frames []int // indexes into the function table, leaf first
	count  int64
	nanos  int64
}

type function struct {
	name, system, url string
	line              int
	// goSource reports that the function's name, file and line come from the
	// Go line table, not from the browser.
	goSource bool
}

// Convert turns a CDP CPU profile into a gzipped pprof protobuf and its
// summary. Idle samples are left out of the pprof data, as in a Go CPU profile.
func Convert(p CPUProfile, names Names, topN int, startUnixNanos int64) ([]byte, ProfileSummary, error) {
	if len(p.Nodes) == 0 || len(p.Samples) == 0 {
		return nil, ProfileSummary{}, &Error{Code: CodeRecord, Message: "the browser returned a CPU profile with no samples"}
	}
	if topN <= 0 {
		topN = 10
	}
	byID := make(map[int]*ProfileNode, len(p.Nodes))
	parent := make(map[int]int, len(p.Nodes))
	for i := range p.Nodes {
		n := &p.Nodes[i]
		byID[n.ID] = n
		for _, c := range n.Children {
			parent[c] = n.ID
		}
	}

	var funcs []function
	index := map[function]int{}
	funcOf := func(f CallFrame) int {
		name := f.FunctionName
		if name == "" {
			name = "(anonymous)"
		}
		key := function{name: names.Go(name), system: name, url: f.URL, line: max(f.LineNumber+1, 0)}
		// WebAssembly frames carry a byte offset, not a source line.
		if strings.HasPrefix(f.URL, "wasm:") || strings.HasSuffix(f.URL, ".wasm") {
			key.line = 0
			if names.Locate != nil {
				if loc, ok := names.Locate(f); ok {
					key = function{name: loc.Function, system: name, url: loc.File, line: loc.Line, goSource: true}
				}
			}
		}
		i, ok := index[key]
		if !ok {
			i = len(funcs)
			funcs = append(funcs, key)
			index[key] = i
		}
		return i
	}

	stacks := map[int]*stack{}
	var order []int
	var busy int64
	for i, id := range p.Samples {
		node, ok := byID[id]
		if !ok {
			continue
		}
		var nanos int64
		if i < len(p.TimeDeltas) && p.TimeDeltas[i] > 0 {
			nanos = int64(p.TimeDeltas[i] * 1000)
		}
		if fn := node.CallFrame.FunctionName; fn == frameIdle || fn == frameProgram || fn == frameRoot {
			continue
		}
		busy += nanos
		s := stacks[id]
		if s == nil {
			s = &stack{}
			for cur, seen := id, 0; seen <= len(p.Nodes); seen++ {
				n := byID[cur]
				if n == nil || n.CallFrame.FunctionName == frameRoot {
					break
				}
				s.frames = append(s.frames, funcOf(n.CallFrame))
				up, ok := parent[cur]
				if !ok {
					break
				}
				cur = up
			}
			stacks[id] = s
			order = append(order, id)
		}
		s.count++
		s.nanos += nanos
	}

	// A Go-mapped function can appear at several lines, so the summary groups
	// those entries by name and file. Each other function is its own group.
	groupOf := make([]int, len(funcs))
	groupKey := map[string]int{}
	var reps []int // reps[g] is the first function of group g
	for i, f := range funcs {
		if !f.goSource {
			groupOf[i] = len(reps)
			reps = append(reps, i)
			continue
		}
		key := f.name + "\x00" + f.url
		g, ok := groupKey[key]
		if !ok {
			g = len(reps)
			groupKey[key] = g
			reps = append(reps, i)
		}
		groupOf[i] = g
	}
	self := make([]int64, len(reps))
	total := make([]int64, len(reps))
	seen := make([]int, len(reps))
	selfByFunc := make([]int64, len(funcs))
	for i, id := range order {
		s := stacks[id]
		selfByFunc[s.frames[0]] += s.nanos
		self[groupOf[s.frames[0]]] += s.nanos
		for _, f := range s.frames {
			if g := groupOf[f]; seen[g] != i+1 { // count a recursive function once per stack
				seen[g] = i + 1
				total[g] += s.nanos
			}
		}
	}
	costs := make([]FunctionCost, len(reps))
	for g, r := range reps {
		f := funcs[r]
		costs[g] = FunctionCost{Name: f.name, SelfMs: round3(float64(self[g]) / 1e6), TotalMs: round3(float64(total[g]) / 1e6)}
		if f.goSource {
			best := -1
			for i := range funcs {
				if groupOf[i] == g && (best < 0 || selfByFunc[i] > selfByFunc[best]) {
					best = i
				}
			}
			costs[g].File, costs[g].Line = funcs[r].url, funcs[best].line
		}
		if busy > 0 {
			costs[g].SelfPct = round3(float64(self[g]) * 100 / float64(busy))
		}
	}
	sum := ProfileSummary{
		DurationMs: round3((p.EndTime - p.StartTime) / 1000),
		BusyMs:     round3(float64(busy) / 1e6),
		Samples:    len(p.Samples),
	}
	spent := make([]FunctionCost, 0, len(costs))
	for _, c := range costs {
		if c.SelfMs > 0 {
			spent = append(spent, c)
		}
	}
	sum.Top = rank(spent, topN, func(c FunctionCost) float64 { return c.SelfMs })
	app := make([]FunctionCost, 0, len(costs))
	for _, c := range costs {
		if names.isApp(c.Name) {
			app = append(app, c)
		}
	}
	sum.AppTop = rank(app, topN, func(c FunctionCost) float64 { return c.TotalMs })

	raw := encodePprof(funcs, stacks, order, startUnixNanos, int64((p.EndTime-p.StartTime)*1000))
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		return nil, ProfileSummary{}, &Error{Code: CodeRecord, Message: "compress the profile", Cause: err}
	}
	if err := zw.Close(); err != nil {
		return nil, ProfileSummary{}, &Error{Code: CodeRecord, Message: "compress the profile", Cause: err}
	}
	return buf.Bytes(), sum, nil
}

// rank returns the n entries with the largest cost, ties by name.
func rank(in []FunctionCost, n int, cost func(FunctionCost) float64) []FunctionCost {
	out := append([]FunctionCost{}, in...)
	slices.SortFunc(out, func(a, b FunctionCost) int {
		return cmp.Or(cmp.Compare(cost(b), cost(a)), strings.Compare(a.Name, b.Name))
	})
	return out[:min(n, len(out))]
}

// The protobuf writers below cover the few wire types profile.proto needs.

func putVarint(b []byte, field int, v int64) []byte {
	if v == 0 {
		return b
	}
	b = binary.AppendUvarint(b, uint64(field)<<3)
	return binary.AppendUvarint(b, uint64(v))
}

func putBytes(b []byte, field int, v []byte) []byte {
	b = binary.AppendUvarint(b, uint64(field)<<3|2)
	b = binary.AppendUvarint(b, uint64(len(v)))
	return append(b, v...)
}

// encodePprof writes the profile.proto message of github.com/google/pprof. Each
// function has one location, and both use the function index plus one as ID.
func encodePprof(funcs []function, stacks map[int]*stack, order []int, startNanos, durationNanos int64) []byte {
	table := []string{""}
	ids := map[string]int64{"": 0}
	str := func(s string) int64 {
		i, ok := ids[s]
		if !ok {
			i = int64(len(table))
			table = append(table, s)
			ids[s] = i
		}
		return i
	}
	valueType := func(typ, unit string) []byte {
		return putVarint(putVarint(nil, 1, str(typ)), 2, str(unit))
	}

	var out []byte
	out = putBytes(out, 1, valueType("samples", "count"))
	out = putBytes(out, 1, valueType("cpu", "nanoseconds"))
	for _, id := range order {
		s := stacks[id]
		var locs, vals []byte
		for _, f := range s.frames {
			locs = binary.AppendUvarint(locs, uint64(f+1))
		}
		vals = binary.AppendUvarint(vals, uint64(s.count))
		vals = binary.AppendUvarint(vals, uint64(s.nanos))
		out = putBytes(out, 2, putBytes(putBytes(nil, 1, locs), 2, vals))
	}
	mapping := putVarint(nil, 1, 1)
	mapping = putVarint(mapping, 5, str("client.wasm"))
	mapping = putVarint(mapping, 7, 1) // has_functions
	out = putBytes(out, 3, mapping)
	for i, f := range funcs {
		line := putVarint(putVarint(nil, 1, int64(i+1)), 2, int64(f.line))
		loc := putVarint(putVarint(nil, 1, int64(i+1)), 2, 1)
		out = putBytes(out, 4, putBytes(loc, 4, line))
	}
	for i, f := range funcs {
		fn := putVarint(nil, 1, int64(i+1))
		fn = putVarint(fn, 2, str(f.name))
		fn = putVarint(fn, 3, str(f.system))
		fn = putVarint(fn, 4, str(f.url))
		fn = putVarint(fn, 5, int64(f.line))
		out = putBytes(out, 5, fn)
	}
	period := valueType("cpu", "nanoseconds")
	for _, s := range table {
		out = putBytes(out, 6, []byte(s))
	}
	out = putVarint(out, 9, startNanos)
	out = putVarint(out, 10, durationNanos)
	out = putBytes(out, 11, period)
	out = putVarint(out, 12, int64(SamplingIntervalMicros)*1000)
	return out
}

// SamplingIntervalMicros is the CPU sampling period fw_cpu_profile asks for.
const SamplingIntervalMicros = 200
