// Package replay provides a deterministic record-and-replay bug-report engine
// for GoWebFrameWerks applications. Core recording types and the deterministic
// JSON codec are portable across native Go and WebAssembly with zero reflect,
// fmt, or encoding/json dependencies.
package replay

import (
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Version is the current replay session wire format version.
const Version = 1

// EventKind identifies a deterministic user or runtime event in a replay trace.
type EventKind string

const (
	// EventClick is a click event.
	EventClick EventKind = "click"
	// EventInput is an input event.
	EventInput EventKind = "input"
	// EventSubmit is a form submit event.
	EventSubmit EventKind = "submit"
	// EventNavigate is a navigation event.
	EventNavigate EventKind = "navigate"
	// EventTimerAdvance is a fake-clock advance.
	EventTimerAdvance EventKind = "timer_advance"
	// EventSignalSet is a signal write.
	EventSignalSet EventKind = "signal_set"
	// EventRPCResponse is an RPC response.
	EventRPCResponse EventKind = "rpc_response"
	// EventOnline is a connectivity change to online.
	EventOnline EventKind = "online"
	// EventReducedMotion is a reduced-motion preference change.
	EventReducedMotion EventKind = "reduced_motion"
)

// Step is a single recorded event in a deterministic replay session.
type Step struct {
	Seq      int               `json:"seq"`
	OffsetMs int64             `json:"offsetMs"`
	Kind     EventKind         `json:"kind"`
	Selector string            `json:"selector,omitempty"`
	Value    string            `json:"value,omitempty"`
	Target   string            `json:"target,omitempty"`
	Meta     map[string]string `json:"meta,omitempty"`
}

// Session is a portable, deterministic bug-report replay recording.
type Session struct {
	FormatVersion   int    `json:"formatVersion"`
	AppVersion      string `json:"appVersion,omitempty"`
	InitialURL      string `json:"initialURL"`
	InitialLocale   string `json:"initialLocale,omitempty"`
	Seed            int64  `json:"seed,omitempty"`
	Steps           []Step `json:"steps"`
	ExpectedError   string `json:"expectedError,omitempty"`
	ExpectedDOMHash string `json:"expectedDOMHash,omitempty"`
}

// RecorderOption configures a Recorder created with NewRecorder.
type RecorderOption func(*Recorder)

// WithAppVersion sets the application version recorded in the session metadata.
func WithAppVersion(v string) RecorderOption {
	return func(r *Recorder) { r.appVersion = v }
}

// WithLocale sets the initial BCP-47 locale recorded in the session metadata.
func WithLocale(locale string) RecorderOption {
	return func(r *Recorder) { r.initialLocale = locale }
}

// WithSeed sets the deterministic PRNG seed recorded in the session metadata.
func WithSeed(seed int64) RecorderOption {
	return func(r *Recorder) { r.seed = seed }
}

// WithClock overrides the monotonic millisecond clock used to compute Step.OffsetMs.
func WithClock(nowMs func() int64) RecorderOption {
	return func(r *Recorder) {
		if nowMs != nil {
			r.nowMs = nowMs
		}
	}
}

// Recorder thread-safely captures an ordered stream of deterministic UI and
// runtime events into a portable Session snapshot.
type Recorder struct {
	mu              sync.Mutex
	appVersion      string
	initialURL      string
	initialLocale   string
	seed            int64
	startMs         int64
	nowMs           func() int64
	steps           []Step
	expectedError   string
	expectedDOMHash string
}

// NewRecorder creates a thread-safe Recorder rooted at initialURL.
func NewRecorder(initialURL string, opts ...RecorderOption) *Recorder {
	if initialURL == "" {
		initialURL = "/"
	}
	r := &Recorder{
		initialURL: initialURL,
		nowMs: func() int64 {
			return time.Now().UnixMilli()
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	r.startMs = r.nowMs()
	return r
}

// Record appends a custom event step with optional metadata.
func (r *Recorder) Record(kind EventKind, selector, target, value string, meta map[string]string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	offset := r.nowMs() - r.startMs
	if offset < 0 {
		offset = 0
	}
	var clonedMeta map[string]string
	if len(meta) > 0 {
		clonedMeta = make(map[string]string, len(meta))
		for k, v := range meta {
			clonedMeta[k] = v
		}
	}
	r.steps = append(r.steps, Step{
		Seq:      len(r.steps) + 1,
		OffsetMs: offset,
		Kind:     kind,
		Selector: selector,
		Value:    value,
		Target:   target,
		Meta:     clonedMeta,
	})
}

// RecordClick records a click interaction targeting selector.
func (r *Recorder) RecordClick(selector string) {
	r.Record(EventClick, selector, "", "", nil)
}

// RecordInput records a text input interaction targeting selector with value.
func (r *Recorder) RecordInput(selector, value string) {
	r.Record(EventInput, selector, "", value, nil)
}

// RecordSubmit records a form submit interaction targeting selector.
func (r *Recorder) RecordSubmit(selector string) {
	r.Record(EventSubmit, selector, "", "", nil)
}

// RecordNavigate records a client/SSR navigation to target URL path.
func (r *Recorder) RecordNavigate(target string) {
	if target == "" {
		target = "/"
	}
	r.Record(EventNavigate, "", target, "", nil)
}

// RecordTimerAdvance records advancing the deterministic clock by ms milliseconds.
func (r *Recorder) RecordTimerAdvance(ms int64) {
	if ms < 0 {
		ms = 0
	}
	r.Record(EventTimerAdvance, "", "", strconv.FormatInt(ms, 10), nil)
}

// RecordSignalSet records a reactive signal update for target key and value.
func (r *Recorder) RecordSignalSet(target, value string) {
	r.Record(EventSignalSet, "", target, value, nil)
}

// RecordRPCResponse records a deterministic RPC response payload for target procedure.
func (r *Recorder) RecordRPCResponse(target, payload string) {
	r.Record(EventRPCResponse, "", target, payload, nil)
}

// RecordOnline records a network connectivity change (true=online, false=offline).
func (r *Recorder) RecordOnline(online bool) {
	r.Record(EventOnline, "", "", strconv.FormatBool(online), nil)
}

// RecordReducedMotion records a prefers-reduced-motion preference flip.
func (r *Recorder) RecordReducedMotion(reduced bool) {
	r.Record(EventReducedMotion, "", "", strconv.FormatBool(reduced), nil)
}

// SetExpectedError records an expected failure or panic message for bug-report verification.
func (r *Recorder) SetExpectedError(msg string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.expectedError = msg
	r.mu.Unlock()
}

// SetExpectedDOMHash records an expected FNV-1a final DOM snapshot hash.
func (r *Recorder) SetExpectedDOMHash(hash string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.expectedDOMHash = hash
	r.mu.Unlock()
}

// Snapshot returns a detached, immutable copy of the recorded Session.
func (r *Recorder) Snapshot() Session {
	if r == nil {
		return Session{FormatVersion: Version, InitialURL: "/"}
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	steps := make([]Step, len(r.steps))
	for i, st := range r.steps {
		cp := st
		if len(st.Meta) > 0 {
			cp.Meta = make(map[string]string, len(st.Meta))
			for k, v := range st.Meta {
				cp.Meta[k] = v
			}
		}
		steps[i] = cp
	}
	return Session{
		FormatVersion:   Version,
		AppVersion:      r.appVersion,
		InitialURL:      r.initialURL,
		InitialLocale:   r.initialLocale,
		Seed:            r.seed,
		Steps:           steps,
		ExpectedError:   r.expectedError,
		ExpectedDOMHash: r.expectedDOMHash,
	}
}

const hexDigits = "0123456789abcdef"

// HashDOM computes a deterministic 64-bit FNV-1a hash of serialized DOM HTML,
// formatted as "fnv1a64:<16-lowercase-hex>".
func HashDOM(html string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(html))
	sum := h.Sum64()
	var out [24]byte
	copy(out[:8], "fnv1a64:")
	for i := range 16 {
		shift := uint(60 - i*4)
		out[8+i] = hexDigits[(sum>>shift)&0xf]
	}
	return string(out[:])
}

// EncodeJSON serializes s into canonical, deterministic RFC 8259 JSON with
// fixed field order and lexicographically sorted Meta map keys.
func EncodeJSON(s Session) ([]byte, error) {
	ver := s.FormatVersion
	if ver == 0 {
		ver = Version
	}
	if ver < 1 || ver > Version {
		return nil, replayErr("replay: unsupported formatVersion")
	}
	initialURL := s.InitialURL
	if initialURL == "" {
		initialURL = "/"
	}

	var b strings.Builder
	b.Grow(256 + len(s.Steps)*96)
	b.WriteByte('{')
	b.WriteString(`"formatVersion":`)
	b.WriteString(strconv.Itoa(ver))
	if s.AppVersion != "" {
		b.WriteString(`,"appVersion":`)
		writeJSONString(&b, s.AppVersion)
	}
	b.WriteString(`,"initialURL":`)
	writeJSONString(&b, initialURL)
	if s.InitialLocale != "" {
		b.WriteString(`,"initialLocale":`)
		writeJSONString(&b, s.InitialLocale)
	}
	if s.Seed != 0 {
		b.WriteString(`,"seed":`)
		b.WriteString(strconv.FormatInt(s.Seed, 10))
	}
	b.WriteString(`,"steps":[`)
	for i, st := range s.Steps {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"seq":`)
		b.WriteString(strconv.Itoa(st.Seq))
		b.WriteString(`,"offsetMs":`)
		b.WriteString(strconv.FormatInt(st.OffsetMs, 10))
		b.WriteString(`,"kind":`)
		writeJSONString(&b, string(st.Kind))
		if st.Selector != "" {
			b.WriteString(`,"selector":`)
			writeJSONString(&b, st.Selector)
		}
		if st.Value != "" {
			b.WriteString(`,"value":`)
			writeJSONString(&b, st.Value)
		}
		if st.Target != "" {
			b.WriteString(`,"target":`)
			writeJSONString(&b, st.Target)
		}
		if len(st.Meta) > 0 {
			b.WriteString(`,"meta":{`)
			keys := make([]string, 0, len(st.Meta))
			for k := range st.Meta {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for j, k := range keys {
				if j > 0 {
					b.WriteByte(',')
				}
				writeJSONString(&b, k)
				b.WriteByte(':')
				writeJSONString(&b, st.Meta[k])
			}
			b.WriteByte('}')
		}
		b.WriteByte('}')
	}
	b.WriteByte(']')
	if s.ExpectedError != "" {
		b.WriteString(`,"expectedError":`)
		writeJSONString(&b, s.ExpectedError)
	}
	if s.ExpectedDOMHash != "" {
		b.WriteString(`,"expectedDOMHash":`)
		writeJSONString(&b, s.ExpectedDOMHash)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

func writeJSONString(b *strings.Builder, s string) {
	b.WriteByte('"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c >= 0x20 && c != '"' && c != '\\' {
				i++
				continue
			}
			if i > start {
				b.WriteString(s[start:i])
			}
			switch c {
			case '"':
				b.WriteString(`\"`)
			case '\\':
				b.WriteString(`\\`)
			case '\b':
				b.WriteString(`\b`)
			case '\f':
				b.WriteString(`\f`)
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			default:
				b.WriteString(`\u00`)
				b.WriteByte(hexDigits[c>>4])
				b.WriteByte(hexDigits[c&0xf])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			if i > start {
				b.WriteString(s[start:i])
			}
			b.WriteString(`\ufffd`)
			i++
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		b.WriteString(s[start:])
	}
	b.WriteByte('"')
}

const (
	maxReplayJSONBytes = 16 << 20
	maxReplaySteps     = 100_000
	maxJSONDepth       = 64
)

// DecodeJSON parses a Session from RFC 8259 JSON without using reflect or encoding/json.
func DecodeJSON(raw []byte) (Session, error) {
	if len(raw) > maxReplayJSONBytes {
		return Session{}, replayErr("replay: JSON payload exceeds maximum allowed size")
	}
	p := jsonParser{data: raw}
	p.skipWS()
	if !p.consume('{') {
		return Session{}, replayErr("replay: expected JSON object")
	}

	var sess Session
	p.skipWS()
	if !p.peek('}') {
		for {
			key, err := p.parseString()
			if err != nil {
				return Session{}, err
			}
			p.skipWS()
			if !p.consume(':') {
				return Session{}, replayErr("replay: expected ':' after key")
			}
			p.skipWS()
			switch key {
			case "formatVersion":
				v, err := p.parseInt64()
				if err != nil {
					return Session{}, err
				}
				sess.FormatVersion = int(v)
			case "appVersion":
				v, err := p.parseStringOrNull()
				if err != nil {
					return Session{}, err
				}
				sess.AppVersion = v
			case "initialURL":
				v, err := p.parseStringOrNull()
				if err != nil {
					return Session{}, err
				}
				sess.InitialURL = v
			case "initialLocale":
				v, err := p.parseStringOrNull()
				if err != nil {
					return Session{}, err
				}
				sess.InitialLocale = v
			case "seed":
				v, err := p.parseInt64()
				if err != nil {
					return Session{}, err
				}
				sess.Seed = v
			case "steps":
				steps, err := p.parseSteps()
				if err != nil {
					return Session{}, err
				}
				sess.Steps = steps
			case "expectedError":
				v, err := p.parseStringOrNull()
				if err != nil {
					return Session{}, err
				}
				sess.ExpectedError = v
			case "expectedDOMHash":
				v, err := p.parseStringOrNull()
				if err != nil {
					return Session{}, err
				}
				sess.ExpectedDOMHash = v
			default:
				if err := p.skipValue(); err != nil {
					return Session{}, err
				}
			}
			p.skipWS()
			if p.consume(',') {
				p.skipWS()
				continue
			}
			break
		}
	}
	if !p.consume('}') {
		return Session{}, replayErr("replay: expected '}' closing session object")
	}
	p.skipWS()
	if p.pos != len(p.data) {
		return Session{}, replayErr("replay: unexpected trailing JSON data")
	}

	if sess.FormatVersion == 0 {
		sess.FormatVersion = Version
	}
	if sess.FormatVersion < 1 || sess.FormatVersion > Version {
		return Session{}, replayErr("replay: unsupported formatVersion")
	}
	if sess.InitialURL == "" {
		sess.InitialURL = "/"
	}
	return sess, nil
}

type jsonParser struct {
	data []byte
	pos  int
}

func (p *jsonParser) skipWS() {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *jsonParser) peek(ch byte) bool {
	return p.pos < len(p.data) && p.data[p.pos] == ch
}

func (p *jsonParser) consume(ch byte) bool {
	if p.peek(ch) {
		p.pos++
		return true
	}
	return false
}

func (p *jsonParser) consumeLiteral(lit string) bool {
	if p.pos+len(lit) > len(p.data) {
		return false
	}
	for i := 0; i < len(lit); i++ {
		if p.data[p.pos+i] != lit[i] {
			return false
		}
	}
	p.pos += len(lit)
	return true
}

func (p *jsonParser) parseStringOrNull() (string, error) {
	if p.consumeLiteral("null") {
		return "", nil
	}
	return p.parseString()
}

func (p *jsonParser) parseString() (string, error) {
	if !p.consume('"') {
		return "", replayErr("replay: expected JSON string")
	}
	start := p.pos
	hasEscape := false
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		if c == '"' {
			raw := string(p.data[start:p.pos])
			p.pos++
			// RFC 8259 text is UTF-8; invalid bytes would not survive a round trip
			// through EncodeJSON, which replaces them with U+FFFD.
			if !utf8.ValidString(raw) {
				return "", replayErr("replay: invalid UTF-8 in JSON string")
			}
			if !hasEscape {
				return raw, nil
			}
			return unescapeJSONString(raw)
		}
		if c == '\\' {
			hasEscape = true
			p.pos += 2
			continue
		}
		if c < 0x20 {
			return "", replayErr("replay: unescaped control character in JSON string")
		}
		p.pos++
	}
	return "", replayErr("replay: unterminated JSON string")
}

func unescapeJSONString(raw string) (string, error) {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); {
		c := raw[i]
		if c != '\\' {
			b.WriteByte(c)
			i++
			continue
		}
		i++
		if i >= len(raw) {
			return "", replayErr("replay: incomplete JSON escape")
		}
		switch raw[i] {
		case '"', '\\', '/':
			b.WriteByte(raw[i])
			i++
		case 'b':
			b.WriteByte('\b')
			i++
		case 'f':
			b.WriteByte('\f')
			i++
		case 'n':
			b.WriteByte('\n')
			i++
		case 'r':
			b.WriteByte('\r')
			i++
		case 't':
			b.WriteByte('\t')
			i++
		case 'u':
			r1, ok := parseHex4(raw[i+1:])
			if !ok {
				return "", replayErr("replay: invalid \\u escape in JSON string")
			}
			i += 5
			if utf16.IsSurrogate(r1) && i+6 <= len(raw) && raw[i] == '\\' && raw[i+1] == 'u' {
				if r2, ok2 := parseHex4(raw[i+2:]); ok2 {
					b.WriteRune(utf16.DecodeRune(r1, r2))
					i += 6
					continue
				}
			}
			b.WriteRune(r1)
		default:
			return "", replayErr("replay: invalid JSON escape sequence")
		}
	}
	return b.String(), nil
}

func parseHex4(s string) (rune, bool) {
	if len(s) < 4 {
		return 0, false
	}
	var v rune
	for i := 0; i < 4; i++ {
		c := s[i]
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= rune(c - '0')
		case c >= 'a' && c <= 'f':
			v |= rune(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			v |= rune(c - 'A' + 10)
		default:
			return 0, false
		}
	}
	return v, true
}

func (p *jsonParser) parseInt64() (int64, error) {
	start := p.pos
	if p.peek('-') {
		p.pos++
	}
	if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
		return 0, replayErr("replay: expected JSON integer")
	}
	for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
		p.pos++
	}
	v, err := strconv.ParseInt(string(p.data[start:p.pos]), 10, 64)
	if err != nil {
		return 0, replayErr("replay: invalid JSON integer")
	}
	return v, nil
}

func (p *jsonParser) parseSteps() ([]Step, error) {
	if p.consumeLiteral("null") {
		return nil, nil
	}
	if !p.consume('[') {
		return nil, replayErr("replay: expected JSON array for steps")
	}
	p.skipWS()
	steps := make([]Step, 0)
	if p.consume(']') {
		return steps, nil
	}
	for {
		if len(steps) >= maxReplaySteps {
			return nil, replayErr("replay: step count exceeds maximum allowed")
		}
		st, err := p.parseStep()
		if err != nil {
			return nil, err
		}
		steps = append(steps, st)
		p.skipWS()
		if p.consume(',') {
			p.skipWS()
			continue
		}
		if p.consume(']') {
			return steps, nil
		}
		return nil, replayErr("replay: expected ',' or ']' in steps array")
	}
}

func (p *jsonParser) parseStep() (Step, error) {
	p.skipWS()
	if !p.consume('{') {
		return Step{}, replayErr("replay: expected JSON object for step")
	}
	var st Step
	p.skipWS()
	if !p.peek('}') {
		for {
			key, err := p.parseString()
			if err != nil {
				return Step{}, err
			}
			p.skipWS()
			if !p.consume(':') {
				return Step{}, replayErr("replay: expected ':' in step")
			}
			p.skipWS()
			switch key {
			case "seq":
				v, err := p.parseInt64()
				if err != nil {
					return Step{}, err
				}
				st.Seq = int(v)
			case "offsetMs":
				v, err := p.parseInt64()
				if err != nil {
					return Step{}, err
				}
				st.OffsetMs = v
			case "kind":
				v, err := p.parseString()
				if err != nil {
					return Step{}, err
				}
				st.Kind = EventKind(v)
			case "selector":
				v, err := p.parseStringOrNull()
				if err != nil {
					return Step{}, err
				}
				st.Selector = v
			case "value":
				v, err := p.parseStringOrNull()
				if err != nil {
					return Step{}, err
				}
				st.Value = v
			case "target":
				v, err := p.parseStringOrNull()
				if err != nil {
					return Step{}, err
				}
				st.Target = v
			case "meta":
				m, err := p.parseStringMap()
				if err != nil {
					return Step{}, err
				}
				st.Meta = m
			default:
				if err := p.skipValue(); err != nil {
					return Step{}, err
				}
			}
			p.skipWS()
			if p.consume(',') {
				p.skipWS()
				continue
			}
			break
		}
	}
	if !p.consume('}') {
		return Step{}, replayErr("replay: expected '}' closing step object")
	}
	return st, nil
}

func (p *jsonParser) parseStringMap() (map[string]string, error) {
	if p.consumeLiteral("null") {
		return nil, nil
	}
	if !p.consume('{') {
		return nil, replayErr("replay: expected JSON object for meta")
	}
	p.skipWS()
	if p.consume('}') {
		return nil, nil
	}
	m := make(map[string]string)
	for {
		k, err := p.parseString()
		if err != nil {
			return nil, err
		}
		p.skipWS()
		if !p.consume(':') {
			return nil, replayErr("replay: expected ':' in meta object")
		}
		p.skipWS()
		v, err := p.parseStringOrNull()
		if err != nil {
			return nil, err
		}
		m[k] = v
		p.skipWS()
		if p.consume(',') {
			p.skipWS()
			continue
		}
		if p.consume('}') {
			return m, nil
		}
		return nil, replayErr("replay: expected ',' or '}' in meta object")
	}
}

func (p *jsonParser) skipValue() error {
	return p.skipValueDepth(0)
}

func (p *jsonParser) skipValueDepth(depth int) error {
	p.skipWS()
	if p.pos >= len(p.data) {
		return replayErr("replay: unexpected end of JSON")
	}
	switch p.data[p.pos] {
	case '"':
		_, err := p.parseString()
		return err
	case '{':
		if depth >= maxJSONDepth {
			return replayErr("replay: JSON nesting depth exceeds maximum allowed")
		}
		p.pos++
		p.skipWS()
		if p.consume('}') {
			return nil
		}
		for {
			if _, err := p.parseString(); err != nil {
				return err
			}
			p.skipWS()
			if !p.consume(':') {
				return replayErr("replay: expected ':' in skipped object")
			}
			if err := p.skipValueDepth(depth + 1); err != nil {
				return err
			}
			p.skipWS()
			if p.consume(',') {
				p.skipWS()
				continue
			}
			if p.consume('}') {
				return nil
			}
			return replayErr("replay: unterminated skipped object")
		}
	case '[':
		if depth >= maxJSONDepth {
			return replayErr("replay: JSON nesting depth exceeds maximum allowed")
		}
		p.pos++
		p.skipWS()
		if p.consume(']') {
			return nil
		}
		for {
			if err := p.skipValueDepth(depth + 1); err != nil {
				return err
			}
			p.skipWS()
			if p.consume(',') {
				p.skipWS()
				continue
			}
			if p.consume(']') {
				return nil
			}
			return replayErr("replay: unterminated skipped array")
		}
	case 't':
		if p.consumeLiteral("true") {
			return nil
		}
		return replayErr("replay: invalid JSON literal")
	case 'f':
		if p.consumeLiteral("false") {
			return nil
		}
		return replayErr("replay: invalid JSON literal")
	case 'n':
		if p.consumeLiteral("null") {
			return nil
		}
		return replayErr("replay: invalid JSON literal")
	default:
		return p.skipNumber()
	}
}

// skipNumber consumes one number conforming strictly to RFC 8259 Section 6:
//
//	number = [ minus ] int [ frac ] [ exp ]
//	int    = zero / ( digit1-9 *DIGIT )
//	frac   = decimal-point 1*DIGIT
//	exp    = e [ minus / plus ] 1*DIGIT
func (p *jsonParser) skipNumber() error {
	p.consume('-')
	if p.pos >= len(p.data) {
		return replayErr("replay: invalid JSON number")
	}
	if p.data[p.pos] == '0' {
		p.pos++
	} else if p.data[p.pos] >= '1' && p.data[p.pos] <= '9' {
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	} else {
		return replayErr("replay: invalid JSON number")
	}
	if p.consume('.') {
		if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
			return replayErr("replay: invalid JSON number")
		}
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	}
	if p.pos < len(p.data) && (p.data[p.pos] == 'e' || p.data[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.data) && (p.data[p.pos] == '+' || p.data[p.pos] == '-') {
			p.pos++
		}
		if p.pos >= len(p.data) || p.data[p.pos] < '0' || p.data[p.pos] > '9' {
			return replayErr("replay: invalid JSON number")
		}
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	}
	return nil
}

// replayErr returns a decode error carrying the replay decode code.
func replayErr(msg string) error {
	return errcode.New(errcode.ReplayDecode, msg, nil)
}
