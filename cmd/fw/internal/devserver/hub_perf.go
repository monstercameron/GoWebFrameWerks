package devserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
)

var _ mcpserver.AgentPerfHub = (*AgentHub)(nil)

const (
	// keptRecordings bounds how many traces and profiles stay under .fw/.
	keptRecordings = 20
	// defaultRecordMs is how long a recording without actions lasts.
	defaultRecordMs = 3000
	// maxTraceBytes bounds one trace file.
	maxTraceBytes = 256 << 20
	// settleScript waits for the frame that shows the last action's result.
	settleScript = `new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(r, 100))))`
)

// startMetrics prepares a new page for fw_metrics, before its first navigation.
func startMetrics(ctx context.Context, page *cdp.Session) error {
	// Chrome ignores new-document scripts while the Page domain is off.
	if err := page.Enable(ctx, "Page"); err != nil {
		return err
	}
	if err := page.PerformanceEnable(ctx); err != nil {
		return err
	}
	return page.AddScriptOnNewDocument(ctx, perf.VitalsScript)
}

// Trace implements mcpserver.AgentPerfHub.
func (h *AgentHub) Trace(ctx context.Context, sessionID string, req mcpserver.TraceRequest) (rep mcpserver.TraceReport, err error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return rep, err
	}
	rec := mb.recordingLock()
	rec.Lock()
	defer rec.Unlock()
	path, err := h.recordingPath("traces", ".json")
	if err != nil {
		return rep, err
	}
	categories := req.Categories
	if len(categories) == 0 {
		categories = perf.DefaultCategories
	} else if !slices.Contains(categories, "blink.user_timing") {
		// The start mark and the framework tracks are user timing.
		categories = append(slices.Clone(categories), "blink.user_timing")
	}

	done := mb.page.Subscribe(cdp.EventTracingComplete, 1)
	defer done.Close()
	restore, err := throttle(ctx, mb, req.RecordOptions)
	if err != nil {
		return rep, err
	}
	defer func() {
		if rerr := restore(); rerr != nil && err == nil {
			rep, err = mcpserver.TraceReport{}, rerr
		}
	}()
	err = mb.page.TracingStart(ctx, categories)
	if err != nil {
		return rep, perfError("start tracing", err)
	}
	ended := false
	defer func() {
		if !ended { // leave the browser ready for the next recording
			_ = mb.page.TracingEnd(context.WithoutCancel(ctx))
		}
	}()
	if _, err := mb.page.Evaluate(ctx, perf.PageStartScript, false); err != nil {
		return rep, perfError("start the page recorder", err)
	}
	drive, err := h.exercise(ctx, mb, req.RecordOptions)
	if err != nil {
		return rep, err
	}
	var record *perf.PageRecord
	if ev, err := mb.page.Evaluate(ctx, perf.PageStopScript, false); err == nil && ev.Exception == "" {
		var raw string
		if json.Unmarshal(ev.Value, &raw) == nil && raw != "" {
			var r perf.PageRecord
			if json.Unmarshal([]byte(raw), &r) == nil {
				record = &r
			}
		}
	}

	ended = true
	if err := mb.page.TracingEnd(ctx); err != nil {
		return rep, perfError("end tracing", err)
	}
	var complete struct {
		Stream string `json:"stream"`
	}
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	select {
	case ev, ok := <-done.C:
		if !ok || json.Unmarshal(ev.Params, &complete) != nil || complete.Stream == "" {
			return rep, perfError("read the trace", nil)
		}
	case <-wait.Done():
		return rep, perfError("the browser did not finish the trace", wait.Err())
	}
	size, err := saveStream(ctx, mb.page, complete.Stream, path)
	if err != nil {
		return rep, err
	}
	f, err := os.Open(path)
	if err != nil {
		return rep, perfError("open the trace", err)
	}
	defer f.Close()
	events, err := perf.ReadTrace(f)
	if err != nil {
		return rep, err
	}
	return mcpserver.TraceReport{SessionID: mb.sessionID, Path: path, Bytes: size, TraceSummary: perf.Summarize(events, record), Drive: drive}, nil
}

// CPUProfile implements mcpserver.AgentPerfHub.
func (h *AgentHub) CPUProfile(ctx context.Context, sessionID string, req mcpserver.CPUProfileRequest) (rep mcpserver.CPUProfileReport, err error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return rep, err
	}
	rec := mb.recordingLock()
	rec.Lock()
	defer rec.Unlock()
	path, err := h.recordingPath("profiles", ".pb.gz")
	if err != nil {
		return rep, err
	}
	restore, err := throttle(ctx, mb, req.RecordOptions)
	if err != nil {
		return rep, err
	}
	defer func() {
		if rerr := restore(); rerr != nil && err == nil {
			rep, err = mcpserver.CPUProfileReport{}, rerr
		}
	}()
	if err := mb.page.ProfilerEnable(ctx); err != nil {
		return rep, perfError("start the CPU profiler", err)
	}
	if err := mb.page.ProfilerSetSamplingInterval(ctx, perf.SamplingIntervalMicros); err != nil {
		return rep, perfError("start the CPU profiler", err)
	}
	if err := mb.page.ProfilerStart(ctx); err != nil {
		return rep, perfError("start the CPU profiler", err)
	}
	defer func() { _ = mb.page.ProfilerDisable(context.WithoutCancel(ctx)) }()
	started := time.Now()
	drive, err := h.exercise(ctx, mb, req.RecordOptions)
	if err != nil {
		return rep, err
	}
	raw, err := mb.page.ProfilerStop(ctx)
	if err != nil {
		return rep, perfError("stop the CPU profiler", err)
	}
	var profile perf.CPUProfile
	if err := json.Unmarshal(raw, &profile); err != nil {
		return rep, perfError("stop the CPU profiler", err)
	}
	names := moduleNames(h.projectDir)
	locate, warning := perf.WasmLocator(builder.DevOutDir(h.projectDir))
	names.Locate = locate
	data, sum, err := perf.Convert(profile, names, req.TopN, started.UnixNano())
	if err != nil {
		return rep, err
	}
	if warning != "" {
		sum.Warnings = append(sum.Warnings, warning)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return rep, perfError("write the profile", err)
	}
	return mcpserver.CPUProfileReport{SessionID: mb.sessionID, Path: path, ProfileSummary: sum, Drive: drive}, nil
}

// Metrics implements mcpserver.AgentPerfHub.
func (h *AgentHub) Metrics(ctx context.Context, sessionID string) (perf.Metrics, error) {
	h.awaitSessionGap(ctx, sessionID)
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return perf.Metrics{}, err
	}
	var out struct {
		Metrics []struct {
			Name  string  `json:"name"`
			Value float64 `json:"value"`
		} `json:"metrics"`
	}
	if err := mb.page.Call(ctx, "Performance.getMetrics", nil, &out); err != nil {
		return perf.Metrics{}, perfError("read the browser metrics", err)
	}
	m := perf.Metrics{SessionID: mb.sessionID, Runtime: make(map[string]float64, len(out.Metrics))}
	for _, v := range out.Metrics {
		m.Runtime[v.Name] = v.Value
	}
	ev, err := mb.page.Evaluate(ctx, perf.VitalsReadScript, false)
	if err != nil {
		return perf.Metrics{}, perfError("read the Web Vitals", err)
	}
	var raw string
	if ev.Exception != "" || json.Unmarshal(ev.Value, &raw) != nil || json.Unmarshal([]byte(raw), &m.WebVitals) != nil {
		return perf.Metrics{}, perfError("the page holds no Web Vitals collector; reopen it with fw_browser_open", nil)
	}
	return m, nil
}

// profile implements fw_profile. The scale profile is cleared, the actions run
// through Drive and the profile is read afterwards. A managed browser therefore
// runs them as trusted input, and a tab a person opened gets the in-page driver
// with trusted:false.
func (h *AgentHub) profile(ctx context.Context, sessionID string, opts mcpserver.ProfileRequest) (mcpserver.ProfileReport, error) {
	var rep mcpserver.ProfileReport
	var none struct{}
	if _, err := h.callSessionRPC(ctx, sessionID, "profile", map[string]any{"phase": "start", "reset": opts.Reset}, inPageDriveTimeout, &none); err != nil {
		return rep, err
	}
	var drive *mcpserver.DriveResult
	if len(opts.Actions) > 0 {
		res, err := h.Drive(ctx, sessionID, opts.Actions)
		if err != nil {
			return rep, err
		}
		drive = &res
	}
	sid, err := h.callSessionRPC(ctx, sessionID, "profile", map[string]any{"phase": "stop", "topN": opts.TopN}, inPageDriveTimeout, &rep)
	if err != nil {
		return mcpserver.ProfileReport{}, err
	}
	rep.SessionID = sid
	rep.Reset = opts.Reset
	rep.Drive = drive
	if rep.TopWatchers == nil {
		rep.TopWatchers = []mcpserver.RecomputeStat{}
	}
	if rep.TopListCopies == nil {
		rep.TopListCopies = []mcpserver.ListCopyStat{}
	}
	return rep, nil
}

// exercise runs the actions of a recording and waits out its duration.
func (h *AgentHub) exercise(ctx context.Context, mb *ManagedBrowser, o mcpserver.RecordOptions) (*mcpserver.DriveResult, error) {
	duration := o.DurationMs
	if duration <= 0 && len(o.Actions) == 0 {
		duration = defaultRecordMs
	}
	timer := time.NewTimer(time.Duration(duration) * time.Millisecond)
	defer timer.Stop()
	var drive *mcpserver.DriveResult
	if len(o.Actions) > 0 {
		res, err := h.Drive(ctx, mb.sessionID, o.Actions)
		if err != nil {
			return nil, err
		}
		drive = &res
	}
	if duration > 0 {
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, perfError("the recording was cancelled", ctx.Err())
		}
	}
	if _, err := mb.page.Evaluate(ctx, settleScript, true); err != nil {
		return nil, perfError("wait for the last frame", err)
	}
	return drive, nil
}

// throttle applies the CPU and network limits of a recording and returns the
// function that puts back what fw_emulate and fw_offline have in force by then.
// The returned function reports a failed restore: the page would otherwise keep
// the recording's limits while the agent believes the emulation is back.
func throttle(ctx context.Context, mb *ManagedBrowser, o mcpserver.RecordOptions) (func() error, error) {
	if o.CPUThrottle == 0 && o.Network == "" {
		return func() error { return nil }, nil
	}
	limited := func(env mcpserver.EmulationState) mcpserver.EmulationState {
		if o.CPUThrottle != 0 {
			env.CPUThrottle = o.CPUThrottle
		}
		if o.Network != "" {
			env.Network = o.Network
		}
		return env
	}
	// move switches the page between the emulated environment and the
	// recording's. It reads mb.env each time, so a fw_emulate made during the
	// recording is what comes back.
	move := func(ctx context.Context, lift bool) error {
		mb.inputMu.Lock()
		defer mb.inputMu.Unlock()
		from, to := mb.env, limited(mb.env)
		if lift {
			from, to = to, from
		}
		if err := mb.page.ApplyEnvironment(ctx, cdpEnvironment(from), cdpEnvironment(to)); err != nil {
			return err
		}
		// Network presets and fw_offline share one browser setting.
		if o.Network != "" && mb.faults.State().Offline {
			_, err := mb.faults.SetOffline(ctx, true)
			return err
		}
		return nil
	}
	restore := func() error {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revertTimeout)
		defer cancel()
		if err := move(rctx, true); err != nil {
			return perfError("restore the page's emulated environment", err)
		}
		return nil
	}
	if err := move(ctx, false); err != nil {
		_ = restore() // the first error is the one to report
		return nil, perfError("throttle the page", err)
	}
	return restore, nil
}

// saveStream copies a protocol IO stream to path.
func saveStream(ctx context.Context, page *cdp.Session, handle, path string) (int64, error) {
	defer func() {
		_ = page.Call(context.WithoutCancel(ctx), "IO.close", map[string]any{"handle": handle}, nil)
	}()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, perfError("create the trace file", err)
	}
	defer f.Close()
	var size int64
	for {
		var chunk struct {
			Data   string `json:"data"`
			EOF    bool   `json:"eof"`
			Base64 bool   `json:"base64Encoded"`
		}
		if err := page.Call(ctx, "IO.read", map[string]any{"handle": handle, "size": 1 << 20}, &chunk); err != nil {
			return 0, perfError("read the trace", err)
		}
		data := []byte(chunk.Data)
		if chunk.Base64 {
			if data, err = base64.StdEncoding.DecodeString(chunk.Data); err != nil {
				return 0, perfError("decode the trace", err)
			}
		}
		size += int64(len(data))
		if size > maxTraceBytes {
			return 0, perfError("the trace is larger than 256 MiB; record for a shorter time or name fewer categories", nil)
		}
		if _, err := f.Write(data); err != nil {
			return 0, perfError("write the trace", err)
		}
		if chunk.EOF {
			return size, f.Close()
		}
	}
}

// recordingPath names a new file under .fw/<kind> and removes the oldest
// recordings beyond keptRecordings, so repeated runs do not fill the disk.
func (h *AgentHub) recordingPath(kind, ext string) (string, error) {
	root := h.projectDir
	if root == "" {
		return "", perfError("the dev server has no project directory for recordings", nil)
	}
	dir := filepath.Join(root, ".fw", kind)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", perfError("create "+dir, err)
	}
	if entries, err := os.ReadDir(dir); err == nil {
		var old []string // names start with the time, so ReadDir's order is age order
		for _, e := range entries {
			if !e.IsDir() && strings.HasPrefix(e.Name(), "run-") && strings.HasSuffix(e.Name(), ext) {
				old = append(old, e.Name())
			}
		}
		for i := 0; i <= len(old)-keptRecordings; i++ {
			_ = os.Remove(filepath.Join(dir, old[i]))
		}
	}
	// The sequence number keeps two recordings made within one clock tick apart.
	seq := strconv.FormatInt(1_000_000+h.recordSeq.Add(1)%1_000_000, 10)[1:]
	return filepath.Join(dir, "run-"+time.Now().UTC().Format("20060102-150405.000")+"-"+seq+ext), nil
}

// moduleNames reads the module paths of the application's go.mod, which the CPU
// profile needs to turn WebAssembly names back into Go names.
func moduleNames(projectDir string) perf.Names {
	names := perf.Names{Modules: []string{"github.com/monstercameron/GoWebFrameWerks"}}
	raw, err := os.ReadFile(filepath.Join(projectDir, "go.mod"))
	if err != nil {
		return names
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == "require" {
			fields = fields[1:]
		}
		switch {
		case len(fields) >= 2 && fields[0] == "module":
			names.AppModule = strings.Trim(fields[1], `"`)
		case len(fields) >= 2 && strings.HasPrefix(fields[1], "v"):
			names.Modules = append(names.Modules, fields[0])
		}
	}
	return names
}

func perfError(msg string, cause error) error {
	// A coded protocol error keeps its own code.
	if cdp.CodeOf(cause) != "" {
		return cause
	}
	return &perf.Error{Code: perf.CodeRecord, Message: msg, Cause: cause}
}
