package replay

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	defaultFlightMaxSteps = 200
	redactedPlaceholder   = "[REDACTED]"
)

// RedactPolicy controls PII and secret redaction for RedactString and FlightRecorder.
type RedactPolicy struct {
	// RedactSelectors lists case-insensitive selector or key patterns whose
	// non-empty values are completely replaced with "[REDACTED]".
	RedactSelectors []string
	// RedactEmails scrubs email addresses when true.
	RedactEmails bool
	// RedactTokens scrubs Bearer tokens, JWTs (eyJ...), and prefixed API tokens
	// (sk_..., ghp_..., etc.) when true.
	RedactTokens bool
	// RedactCardNumbers scrubs 13-19 digit payment-card sequences (with optional
	// spaces or dashes) when true.
	RedactCardNumbers bool
	// Custom is an optional user-supplied scrubber invoked with the field name
	// (selector, target, meta key, "error", or "") and value.
	Custom func(field, value string) string
}

// DefaultRedactPolicy returns the recommended production privacy redaction policy.
func DefaultRedactPolicy() RedactPolicy {
	return RedactPolicy{
		RedactSelectors: []string{
			`[type="password"]`,
			`[type='password']`,
			`[name="pwd"]`,
			`[name='pwd']`,
			`[data-fw-redact]`,
			`data-fw-redact`,
			`#password`,
			`#pwd`,
			`#token`,
			`#secret`,
			`password`,
			`passwd`,
			`passphrase`,
			`token`,
			`secret`,
		},
		RedactEmails:      true,
		RedactTokens:      true,
		RedactCardNumbers: true,
	}
}

func isZeroPolicy(p RedactPolicy) bool {
	return p.RedactSelectors == nil &&
		!p.RedactEmails &&
		!p.RedactTokens &&
		!p.RedactCardNumbers &&
		p.Custom == nil
}

// RedactString scrubs sensitive patterns from s according to p using pure-Go
// byte scanning with zero regexp dependency.
func RedactString(s string, p RedactPolicy) string {
	return redactField("", s, p)
}

func redactField(field, s string, p RedactPolicy) string {
	if s == "" {
		return ""
	}
	out := s
	// 1. Scrub raw URL query and fragment key=value pairs while '&' and '#'
	//    remain structural delimiters so percent-encoded '&' inside a secret
	//    value cannot truncate redaction.
	if p.RedactTokens || len(p.RedactSelectors) > 0 {
		out = applySpans(out, findURLQueryFragmentSpans(out, p))
	}
	// 2. Scrub tokens, key=value / JSON secrets, emails, and card numbers on raw text.
	if p.RedactTokens {
		out = applySpans(out, findTokenSpans(out))
	}
	if p.RedactTokens || len(p.RedactSelectors) > 0 {
		out = applySpans(out, findKeyValueSecretSpans(out, p))
	}
	if p.RedactEmails {
		out = applySpans(out, findEmailSpans(out))
	}
	if p.RedactCardNumbers {
		out = applySpans(out, findCardNumberSpans(out))
	}
	// 3. Percent-decode and re-scan when '%' is present, mapping matched decoded
	//    ranges back to original byte spans so encoded PII/secrets (%40, %20, etc.)
	//    are redacted without mangling unrelated percent escapes.
	if strings.IndexByte(out, '%') >= 0 {
		out = scrubPercentDecoded(out, p)
	}
	if p.Custom != nil {
		out = p.Custom(field, out)
	}
	return out
}

// FlightOptions configures a bounded production FlightRecorder.
type FlightOptions struct {
	// MaxSteps is the fixed ring-buffer capacity (defaults to 200 when <= 0).
	MaxSteps int
	// URL is the initial route or URL recorded in crash snapshots (defaults to "/").
	URL string
	// Policy defines PII and secret redaction rules. If completely zero-valued,
	// DefaultRedactPolicy() is applied.
	Policy RedactPolicy
	// OnCrash is an optional callback invoked by ExportCrashReport with the
	// encoded .fwreplay.json bytes.
	OnCrash func(crashJSON []byte)
}

// FlightRecorder is a bounded, thread-safe, privacy-redacted ring buffer of
// recent replay steps designed for opt-in production crash reporting.
type FlightRecorder struct {
	ctx     context.Context
	mu      sync.Mutex
	url     string
	policy  RedactPolicy
	onCrash func([]byte)
	nowMs   func() int64
	startMs int64

	buf     []Step
	head    int
	count   int
	nextSeq int
}

// NewFlightRecorder creates a bounded production FlightRecorder.
func NewFlightRecorder(ctx context.Context, opts FlightOptions) *FlightRecorder {
	maxSteps := opts.MaxSteps
	if maxSteps <= 0 {
		maxSteps = defaultFlightMaxSteps
	}
	policy := opts.Policy
	if isZeroPolicy(policy) {
		policy = DefaultRedactPolicy()
	}
	if len(policy.RedactSelectors) > 0 {
		policy.RedactSelectors = append([]string(nil), policy.RedactSelectors...)
	}
	initialURL := opts.URL
	if initialURL == "" {
		initialURL = "/"
	}
	initialURL = redactField("url", initialURL, policy)
	nowFn := func() int64 {
		return time.Now().UnixMilli()
	}
	return &FlightRecorder{
		ctx:     ctx,
		url:     initialURL,
		policy:  policy,
		onCrash: opts.OnCrash,
		nowMs:   nowFn,
		startMs: nowFn(),
		buf:     make([]Step, maxSteps),
	}
}

// Len returns the number of steps currently retained in the ring buffer.
func (fr *FlightRecorder) Len() int {
	if fr == nil {
		return 0
	}
	fr.mu.Lock()
	defer fr.mu.Unlock()
	return fr.count
}

// Cap returns the fixed ring-buffer step capacity.
func (fr *FlightRecorder) Cap() int {
	if fr == nil {
		return 0
	}
	return len(fr.buf)
}

// Record scrubs sensitive values from step and stores it in the ring buffer,
// overwriting the oldest entry once capacity is reached.
func (fr *FlightRecorder) Record(step Step) {
	if fr == nil {
		return
	}
	if fr.ctx != nil && fr.ctx.Err() != nil {
		return
	}

	fr.mu.Lock()
	defer fr.mu.Unlock()

	fr.nextSeq++
	if step.Seq <= 0 {
		step.Seq = fr.nextSeq
	}
	if step.OffsetMs == 0 && fr.nowMs != nil {
		off := fr.nowMs() - fr.startMs
		if off < 0 {
			off = 0
		}
		step.OffsetMs = off
	}

	scrubbed := fr.scrubStep(step)
	fr.buf[fr.head] = scrubbed
	fr.head = (fr.head + 1) % len(fr.buf)
	if fr.count < len(fr.buf) {
		fr.count++
	}
}

func (fr *FlightRecorder) scrubStep(step Step) Step {
	cp := step
	fieldName := cp.Selector
	if fieldName == "" {
		fieldName = cp.Target
	}

	sensitiveField := matchesRedactSelector(cp.Selector, fr.policy.RedactSelectors) ||
		matchesRedactSelector(cp.Target, fr.policy.RedactSelectors)

	if cp.Selector != "" {
		cp.Selector = redactField("selector", cp.Selector, fr.policy)
	}
	if cp.Value != "" {
		if sensitiveField {
			cp.Value = redactedPlaceholder
		} else {
			cp.Value = redactField(fieldName, cp.Value, fr.policy)
		}
	}
	if cp.Target != "" {
		cp.Target = redactField("target", cp.Target, fr.policy)
	}
	if len(step.Meta) > 0 {
		cp.Meta = make(map[string]string, len(step.Meta))
		for k, v := range step.Meta {
			scrubbedKey := redactField("meta_key", k, fr.policy)
			if v != "" && (sensitiveField || matchesRedactSelector(k, fr.policy.RedactSelectors)) {
				cp.Meta[scrubbedKey] = redactedPlaceholder
			} else {
				cp.Meta[scrubbedKey] = redactField(k, v, fr.policy)
			}
		}
	} else {
		cp.Meta = nil
	}
	return cp
}

// Snapshot returns a detached, chronologically ordered replay Session suitable
// for deterministic bug-report reproduction, with crashErr scrubbed if non-nil.
func (fr *FlightRecorder) Snapshot(crashErr error) *Session {
	if fr == nil {
		sess := &Session{
			FormatVersion: Version,
			InitialURL:    "/",
			Steps:         []Step{},
		}
		if crashErr != nil {
			sess.ExpectedError = RedactString(crashErr.Error(), DefaultRedactPolicy())
		}
		return sess
	}

	fr.mu.Lock()
	capN := len(fr.buf)
	count := fr.count
	start := 0
	if capN > 0 {
		start = (fr.head - count + capN) % capN
	}
	steps := make([]Step, count)
	for i := 0; i < count; i++ {
		st := fr.buf[(start+i)%capN]
		if len(st.Meta) > 0 {
			m := make(map[string]string, len(st.Meta))
			for k, v := range st.Meta {
				m[k] = v
			}
			st.Meta = m
		}
		steps[i] = st
	}
	initialURL := fr.url
	policy := fr.policy
	fr.mu.Unlock()

	if initialURL == "" {
		initialURL = "/"
	}
	sess := &Session{
		FormatVersion: Version,
		InitialURL:    initialURL,
		Steps:         steps,
	}
	if crashErr != nil {
		sess.ExpectedError = redactField("error", crashErr.Error(), policy)
	}
	return sess
}

// ExportCrashReport encodes Snapshot(crashErr) into canonical .fwreplay.json
// bytes via EncodeJSON and invokes opts.OnCrash if configured.
func (fr *FlightRecorder) ExportCrashReport(crashErr error) ([]byte, error) {
	sess := fr.Snapshot(crashErr)
	raw, err := EncodeJSON(*sess)
	if err != nil {
		return nil, err
	}
	if fr != nil && fr.onCrash != nil {
		fr.onCrash(append([]byte(nil), raw...))
	}
	return raw, nil
}

func matchesRedactSelector(candidate string, selectors []string) bool {
	if candidate == "" || len(selectors) == 0 {
		return false
	}
	lower := strings.ToLower(candidate)
	for _, rawPat := range selectors {
		pat := strings.ToLower(strings.TrimSpace(rawPat))
		if pat == "" {
			continue
		}
		if strings.Contains(lower, pat) {
			return true
		}
		// Match attribute selectors like [data-fw-redact] against [data-fw-redact="true"].
		if len(pat) > 2 && pat[0] == '[' && pat[len(pat)-1] == ']' && !strings.ContainsRune(pat, '=') {
			if strings.Contains(lower, pat[:len(pat)-1]+"=") {
				return true
			}
		}
	}
	return false
}

type textSpan struct {
	start int
	end   int
}

func applySpans(s string, spans []textSpan) string {
	if len(spans) == 0 {
		return s
	}
	if len(spans) > 1 {
		slices.SortFunc(spans, func(a, b textSpan) int {
			if a.start != b.start {
				if a.start < b.start {
					return -1
				}
				return 1
			}
			if a.end < b.end {
				return -1
			}
			if a.end > b.end {
				return 1
			}
			return 0
		})
	}

	merged := make([]textSpan, 0, len(spans))
	for _, sp := range spans {
		if sp.start < 0 {
			sp.start = 0
		}
		if sp.end > len(s) {
			sp.end = len(s)
		}
		if sp.end <= sp.start {
			continue
		}
		if len(merged) > 0 && sp.start < merged[len(merged)-1].end {
			if sp.end > merged[len(merged)-1].end {
				merged[len(merged)-1].end = sp.end
			}
			continue
		}
		merged = append(merged, sp)
	}
	if len(merged) == 0 {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, sp := range merged {
		b.WriteString(s[last:sp.start])
		b.WriteString(redactedPlaceholder)
		last = sp.end
	}
	b.WriteString(s[last:])
	return b.String()
}

func collectDecodedSpans(decoded string, p RedactPolicy) []textSpan {
	var spans []textSpan
	if p.RedactTokens || len(p.RedactSelectors) > 0 {
		spans = append(spans, findURLQueryFragmentSpans(decoded, p)...)
	}
	if p.RedactTokens {
		spans = append(spans, findTokenSpans(decoded)...)
	}
	if p.RedactTokens || len(p.RedactSelectors) > 0 {
		spans = append(spans, findKeyValueSecretSpans(decoded, p)...)
	}
	if p.RedactEmails {
		spans = append(spans, findEmailSpans(decoded)...)
	}
	if p.RedactCardNumbers {
		spans = append(spans, findCardNumberSpans(decoded)...)
	}
	return spans
}

func scrubPercentDecoded(s string, p RedactPolicy) string {
	d1, s1, e1, ok1 := percentDecodeWithMap(s)
	if !ok1 {
		return s
	}

	var mapped []textSpan
	for _, sp := range collectDecodedSpans(d1, p) {
		if sp.start >= 0 && sp.end > sp.start && sp.end <= len(s1) {
			mapped = append(mapped, textSpan{start: s1[sp.start], end: e1[sp.end-1]})
		}
	}

	// Support double-encoded URLs (e.g. %2540 or %2520 in nested redirects).
	if strings.IndexByte(d1, '%') >= 0 {
		if d2, s2, e2, ok2 := percentDecodeWithMap(d1); ok2 {
			for _, sp := range collectDecodedSpans(d2, p) {
				if sp.start >= 0 && sp.end > sp.start && sp.end <= len(s2) {
					d1Start := s2[sp.start]
					d1End := e2[sp.end-1]
					if d1Start >= 0 && d1End > d1Start && d1End <= len(s1) {
						mapped = append(mapped, textSpan{start: s1[d1Start], end: e1[d1End-1]})
					}
				}
			}
		}
	}

	return applySpans(s, mapped)
}

func percentDecodeWithMap(s string) (decoded string, origStart []int, origEnd []int, changed bool) {
	if strings.IndexByte(s, '%') < 0 {
		return s, nil, nil, false
	}
	var b strings.Builder
	b.Grow(len(s))
	origStart = make([]int, 0, len(s))
	origEnd = make([]int, 0, len(s))
	for i := 0; i < len(s); {
		if s[i] == '%' && i+2 < len(s) {
			if hi, ok1 := fromHexDigit(s[i+1]); ok1 {
				if lo, ok2 := fromHexDigit(s[i+2]); ok2 {
					b.WriteByte((hi << 4) | lo)
					origStart = append(origStart, i)
					origEnd = append(origEnd, i+3)
					i += 3
					changed = true
					continue
				}
			}
		}
		b.WriteByte(s[i])
		origStart = append(origStart, i)
		origEnd = append(origEnd, i+1)
		i++
	}
	if !changed {
		return s, nil, nil, false
	}
	return b.String(), origStart, origEnd, true
}

func percentDecodeSimple(s string) string {
	d, _, _, changed := percentDecodeWithMap(s)
	if !changed {
		return s
	}
	return d
}

func fromHexDigit(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

var tokenPrefixes = []string{
	"sk_",
	"sk-",
	"rk_",
	"whsec_",
	"ghp_",
	"gho_",
	"ghu_",
	"ghs_",
	"ghr_",
	"github_pat_",
	"xoxb-",
	"xoxp-",
	"xoxa-",
	"glpat-",
	"AKIA",
	"ASIA",
	"AIza",
}

var sensitiveKeySubstrings = []string{
	"password",
	"passwd",
	"passphrase",
	"secret",
	"token",
	"api_key",
	"apikey",
	"api-key",
	"private_key",
	"privatekey",
	"private-key",
	"access_key",
	"accesskey",
	"access-key",
	"authorization",
	"credential",
	"jwt",
	"session_id",
	"sessionid",
	"session-id",
}

var sensitiveKeyExactTokens = []string{
	"pwd",
	"auth",
	"pass",
}

func isSensitiveKeyName(key string, p RedactPolicy) bool {
	if key == "" {
		return false
	}
	decoded := percentDecodeSimple(key)
	lower := strings.ToLower(strings.TrimSpace(decoded))
	if lower == "" {
		return false
	}
	if p.RedactTokens {
		for _, sub := range sensitiveKeySubstrings {
			if strings.Contains(lower, sub) {
				return true
			}
		}
		for _, tok := range sensitiveKeyExactTokens {
			if hasKeySegment(lower, tok) {
				return true
			}
		}
	}
	for _, rawPat := range p.RedactSelectors {
		pat := strings.ToLower(strings.TrimSpace(rawPat))
		if pat == "" || pat[0] == '[' || pat[0] == '#' || pat[0] == '.' {
			continue
		}
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}

func hasKeySegment(s, tok string) bool {
	idx := 0
	for idx <= len(s)-len(tok) {
		rel := strings.Index(s[idx:], tok)
		if rel < 0 {
			return false
		}
		pos := idx + rel
		end := pos + len(tok)
		leftOK := pos == 0 || s[pos-1] == '_' || s[pos-1] == '-' || s[pos-1] == '.'
		rightOK := end == len(s) || s[end] == '_' || s[end] == '-' || s[end] == '.'
		if leftOK && rightOK {
			return true
		}
		idx = pos + 1
	}
	return false
}

func findURLQueryFragmentSpans(s string, p RedactPolicy) []textSpan {
	if strings.IndexByte(s, '=') < 0 {
		return nil
	}
	var spans []textSpan
	for i := 0; i < len(s); i++ {
		if s[i] != '?' && s[i] != '#' {
			continue
		}
		pos := i + 1
		for pos < len(s) {
			if isURLQueryStopChar(s[pos]) || s[pos] == '#' {
				break
			}
			pairStart := pos
			eqPos := -1
			for pos < len(s) && s[pos] != '&' && s[pos] != '#' && !isURLQueryStopChar(s[pos]) {
				if s[pos] == '=' && eqPos < 0 {
					eqPos = pos
				}
				pos++
			}
			if eqPos > pairStart {
				keyRaw := s[pairStart:eqPos]
				valStart := eqPos + 1
				if strings.HasPrefix(s[valStart:], redactedPlaceholder) {
					pos = valStart + len(redactedPlaceholder)
					if pos < len(s) && s[pos] == '&' {
						pos++
						continue
					}
					break
				}
				valEnd := pos
				if valEnd > valStart && isSensitiveKeyName(keyRaw, p) {
					spans = append(spans, textSpan{start: valStart, end: valEnd})
				}
			}
			if pos < len(s) && s[pos] == '&' {
				pos++
				continue
			}
			break
		}
	}
	return spans
}

func isURLQueryStopChar(c byte) bool {
	if c <= 0x20 || c >= 0x7f {
		return true
	}
	switch c {
	case '"', '\'', ')', ']', '}', '<', '>', ';', ',':
		return true
	default:
		return false
	}
}

func findKeyValueSecretSpans(s string, p RedactPolicy) []textSpan {
	var spans []textSpan
	for i := 0; i < len(s); {
		// 1. JSON / JS object quoted key-value: "access_token": "secret" or 'access_token': 'secret'
		if s[i] == '"' || s[i] == '\'' {
			quote := s[i]
			kEnd, ok := scanQuotedEnd(s, i, quote)
			if ok && kEnd > i+1 && kEnd-(i+1) <= 64 {
				j := kEnd + 1
				for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
					j++
				}
				if j < len(s) && s[j] == ':' {
					j++
					for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
						j++
					}
					key := s[i+1 : kEnd]
					if j < len(s) && (s[j] == '"' || s[j] == '\'') && isSensitiveKeyName(key, p) {
						vQuote := s[j]
						vEnd, vOK := scanQuotedEnd(s, j, vQuote)
						if vOK {
							if vEnd > j+1 && s[j+1:vEnd] != redactedPlaceholder {
								spans = append(spans, textSpan{start: j + 1, end: vEnd})
							}
							i = vEnd + 1
							continue
						}
					}
				}
			}
			i++
			continue
		}

		// 2. Unquoted key=value / key="value" / key='value'
		if isKeyChar(s[i]) && (i == 0 || !isKeyChar(s[i-1])) {
			kEnd := i
			for kEnd < len(s) && isKeyChar(s[kEnd]) {
				kEnd++
			}
			if kEnd < len(s) && s[kEnd] == '=' && isSensitiveKeyName(s[i:kEnd], p) {
				vStart := kEnd + 1
				if vStart < len(s) && (s[vStart] == '"' || s[vStart] == '\'') {
					vEnd, vOK := scanQuotedEnd(s, vStart, s[vStart])
					if vOK {
						if vEnd > vStart+1 && s[vStart+1:vEnd] != redactedPlaceholder {
							spans = append(spans, textSpan{start: vStart + 1, end: vEnd})
						}
						i = vEnd + 1
						continue
					}
				} else if strings.HasPrefix(s[vStart:], redactedPlaceholder) {
					i = vStart + len(redactedPlaceholder)
					continue
				} else {
					vEnd := vStart
					for vEnd < len(s) && !isKVValueStopChar(s[vEnd]) {
						vEnd++
					}
					if vEnd > vStart {
						spans = append(spans, textSpan{start: vStart, end: vEnd})
					}
					i = vEnd
					continue
				}
			}
			i = kEnd
			continue
		}

		i++
	}
	return spans
}

func scanQuotedEnd(s string, openIdx int, quote byte) (int, bool) {
	for j := openIdx + 1; j < len(s); j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == quote {
			return j, true
		}
		if s[j] == '\n' || s[j] == '\r' {
			return 0, false
		}
	}
	return 0, false
}

func isKeyChar(c byte) bool {
	return isAlphaNum(c) || c == '_' || c == '-' || c == '.'
}

func isKVValueStopChar(c byte) bool {
	if c <= 0x20 || c >= 0x7f {
		return true
	}
	switch c {
	case '&', '#', ';', ',', ')', ']', '}', '<', '>', '"', '\'':
		return true
	default:
		return false
	}
}

func findTokenSpans(s string) []textSpan {
	var spans []textSpan
	for i := 0; i < len(s); {
		if !atWordBoundary(s, i) {
			i++
			continue
		}

		// 1. Bearer <token> or Basic <token>
		if end, ok := matchAuthSchemeToken(s, i); ok {
			spans = append(spans, textSpan{start: i, end: end})
			i = end
			continue
		}

		// 2. JWT: eyJ<b64url>.<b64url>.<b64url>
		if end, ok := matchJWT(s, i); ok {
			spans = append(spans, textSpan{start: i, end: end})
			i = end
			continue
		}

		// 3. Prefixed API keys/tokens (sk_..., sk-..., rk_..., whsec_..., ghp_..., AKIA..., etc.)
		if end, ok := matchPrefixedToken(s, i); ok {
			spans = append(spans, textSpan{start: i, end: end})
			i = end
			continue
		}

		i++
	}
	return spans
}

func matchAuthSchemeToken(s string, i int) (int, bool) {
	var schemeLen int
	switch {
	case hasFoldPrefix(s[i:], "bearer"):
		schemeLen = 6
	case hasFoldPrefix(s[i:], "basic"):
		schemeLen = 5
	default:
		return 0, false
	}
	j := i + schemeLen
	if j >= len(s) || (s[j] != ' ' && s[j] != '\t') {
		return 0, false
	}
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	tokStart := j
	if strings.HasPrefix(s[tokStart:], redactedPlaceholder) {
		return 0, false
	}
	for j < len(s) && isBearerTokenChar(s[j]) {
		j++
	}
	if j == tokStart {
		return 0, false
	}
	return j, true
}

func matchJWT(s string, i int) (int, bool) {
	if !strings.HasPrefix(s[i:], "eyJ") {
		return 0, false
	}
	j := i + 3
	for j < len(s) && isBase64URLChar(s[j]) {
		j++
	}
	if j >= len(s) || s[j] != '.' {
		return 0, false
	}
	j++
	seg2Start := j
	for j < len(s) && isBase64URLChar(s[j]) {
		j++
	}
	if j == seg2Start || j >= len(s) || s[j] != '.' {
		return 0, false
	}
	j++
	seg3Start := j
	for j < len(s) && isBase64URLChar(s[j]) {
		j++
	}
	if j == seg3Start {
		return 0, false
	}
	return j, true
}

func matchPrefixedToken(s string, i int) (int, bool) {
	rem := s[i:]
	for _, pref := range tokenPrefixes {
		if !strings.HasPrefix(rem, pref) {
			continue
		}
		bodyStart := i + len(pref)
		j := bodyStart
		for j < len(s) && isTokenBodyChar(s[j]) {
			j++
		}
		if j-bodyStart >= 6 {
			return j, true
		}
	}
	return 0, false
}

func findEmailSpans(s string) []textSpan {
	if strings.IndexByte(s, '@') < 0 {
		return nil
	}
	var spans []textSpan
	last := 0
	searchFrom := 0
	for searchFrom < len(s) {
		relAt := strings.IndexByte(s[searchFrom:], '@')
		if relAt < 0 {
			break
		}
		at := searchFrom + relAt

		// Scan backwards for local part within [last, at), supporting Unicode,
		// apostrophes, and trailing '.'/'-' before '@'.
		localStart := at
		for localStart > last {
			r, sz := utf8.DecodeLastRuneInString(s[last:localStart])
			if !isEmailLocalRune(r) {
				break
			}
			localStart -= sz
		}
		for localStart < at {
			r, sz := utf8.DecodeRuneInString(s[localStart:at])
			if isEmailLocalStartRune(r) {
				break
			}
			localStart += sz
		}
		if localStart == at {
			searchFrom = at + 1
			continue
		}

		// Scan forwards for domain labels separated by '.'.
		domainEnd, ok := matchEmailDomain(s, at+1)
		if !ok {
			searchFrom = at + 1
			continue
		}

		spans = append(spans, textSpan{start: localStart, end: domainEnd})
		last = domainEnd
		searchFrom = domainEnd
	}
	return spans
}

func matchEmailDomain(s string, start int) (int, bool) {
	j := start
	labels := 0
	lastLabelStart := 0
	lastLabelEnd := 0

	for {
		if j >= len(s) {
			break
		}
		firstR, _ := utf8.DecodeRuneInString(s[j:])
		if !isEmailDomainStartRune(firstR) {
			break
		}
		lblStart := j
		for j < len(s) {
			r, sz := utf8.DecodeRuneInString(s[j:])
			if !isEmailDomainRune(r) {
				break
			}
			j += sz
		}
		lblEnd := j
		trimmedDash := false
		for lblEnd > lblStart && s[lblEnd-1] == '-' {
			lblEnd--
			trimmedDash = true
		}
		if lblEnd == lblStart {
			break
		}
		labels++
		lastLabelStart = lblStart
		lastLabelEnd = lblEnd

		if trimmedDash {
			// Stop before trailing '-' (e.g. "ada@example.com-").
			break
		}
		if j < len(s) && s[j] == '.' && j+1 < len(s) {
			nextR, _ := utf8.DecodeRuneInString(s[j+1:])
			if isEmailDomainStartRune(nextR) {
				j++
				continue
			}
		}
		break
	}

	if labels < 2 {
		return 0, false
	}
	tld := s[lastLabelStart:lastLabelEnd]
	if isValidEmailTLD(tld) {
		return lastLabelEnd, true
	}
	// Handle trailing "-suffix" glued to TLD (e.g. "ada@example.com-extra").
	if dash := strings.IndexByte(tld, '-'); dash >= 2 && !hasFoldPrefix(tld, "xn--") {
		prefix := tld[:dash]
		if isValidEmailTLD(prefix) {
			return lastLabelStart + dash, true
		}
	}
	return 0, false
}

func isValidEmailTLD(tld string) bool {
	if len(tld) < 2 {
		return false
	}
	if hasFoldPrefix(tld, "xn--") && len(tld) >= 6 {
		for i := 4; i < len(tld); i++ {
			if !isAlphaNum(tld[i]) && tld[i] != '-' {
				return false
			}
		}
		return tld[len(tld)-1] != '-'
	}
	runeCount := 0
	for i := 0; i < len(tld); {
		r, sz := utf8.DecodeRuneInString(tld[i:])
		if r < utf8.RuneSelf {
			if !isASCIIAlpha(byte(r)) {
				return false
			}
		} else if isUnicodeDelimiterRune(r) {
			return false
		}
		runeCount++
		i += sz
	}
	return runeCount >= 2
}

type digitGroup struct {
	start int
	end   int
}

func findCardNumberSpans(s string) []textSpan {
	var spans []textSpan
	for i := 0; i < len(s); {
		if !isDigit(s[i]) {
			i++
			continue
		}
		// Allow '_' as a left boundary (e.g. "cc_4111111111111111"), while
		// blocking alphanumerics like "v1234567890123456" or hex prefixes.
		if i > 0 && isAlphaNum(s[i-1]) {
			for i < len(s) && isDigit(s[i]) {
				i++
			}
			continue
		}

		var groups []digitGroup
		j := i
		for j < len(s) && isDigit(s[j]) {
			gStart := j
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			groups = append(groups, digitGroup{start: gStart, end: j})
			if j+1 < len(s) && (s[j] == ' ' || s[j] == '-' || s[j] == '.') && isDigit(s[j+1]) {
				j++
				continue
			}
			break
		}

		// Drop the final group if it runs directly into alphanumeric characters
		// (e.g. hex hash "0123456789abcdef" or "2027abc").
		if j < len(s) && isAlphaNum(s[j]) && len(groups) > 0 {
			groups = groups[:len(groups)-1]
		}
		if len(groups) == 0 {
			i = j
			continue
		}

		totalDigits := 0
		for _, g := range groups {
			totalDigits += g.end - g.start
		}

		if totalDigits >= 13 && totalDigits <= 19 {
			spans = append(spans, textSpan{
				start: groups[0].start,
				end:   groups[len(groups)-1].end,
			})
		} else if totalDigits > 19 && len(groups) > 1 {
			// Sliding 13-19 digit Luhn-valid window across separated digit groups
			// so adjacent numbers (e.g. "4111111111111111 2027") never mask a card.
			var digitsBuf [24]byte
			for gStart := 0; gStart < len(groups); {
				matchedEnd := -1
				digitCount := 0
				for gEnd := gStart; gEnd < len(groups); gEnd++ {
					gLen := groups[gEnd].end - groups[gEnd].start
					if digitCount+gLen > 19 {
						break
					}
					copy(digitsBuf[digitCount:], s[groups[gEnd].start:groups[gEnd].end])
					digitCount += gLen
					if digitCount >= 13 && luhnValid(digitsBuf[:digitCount]) {
						matchedEnd = gEnd
					}
				}
				if matchedEnd >= 0 {
					spans = append(spans, textSpan{
						start: groups[gStart].start,
						end:   groups[matchedEnd].end,
					})
					gStart = matchedEnd + 1
				} else {
					gStart++
				}
			}
		}

		i = j
	}
	return spans
}

func luhnValid(digits []byte) bool {
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}
	sum := 0
	alt := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if d < 0 || d > 9 {
			return false
		}
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	return sum%10 == 0
}

func atWordBoundary(s string, i int) bool {
	return i == 0 || !isIdentChar(s[i-1])
}

func hasFoldPrefix(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isAlphaNum(c byte) bool {
	return isASCIIAlpha(c) || isDigit(c)
}

func isIdentChar(c byte) bool {
	return isAlphaNum(c) || c == '_'
}

func isBase64URLChar(c byte) bool {
	return isAlphaNum(c) || c == '-' || c == '_'
}

func isTokenBodyChar(c byte) bool {
	return isAlphaNum(c) || c == '_' || c == '-'
}

func isUnicodeDelimiterRune(r rune) bool {
	if r == utf8.RuneError || r == 0x00A0 || r == 0xFEFF {
		return true
	}
	if (r >= 0x2000 && r <= 0x206F) || (r >= 0x3000 && r <= 0x303F) {
		return true
	}
	if (r >= 0xFF00 && r <= 0xFF0F) || (r >= 0xFF1A && r <= 0xFF20) || (r >= 0xFF3B && r <= 0xFF40) || (r >= 0xFF5B && r <= 0xFF65) {
		return true
	}
	return false
}

func isEmailLocalRune(r rune) bool {
	if r < utf8.RuneSelf {
		c := byte(r)
		return isAlphaNum(c) || c == '.' || c == '_' || c == '%' || c == '+' || c == '-' || c == '\''
	}
	return !isUnicodeDelimiterRune(r)
}

func isEmailLocalStartRune(r rune) bool {
	if r < utf8.RuneSelf {
		c := byte(r)
		return isAlphaNum(c) || c == '_'
	}
	return !isUnicodeDelimiterRune(r)
}

func isEmailDomainStartRune(r rune) bool {
	if r < utf8.RuneSelf {
		return isAlphaNum(byte(r))
	}
	return !isUnicodeDelimiterRune(r)
}

func isEmailDomainRune(r rune) bool {
	if r < utf8.RuneSelf {
		c := byte(r)
		return isAlphaNum(c) || c == '-'
	}
	return !isUnicodeDelimiterRune(r)
}

func isBearerTokenChar(c byte) bool {
	if c <= 0x20 || c >= 0x7f {
		return false
	}
	switch c {
	case '"', '\'', ',', ';', ')', ']', '}', '<', '>', '&', '#':
		return false
	default:
		return true
	}
}
