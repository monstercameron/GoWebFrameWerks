package delve

// The types below mirror the subset of Delve's service/api JSON that fw
// reads. Field names follow Delve's own JSON tags; unknown fields are ignored.

// Function names the function of a location.
type Function struct {
	Name string `json:"name"`
}

// Location is a source position.
type Location struct {
	PC       uint64    `json:"pc"`
	File     string    `json:"file"`
	Line     int       `json:"line"`
	Function *Function `json:"function,omitempty"`
}

// FunctionName returns the function name or "" when dlv reported none.
func (l Location) FunctionName() string {
	if l.Function == nil {
		return ""
	}
	return l.Function.Name
}

// Variable is a Delve variable. Children hold fields, elements or the
// pointed-to value up to the load limits.
type Variable struct {
	Name       string     `json:"name"`
	Type       string     `json:"type"`
	Kind       uint       `json:"kind"`
	Value      string     `json:"value"`
	Len        int64      `json:"len"`
	Cap        int64      `json:"cap"`
	OnlyAddr   bool       `json:"onlyAddr"`
	Unreadable string     `json:"unreadable"`
	Children   []Variable `json:"children"`
}

// Breakpoint is a Delve breakpoint.
type Breakpoint struct {
	ID            int    `json:"id"`
	Name          string `json:"name,omitempty"`
	File          string `json:"file"`
	Line          int    `json:"line"`
	FunctionName  string `json:"functionName,omitempty"`
	Cond          string `json:"Cond,omitempty"`
	TotalHitCount uint64 `json:"totalHitCount"`
}

// Thread is a debuggee thread.
type Thread struct {
	ID          int         `json:"id"`
	File        string      `json:"file"`
	Line        int         `json:"line"`
	PC          uint64      `json:"pc"`
	Function    *Function   `json:"function,omitempty"`
	GoroutineID int64       `json:"goroutineID"`
	Breakpoint  *Breakpoint `json:"breakPoint,omitempty"`
}

// Goroutine is a debuggee goroutine.
type Goroutine struct {
	ID             int64    `json:"id"`
	CurrentLoc     Location `json:"currentLoc"`
	UserCurrentLoc Location `json:"userCurrentLoc"`
	Status         uint64   `json:"status"`
	WaitReason     int64    `json:"waitReason"`
	Unreadable     string   `json:"unreadable"`
}

// State is Delve's debugger state.
type State struct {
	Pid               int        `json:"Pid"`
	Running           bool       `json:"Running"`
	CurrentThread     *Thread    `json:"currentThread,omitempty"`
	SelectedGoroutine *Goroutine `json:"currentGoroutine,omitempty"`
	Exited            bool       `json:"exited"`
	ExitStatus        int        `json:"exitStatus"`
	StopReason        string     `json:"stopReason,omitempty"`
}

// Frame is one stack frame; Locals and Arguments are filled only when asked.
type Frame struct {
	Location
	Locals    []Variable `json:"Locals"`
	Arguments []Variable `json:"Arguments"`
	Err       string     `json:"Err"`
}

// LoadConfig bounds how much of a variable Delve loads.
type LoadConfig struct {
	FollowPointers     bool
	MaxVariableRecurse int
	MaxStringLen       int
	MaxArrayValues     int
	MaxStructFields    int
	EvalTimeout        int
}

// EvalScope selects the goroutine and stack frame an expression runs in.
type EvalScope struct {
	GoroutineID  int64
	Frame        int
	DeferredCall int
}

// The Delve request and reply envelopes fw uses.
type (
	stateIn  struct{ NonBlocking bool }
	stateOut struct{ State *State }

	commandIn struct {
		Name string `json:"name"`
	}
	commandOut struct{ State State }

	createBreakpointIn struct {
		Breakpoint Breakpoint
		LocExpr    string
	}
	createBreakpointOut struct{ Breakpoint Breakpoint }

	clearBreakpointIn  struct{ Id int }
	clearBreakpointOut struct{ Breakpoint *Breakpoint }

	stacktraceIn struct {
		Id    int64
		Depth int
		Full  bool
		Cfg   *LoadConfig
	}
	stacktraceOut struct{ Locations []Frame }

	listVarsIn struct {
		Scope EvalScope
		Cfg   LoadConfig
	}
	listLocalVarsOut    struct{ Variables []Variable }
	listFunctionArgsOut struct{ Args []Variable }

	evalIn struct {
		Scope EvalScope
		Expr  string
		Cfg   *LoadConfig
	}
	evalOut struct{ Variable *Variable }

	listGoroutinesIn struct {
		Start int
		Count int
	}
	listGoroutinesOut struct {
		Goroutines []*Goroutine
		Nextg      int
	}

	processPidIn  struct{}
	processPidOut struct{ Pid int }

	detachIn  struct{ Kill bool }
	detachOut struct{}
)
