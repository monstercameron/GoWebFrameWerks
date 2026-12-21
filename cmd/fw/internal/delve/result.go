package delve

import "strings"

// Place is a source position as the tools report it.
type Place struct {
	Function string `json:"function,omitempty"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

// Var is a variable in the compact form the tools return. Truncated is set
// when the value has more than was loaded, so an agent knows to ask again with
// a larger limit instead of trusting a partial list.
type Var struct {
	Name       string `json:"name,omitempty"`
	Type       string `json:"type,omitempty"`
	Value      string `json:"value,omitempty"`
	Len        int64  `json:"len,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	Unreadable string `json:"unreadable,omitempty"`
	Children   []Var  `json:"children,omitempty"`
}

// Go reflect.Kind values Delve reports in Variable.Kind.
const (
	kindArray  = 17
	kindMap    = 21
	kindSlice  = 23
	kindString = 24
)

// ConvertVar turns a Delve variable into the compact Var.
func ConvertVar(v Variable) Var {
	out := Var{
		Name:       v.Name,
		Type:       v.Type,
		Value:      v.Value,
		Unreadable: v.Unreadable,
	}
	switch v.Kind {
	case kindString:
		out.Len = v.Len
		out.Truncated = v.Len > int64(len(v.Value))
	case kindSlice, kindArray:
		out.Len = v.Len
		out.Truncated = v.Len > int64(len(v.Children))
	case kindMap:
		out.Len = v.Len
		out.Truncated = v.Len > int64(len(v.Children)/2)
	}
	if v.OnlyAddr {
		out.Truncated = true
	}
	if len(v.Children) > 0 {
		out.Children = ConvertVars(v.Children)
	}
	return out
}

// ConvertVars converts a list of Delve variables.
func ConvertVars(vs []Variable) []Var {
	out := make([]Var, 0, len(vs))
	for _, v := range vs {
		out = append(out, ConvertVar(v))
	}
	return out
}

func placeOf(file string, line int, fn *Function) Place {
	p := Place{File: file, Line: line}
	if fn != nil {
		p.Function = fn.Name
	}
	return p
}

// StopInfo describes where the program stopped after a command.
type StopInfo struct {
	// Reason is "breakpoint", "step", "halt" or "exited".
	Reason       string `json:"reason"`
	BreakpointID int    `json:"breakpointId,omitempty"`
	Exited       bool   `json:"exited"`
	// ExitStatus is set only when the program exited, so a status of 0 is shown.
	ExitStatus  *int   `json:"exitStatus,omitempty"`
	Location    *Place `json:"location,omitempty"`
	GoroutineID int64  `json:"goroutineId,omitempty"`
	// DlvReason is Delve's own stop reason text.
	DlvReason string `json:"dlvStopReason,omitempty"`
	// Output is the tail of the program's output; set only when it exited.
	Output string `json:"output,omitempty"`
}

// StackFrame is one frame of a stack in a Snapshot. Locals and Args are set for the selected
// frame only, to keep the answer small.
type StackFrame struct {
	Index  int    `json:"index"`
	Place  Place  `json:"location"`
	Locals []Var  `json:"locals,omitempty"`
	Args   []Var  `json:"args,omitempty"`
	Err    string `json:"error,omitempty"`
}

// GoroutineInfo is one goroutine in a Snapshot.
type GoroutineInfo struct {
	ID       int64  `json:"id"`
	Current  bool   `json:"current,omitempty"`
	Location Place  `json:"location"`
	Err      string `json:"error,omitempty"`
}

// Snapshot is the state fw_debug_state returns.
type Snapshot struct {
	// Status is "stopped" or "exited".
	Status string `json:"status"`
	// ExitStatus is set only when Status is "exited".
	ExitStatus  *int            `json:"exitStatus,omitempty"`
	Location    *Place          `json:"location,omitempty"`
	Stack       []StackFrame    `json:"stack,omitempty"`
	Goroutines  []GoroutineInfo `json:"goroutines,omitempty"`
	Breakpoints []Breakpoint    `json:"breakpoints"`
	// Output is the tail of the program's output (test log lines, panics).
	Output string `json:"output,omitempty"`
}

// SnapshotRequest bounds a Snapshot.
type SnapshotRequest struct {
	// Frame is the stack frame whose locals and arguments are loaded (0 = top).
	Frame int
	// StackDepth is the number of frames returned.
	StackDepth int
	// MaxGoroutines bounds the goroutine list.
	MaxGoroutines int
	// Load bounds variable loading: depth, string length, collection size.
	Load LoadConfig
}

// DefaultLoad returns the variable load limits used when a caller gives none.
func DefaultLoad() LoadConfig {
	return LoadConfig{
		FollowPointers:     true,
		MaxVariableRecurse: 1,
		MaxStringLen:       256,
		MaxArrayValues:     32,
		MaxStructFields:    32,
	}
}

// ClampLoad forces load limits into safe ranges so one request cannot ask dlv
// for an unbounded dump.
func ClampLoad(l LoadConfig) LoadConfig {
	d := DefaultLoad()
	clamp := func(v, def, max int) int {
		switch {
		case v <= 0:
			return def
		case v > max:
			return max
		}
		return v
	}
	l.FollowPointers = true
	l.MaxVariableRecurse = clamp(l.MaxVariableRecurse, d.MaxVariableRecurse, 8)
	l.MaxStringLen = clamp(l.MaxStringLen, d.MaxStringLen, 4096)
	l.MaxArrayValues = clamp(l.MaxArrayValues, d.MaxArrayValues, 512)
	l.MaxStructFields = clamp(l.MaxStructFields, d.MaxStructFields, 128)
	l.EvalTimeout = 0
	return l
}

func tailString(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}
