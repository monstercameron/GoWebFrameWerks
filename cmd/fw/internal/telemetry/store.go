package telemetry

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// levelRank orders console levels from least to most severe.
var levelRank = map[string]int{"verbose": 0, "debug": 0, "log": 1, "info": 2, "warn": 3, "warning": 3, "error": 4}

// NormalizeLevel maps protocol and console level names to debug, log, info, warn or error.
func NormalizeLevel(level string) string {
	switch strings.ToLower(level) {
	case "verbose", "debug":
		return "debug"
	case "info":
		return "info"
	case "warning", "warn":
		return "warn"
	case "error", "assert":
		return "error"
	default:
		return "log"
	}
}

// AtLeast reports whether level is at or above min. An empty or unknown min matches everything.
func AtLeast(level, min string) bool {
	m, ok := levelRank[strings.ToLower(min)]
	if !ok {
		return true
	}
	return levelRank[NormalizeLevel(level)] >= m
}

// Store holds one session's bounded console and network rings. It is safe for
// concurrent use; no callback runs while its lock is held.
type Store struct {
	mu         sync.Mutex
	consoleCap int
	networkCap int
	console    []ConsoleEntry
	network    []*netRecord
	byRequest  map[string]*netRecord
	consoleSeq uint64
	networkSeq uint64
	frameSeq   uint64
	// inflight counts requests that are neither finished nor failed and not long-lived.
	inflight     int
	bodiesQueued int
	lastNet      time.Time
	dropped      int64
	changed      chan struct{}
	onAlert      func(Alert)
	now          func() time.Time
	// build, scripts and symbolizer serve Wasm positions: see wasmbuild.go.
	build      string
	scripts    map[string]string
	symbolizer func(build string, e *ConsoleEntry)
}

// netRecord is a network entry plus bookkeeping that is never reported.
type netRecord struct {
	entry     NetworkEntry
	id        string
	started   time.Time
	startMono float64
	longLived bool
	ended     bool
	// grpc and methods decode the frames of a gRPC-WS socket.
	grpc    bool
	methods map[uint32]string
}

// NewStore returns an empty store with the standard ring sizes.
func NewStore() *Store { return newStore(ConsoleCap, NetworkCap) }

func newStore(consoleCap, networkCap int) *Store {
	return &Store{
		consoleCap: consoleCap,
		networkCap: networkCap,
		byRequest:  make(map[string]*netRecord),
		changed:    make(chan struct{}),
		now:        time.Now,
	}
}

// SetAlertHandler sets the function called for each entry worth telling an
// agent about. It is called from the goroutine that added the entry, with no
// lock held.
func (s *Store) SetAlertHandler(fn func(Alert)) {
	s.mu.Lock()
	s.onAlert = fn
	s.mu.Unlock()
}

// Changed returns a channel that is closed the next time anything is added or
// updated. Take it before checking a condition, then wait on it, so a change
// between the check and the wait is not missed.
func (s *Store) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

// signalLocked wakes everyone waiting on Changed.
func (s *Store) signalLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// NoteDropped records protocol events lost because the collector fell behind.
func (s *Store) NoteDropped(n int64) {
	s.mu.Lock()
	if n > s.dropped {
		s.dropped = n
	}
	s.mu.Unlock()
}

// AddConsole stores e, assigning its sequence number and time, and returns it.
func (s *Store) AddConsole(e ConsoleEntry) ConsoleEntry {
	s.symbolize(&e)
	s.mu.Lock()
	s.consoleSeq++
	e.Seq = s.consoleSeq
	if e.Time == "" {
		e.Time = s.now().UTC().Format(time.RFC3339Nano)
	}
	e.Level = NormalizeLevel(e.Level)
	e.Text = Truncate(e.Text, maxTextBytes)
	if len(e.Stack) > maxFrames {
		e.Stack = e.Stack[:maxFrames:maxFrames]
	}
	s.console = append(s.console, e)
	if len(s.console) > s.consoleCap {
		n := copy(s.console, s.console[len(s.console)-s.consoleCap:])
		clear(s.console[n:])
		s.console = s.console[:n]
	}
	s.signalLocked()
	fn := s.onAlert
	s.mu.Unlock()
	if fn != nil {
		if a, ok := alertFor(e); ok {
			fn(a)
		}
	}
	return e
}

// alertFor reports whether e deserves an SSE notice, and builds it.
func alertFor(e ConsoleEntry) (Alert, bool) {
	name := ""
	switch {
	case e.Source == SourceCSP:
		name = "csp-violation"
	case e.Kind == KindException || e.Kind == KindRejection:
		name = "uncaught-exception"
	case e.Level == "error":
		name = "console-error"
	default:
		return Alert{}, false
	}
	payload := map[string]any{
		"seq": e.Seq, "level": e.Level, "source": e.Source, "kind": e.Kind,
		"text": Truncate(e.Text, 300),
	}
	if e.Code != "" {
		payload["code"] = e.Code
	}
	return Alert{Name: name, Payload: payload}, true
}

// Truncate shortens s to at most n bytes on a rune boundary, marking the cut.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !isRuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// Console returns the entries matching q, oldest first.
func (s *Store) Console(q ConsoleQuery) ConsoleResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := ConsoleResult{Source: CaptureCDP, Entries: []ConsoleEntry{}, LastSeq: s.consoleSeq, Dropped: s.dropped}
	if q.Since > 0 && len(s.console) > 0 && s.console[0].Seq > q.Since+1 {
		res.Missed = s.console[0].Seq - q.Since - 1
	}
	for _, e := range s.console {
		if e.Seq <= q.Since || !AtLeast(e.Level, q.Level) || (q.Source != "" && e.Source != q.Source) {
			continue
		}
		res.Entries = append(res.Entries, e)
	}
	if q.Limit > 0 && len(res.Entries) > q.Limit {
		res.Entries = res.Entries[len(res.Entries)-q.Limit:]
	}
	return res
}

// FindConsole returns the first entry after since at level or worse, from
// source when set, whose text contains contains.
func (s *Store) FindConsole(since uint64, level, source, contains string) (ConsoleEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.console {
		if e.Seq <= since || !AtLeast(e.Level, level) || (source != "" && e.Source != source) {
			continue
		}
		if contains == "" || strings.Contains(e.Text, contains) {
			return e, true
		}
	}
	return ConsoleEntry{}, false
}

// BeginRequest starts tracking a request. A second call with the same id
// replaces the first, which is how a redirect hop is recorded.
func (s *Store) BeginRequest(id string, e NetworkEntry, startMono float64, longLived bool) {
	s.mu.Lock()
	if old := s.byRequest[id]; old != nil {
		s.endLocked(old)
		delete(s.byRequest, id)
	}
	e.URL = Truncate(e.URL, maxURLBytes)
	if name := wasmBuildOf(e.URL); name != "" {
		s.build = name
	}
	s.networkSeq++
	e.Seq = s.networkSeq
	e.Pending = true
	if e.Time == "" {
		e.Time = s.now().UTC().Format(time.RFC3339Nano)
	}
	rec := &netRecord{entry: e, id: id, started: s.now(), startMono: startMono, longLived: longLived}
	s.byRequest[id] = rec
	s.network = append(s.network, rec)
	if !longLived {
		s.inflight++
	}
	s.lastNet = s.now()
	for len(s.network) > s.networkCap {
		old := s.network[0]
		s.network[0] = nil
		s.network = s.network[1:]
		if s.byRequest[old.id] == old {
			delete(s.byRequest, old.id)
		}
		s.endLocked(old)
	}
	s.signalLocked()
	s.mu.Unlock()
}

// SetSubprotocol records the subprotocol a WebSocket negotiated, which selects
// how its frames are decoded.
func (s *Store) SetSubprotocol(id, protocol string) {
	s.mu.Lock()
	if rec := s.byRequest[id]; rec != nil {
		rec.grpc = protocol == grpcwsSubprotocol
	}
	s.mu.Unlock()
}

// AddFrame appends a WebSocket frame to the request id's entry. opcode and
// data are as the DevTools protocol reports them. An unknown id is ignored.
func (s *Store) AddFrame(id, dir string, opcode int, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.byRequest[id]
	if rec == nil {
		return
	}
	if rec.methods == nil {
		rec.methods = make(map[uint32]string)
	}
	f := decodeFrame(opcode, data, rec.grpc, rec.methods)
	s.frameSeq++
	f.Seq, f.Dir, f.Time = s.frameSeq, dir, s.now().UTC().Format(time.RFC3339Nano)
	frames := append(rec.entry.Frames, f)
	if len(frames) > FrameCap {
		n := copy(frames, frames[len(frames)-FrameCap:])
		rec.entry.FramesDropped += uint64(len(frames) - n)
		clear(frames[n:])
		frames = frames[:n]
	}
	rec.entry.Frames = frames
	// Frames do not reset the idle timer: a socket with a keepalive would
	// otherwise keep networkIdle from ever holding.
	s.signalLocked()
}

// endLocked stops counting rec as in flight.
func (s *Store) endLocked(rec *netRecord) {
	if rec.ended {
		return
	}
	rec.ended = true
	if !rec.longLived {
		s.inflight--
	}
}

// UpdateRequest changes the request id's entry. It does nothing when the
// request is unknown, which happens for requests that began before capture
// started or were evicted.
func (s *Store) UpdateRequest(id string, fn func(e *NetworkEntry)) {
	s.mu.Lock()
	if rec := s.byRequest[id]; rec != nil {
		fn(&rec.entry)
		s.lastNet = s.now()
		s.signalLocked()
	}
	s.mu.Unlock()
}

// FinishRequest marks the request as no longer pending. fn, when not nil, runs
// under the store's lock with the entry and the protocol timestamp the request
// began at; it sets the final status, size and error, and returns true to
// register a body fetch that reads will wait for (end it with DoneBody).
func (s *Store) FinishRequest(id string, fn func(e *NetworkEntry, startMono float64) bool) {
	s.mu.Lock()
	if rec := s.byRequest[id]; rec != nil {
		if fn != nil && fn(&rec.entry, rec.startMono) {
			s.bodiesQueued++
		}
		rec.entry.Pending = false
		s.endLocked(rec)
		s.lastNet = s.now()
		s.signalLocked()
	}
	s.mu.Unlock()
}

// DoneBody notes that a body fetch ended and wakes waiters.
func (s *Store) DoneBody() {
	s.mu.Lock()
	s.bodiesQueued--
	s.lastNet = s.now()
	s.signalLocked()
	s.mu.Unlock()
}

// BodiesPending reports whether a body fetch is still running.
func (s *Store) BodiesPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bodiesQueued > 0
}

// InFlight returns how many requests are pending, not counting long-lived ones
// such as event streams and WebSockets.
func (s *Store) InFlight() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inflight
}

// IdleFor returns how much longer the network must stay silent to have been
// idle for quiet; zero means it already has.
func (s *Store) IdleFor(quiet time.Duration) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inflight > 0 || s.bodiesQueued > 0 {
		return quiet
	}
	if remaining := quiet - s.now().Sub(s.lastNet); remaining > 0 && !s.lastNet.IsZero() {
		return remaining
	}
	return 0
}

// Network returns the entries matching q, oldest first. Headers and bodies are
// dropped unless the query asks for them.
func (s *Store) Network(q NetworkQuery) NetworkResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := NetworkResult{Source: CaptureCDP, Entries: []NetworkEntry{}, LastSeq: s.networkSeq, LastFrameSeq: s.frameSeq, InFlight: s.inflight, Dropped: s.dropped}
	if q.Since > 0 && len(s.network) > 0 && s.network[0].entry.Seq > q.Since+1 {
		res.Missed = s.network[0].entry.Seq - q.Since - 1
	}
	for _, rec := range s.network {
		e := rec.entry
		fresh := q.SinceFrame > 0 && len(e.Frames) > 0 && e.Frames[len(e.Frames)-1].Seq > q.SinceFrame
		if (e.Seq <= q.Since && !fresh) || !MatchNetwork(e, q) {
			continue
		}
		res.Entries = append(res.Entries, shapeNetwork(e, q))
	}
	if q.Limit > 0 && len(res.Entries) > q.Limit {
		res.Entries = res.Entries[len(res.Entries)-q.Limit:]
	}
	return res
}

// MatchNetwork reports whether e passes q's Failed and Filter conditions.
func MatchNetwork(e NetworkEntry, q NetworkQuery) bool {
	if q.Failed && !e.Failed && e.Status < 400 {
		return false
	}
	if q.Filter == "" {
		return true
	}
	f := strings.ToLower(q.Filter)
	return strings.Contains(strings.ToLower(e.URL), f) ||
		strings.Contains(strings.ToLower(e.RPC), f) ||
		strings.Contains(strings.ToLower(e.Code), f) ||
		strings.Contains(strings.ToLower(e.Method), f) ||
		(e.Status > 0 && strings.Contains(strconv.Itoa(e.Status), f))
}

// shapeNetwork drops headers and bodies the query did not ask for. The maps
// are copied so a caller cannot change the ring's entries.
func shapeNetwork(e NetworkEntry, q NetworkQuery) NetworkEntry {
	if !q.IncludeHeaders {
		e.RequestHeaders, e.ResponseHeaders = nil, nil
	} else {
		e.RequestHeaders, e.ResponseHeaders = cloneMap(e.RequestHeaders), cloneMap(e.ResponseHeaders)
	}
	if !q.IncludeBodies {
		e.RequestBody, e.ResponseBody = "", ""
	}
	e.Frames = shapeFrames(e.Frames, q)
	return e
}

// shapeFrames copies the frames after q.SinceFrame, without payloads unless
// the query asks for bodies.
func shapeFrames(frames []WSFrame, q NetworkQuery) []WSFrame {
	var out []WSFrame
	for _, f := range frames {
		if f.Seq <= q.SinceFrame {
			continue
		}
		if !q.IncludeBodies {
			f.Payload = ""
		}
		out = append(out, f)
	}
	return out
}

func cloneMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
