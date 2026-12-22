package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/wasmsym"
)

// Bounds on stepping. A Go block can hold thousands of Wasm instructions, and a
// loop on one line has no end the line table shows.
const (
	// maxWasmInstructionSteps bounds the instruction steps of one call.
	maxWasmInstructionSteps = 20_000
	// wasmStepBudget bounds the time all the steps of one call may take.
	wasmStepBudget = 10 * time.Second
)

// pauseEvent is what the steps need of Debugger.paused.
type pauseEvent struct {
	CallFrames []pauseFrame `json:"callFrames"`
}

type pauseFrame struct {
	FunctionName string `json:"functionName"`
	URL          string `json:"url"`
	LineNumber   int    `json:"lineNumber"`
	Location     struct {
		ScriptID     string `json:"scriptId"`
		LineNumber   int    `json:"lineNumber"`
		ColumnNumber int    `json:"columnNumber"`
	} `json:"location"`
	ScopeChain []struct {
		Type   string `json:"type"`
		Object struct {
			ObjectID string `json:"objectId"`
		} `json:"object"`
	} `json:"scopeChain"`
}

// wasmStepper steps a paused page through Wasm instructions until the Go line
// changes.
type wasmStepper struct {
	page     *cdp.Session
	module   *wasmsym.Module
	scriptID string
	paused   *cdp.Subscription
	into     bool
}

// goPosition returns the Go frame a step compares at a paused frame: the
// innermost one when stepping into calls, and otherwise the function that holds
// it, so that an inlined call does not count as a new place.
func (s *wasmStepper) goPosition(f pauseFrame) (wasmsym.Frame, bool) {
	name := strings.TrimPrefix(f.FunctionName, "$")
	frames, ok := perf.WasmFrames(s.module, perf.CallFrame{FunctionName: name, URL: "wasm://" + s.scriptID, ColumnNumber: f.Location.ColumnNumber})
	if !ok {
		return wasmsym.Frame{}, false
	}
	if s.into {
		return frames[0], true
	}
	return frames[len(frames)-1], true
}

// isRuntimeFunction reports whether name is Go runtime support, which compiled
// code calls for allocation, write barriers and stack growth: nobody steps
// into it to follow their own lines.
func isRuntimeFunction(name string) bool {
	return strings.HasPrefix(name, "runtime.") || strings.HasPrefix(name, "syscall/js.") || name == "gcWriteBarrier"
}

// mayBeOn reports whether a position can be on line of file.
func mayBeOn(f wasmsym.Frame, file string, line int) bool {
	if f.Exact || len(f.Lines) == 0 {
		return f.Line == line && wasmsym.MatchFile(f.File, file)
	}
	return holdsLine(f.Lines, file, line)
}

// run makes up to count Go line steps from the pause at file:line, and returns
// where each stopped. The second result says why it made fewer. The page is
// left paused; the caller resumes it.
func (s *wasmStepper) run(ctx context.Context, at pauseEvent, file string, line, count int) ([]mcpserver.WasmStep, string) {
	ctx, cancel := context.WithTimeout(ctx, wasmStepBudget)
	defer cancel()
	if len(at.CallFrames) == 0 {
		return nil, "the pause had no frames"
	}
	from, ok := s.goPosition(at.CallFrames[0])
	if !ok {
		return nil, "the pause is not in Go code"
	}
	// The breakpoint was asked for at line, which the block's last line may hide.
	if !mayBeOn(from, file, line) {
		file, line = from.File, from.Line
	}
	function, depth := from.Function, len(at.CallFrames)
	runtimeStart := isRuntimeFunction(function)

	var steps []mcpserver.WasmStep
	total, instructions, out := 0, 0, false
	for len(steps) < count {
		if total == maxWasmInstructionSteps {
			return steps, "20000 instruction steps did not reach another line, such as in a loop on one line"
		}
		method := "Debugger.stepOver"
		switch {
		case out:
			method, out = "Debugger.stepOut", false
		case s.into:
			method = "Debugger.stepInto"
		}
		next, err := s.step(ctx, method)
		if ctx.Err() != nil {
			return steps, "10 s of stepping did not reach another line, after " + strconv.Itoa(total) +
				" instruction steps: the line may be a loop, or wait for an event"
		}
		if err != nil {
			return steps, err.Error()
		}
		total++
		instructions++
		if len(next.CallFrames) == 0 || next.CallFrames[0].Location.ScriptID != s.scriptID {
			return steps, "the step left Go code"
		}
		pos, ok := s.goPosition(next.CallFrames[0])
		if !ok || (!runtimeStart && pos.Function != function && isRuntimeFunction(pos.Function)) {
			// A helper with no Go position, or the runtime: run it to its return.
			if len(next.CallFrames) > depth {
				out = true
				continue
			}
			return steps, "the step left the function for code with no Go line"
		}
		// The entry of a call or of a resume has no line of its own yet.
		if pos.Prologue {
			continue
		}
		deeper := s.into && len(next.CallFrames) > depth
		if !deeper && pos.Function == function && mayBeOn(pos, file, line) {
			continue
		}
		stop := mcpserver.WasmStep{Function: pos.Function, File: pos.File, Line: pos.Line, Exact: pos.Exact, Instructions: instructions}
		if !pos.Exact {
			for _, p := range pos.Lines {
				if p.File == pos.File && !slices.Contains(stop.Lines, p.Line) {
					stop.Lines = append(stop.Lines, p.Line)
				}
			}
		}
		steps = append(steps, stop)
		function, file, line, depth, instructions = pos.Function, pos.File, pos.Line, len(next.CallFrames), 0
	}
	return steps, ""
}

// step runs one stepping command and waits for the pause it ends in.
func (s *wasmStepper) step(ctx context.Context, method string) (pauseEvent, error) {
	var at pauseEvent
	if err := s.page.Call(ctx, method, nil, nil); err != nil {
		return at, errors.New("the browser refused to step: " + err.Error())
	}
	select {
	case ev, ok := <-s.paused.C:
		if !ok {
			return at, errors.New("the page closed while stepping")
		}
		return at, json.Unmarshal(ev.Params, &at)
	case <-ctx.Done():
		return at, ctx.Err()
	}
}
