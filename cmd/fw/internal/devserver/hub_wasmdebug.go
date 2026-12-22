package devserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/wasmsym"
)

// WasmDebug implements mcpserver.AgentWasmDebugHub. It sets breakpoints at the
// Wasm positions of the Go line, runs the actions, and waits for a pause. At a
// pause it reads the stack, removes the breakpoints and resumes the page, so the
// page is never left paused. Without a pause in time the breakpoints are removed.
func (h *AgentHub) WasmDebug(ctx context.Context, sessionID string, req mcpserver.WasmDebugRequest) (mcpserver.WasmDebugReport, error) {
	h.awaitSessionGap(ctx, sessionID)
	var rep mcpserver.WasmDebugReport
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return rep, err
	}
	rep.SessionID, rep.File, rep.Line = mb.sessionID, req.File, req.Line
	m, wasm, err := perf.OpenBuiltWasm(builder.DevOutDir(h.projectDir))
	if err != nil {
		return rep, perfError("read the built Go module", err)
	}
	offsets, err := m.Breakpoints(req.File, req.Line)
	if err != nil {
		return rep, perfError("find the line's breakpoints", err)
	}
	if len(offsets) == 0 {
		return rep, perfError("find the line's breakpoints", errors.New(req.File+":"+strconv.Itoa(req.Line)+" has no code in the built module"))
	}
	rep.Breakpoints = len(offsets)

	page := mb.page
	// Whatever happens below, the breakpoints go and the debugger is disabled.
	var ids []string
	// removeBreakpoints keeps the debugger on: disabling it while the page is
	// paused resumes the page, so the disable waits for the resume.
	removeBreakpoints := func() {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		for _, id := range ids {
			_ = page.Call(bg, "Debugger.removeBreakpoint", map[string]any{"breakpointId": id}, nil)
		}
		ids = nil
	}
	defer func() {
		removeBreakpoints()
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = page.Call(bg, "Debugger.disable", nil, nil)
	}()

	scriptID, err := wasmScriptID(ctx, page, wasm)
	if err != nil {
		return rep, perfError("find the page's Wasm module", err)
	}
	paused := page.Subscribe("Debugger.paused", 4)
	defer paused.Close()
	for _, off := range offsets {
		var out struct {
			BreakpointID string `json:"breakpointId"`
		}
		loc := map[string]any{"scriptId": scriptID, "lineNumber": 0, "columnNumber": off}
		if err := page.Call(ctx, "Debugger.setBreakpoint", map[string]any{"location": loc}, &out); err != nil {
			return rep, perfError("set a breakpoint", err)
		}
		ids = append(ids, out.BreakpointID)
	}

	type driven struct {
		res mcpserver.DriveResult
		err error
	}
	var driveCh chan driven
	if len(req.Actions) > 0 {
		// A click on a paused handler does not return until the page resumes,
		// so the actions run beside the wait for the pause.
		driveCh = make(chan driven, 1)
		go func() {
			res, err := h.Drive(ctx, sessionID, req.Actions)
			driveCh <- driven{res, err}
		}()
	}

	timer := time.NewTimer(time.Duration(req.TimeoutMs) * time.Millisecond)
	defer timer.Stop()
	select {
	case ev := <-paused.C:
		rep.Paused = true
		var p pauseEvent
		if err := json.Unmarshal(ev.Params, &p); err != nil {
			return rep, perfError("read the pause", err)
		}
		for _, cf := range p.CallFrames {
			// V8 reports a Wasm frame by its script and a "$" name; its URL is empty.
			if cf.Location.ScriptID != scriptID {
				rep.Stack = append(rep.Stack, mcpserver.WasmFrame{Function: cf.FunctionName, File: cf.URL, Line: cf.LineNumber + 1})
				continue
			}
			name := strings.TrimPrefix(cf.FunctionName, "$")
			f := mcpserver.WasmFrame{Function: name, Wasm: true}
			frames, ok := perf.WasmFrames(m, perf.CallFrame{FunctionName: name, URL: "wasm://" + scriptID, ColumnNumber: cf.Location.ColumnNumber})
			if ok {
				in := frames[0]
				f.Function, f.File, f.Line = in.Function, in.File, in.Line
				// The innermost position is the breakpoint's block. Its
				// reported line is the block's last line, so name the line
				// that was asked for when the block holds it.
				if len(rep.Stack) == 0 && !in.Exact && holdsLine(in.Lines, req.File, req.Line) {
					f.Line = req.Line
				}
			}
			rep.Stack = append(rep.Stack, f)
		}
		// The breakpoints go before any step or resume, so a second hit cannot
		// pause the page again.
		removeBreakpoints()
		if req.Memory != nil && len(p.CallFrames) > 0 {
			mem, err := readWasmMemory(ctx, page, p.CallFrames[0], *req.Memory)
			if err != nil {
				rep.Warnings = append(rep.Warnings, "memory: "+err.Error())
			}
			rep.Memory = mem
		}
		if req.Step > 0 {
			s := &wasmStepper{page: page, module: m, scriptID: scriptID, paused: paused, into: req.StepInto}
			rep.Steps, rep.StepStopped = s.run(ctx, p, req.File, req.Line, req.Step)
		}
		// A step that gave up may have left the page running; the deferred
		// disable ends the step and resumes it in every case.
		if err := page.Call(ctx, "Debugger.resume", nil, nil); err != nil && rep.StepStopped == "" {
			return rep, perfError("resume the page", err)
		}
		rep.Resumed = true
	case <-timer.C:
		removeBreakpoints()
	case <-ctx.Done():
		return rep, ctx.Err()
	}

	if driveCh != nil {
		select {
		case d := <-driveCh:
			if d.err != nil {
				return rep, d.err
			}
			rep.Drive = &d.res
		case <-ctx.Done():
			return rep, ctx.Err()
		}
	}
	return rep, nil
}

// wasmScriptID returns the id of the page's Wasm script whose bytecode equals
// want, the module the dev build wrote. Chrome reports every script that exists
// when the Debugger domain is enabled, so the script is found without a
// navigation.
func wasmScriptID(ctx context.Context, page *cdp.Session, want []byte) (string, error) {
	parsed := page.Subscribe("Debugger.scriptParsed", 512)
	defer parsed.Close()
	if err := page.Call(ctx, "Debugger.enable", nil, nil); err != nil {
		return "", err
	}
	var ids []string
	for {
		select {
		case ev := <-parsed.C:
			var s struct {
				ScriptID string `json:"scriptId"`
				URL      string `json:"url"`
			}
			if json.Unmarshal(ev.Params, &s) == nil && strings.HasPrefix(s.URL, "wasm://") {
				ids = append(ids, s.ScriptID)
			}
			continue
		default:
		}
		break
	}
	for _, id := range ids {
		var out struct {
			Bytecode string `json:"bytecode"`
		}
		if err := page.Call(ctx, "Debugger.getWasmBytecode", map[string]any{"scriptId": id}, &out); err != nil {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(out.Bytecode)
		if err == nil && bytes.Equal(data, want) {
			return id, nil
		}
	}
	return "", errors.New("the page is not running the module the dev build wrote; reload the page and try again")
}

// holdsLine reports whether one of the positions is file:line.
func holdsLine(lines []wasmsym.Position, file string, line int) bool {
	for _, p := range lines {
		if p.Line == line && wasmsym.MatchFile(p.File, file) {
			return true
		}
	}
	return false
}
