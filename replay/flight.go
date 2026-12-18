package replay

import (
	"context"
	"strings"
	"sync"
	"time"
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
			`[data-fw-redact]`,
			`data-fw-redact`,
			`#password`,
			`#token`,
			`#secret`,
			`password`,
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
	if p.RedactTokens {
		out = scrubTokens(out)
	}
	if p.RedactEmails {
		out = scrubEmails(out)
	}
	if p.RedactCardNumbers {
		out = scrubCardNumbers(out)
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
			if v != "" && matchesRedactSelector(k, fr.policy.RedactSelectors) {
				cp.Meta[k] = redactedPlaceholder
			} else {
				cp.Meta[k] = redactField(k, v, fr.policy)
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

var tokenPrefixes = []string{
	"sk_",
	"ghp_",
	"gho_",
	"ghu_",
	"ghs_",
	"ghr_",
	"github_pat_",
	"xoxb-",
	"xoxp-",
}

func scrubTokens(s string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		if !atWordBoundary(s, i) {
			i++
			continue
		}

		// 1. Bearer <token>
		if end, ok := matchBearerToken(s, i); ok {
			if b.Len() == 0 {
				b.Grow(len(s))
			}
			b.WriteString(s[last:i])
			b.WriteString(redactedPlaceholder)
			last = end
			i = end
			continue
		}

		// 2. JWT: eyJ<b64url>.<b64url>.<b64url>
		if end, ok := matchJWT(s, i); ok {
			if b.Len() == 0 {
				b.Grow(len(s))
			}
			b.WriteString(s[last:i])
			b.WriteString(redactedPlaceholder)
			last = end
			i = end
			continue
		}

		// 3. Prefixed API keys/tokens (sk_..., ghp_..., etc.)
		if end, ok := matchPrefixedToken(s, i); ok {
			if b.Len() == 0 {
				b.Grow(len(s))
			}
			b.WriteString(s[last:i])
			b.WriteString(redactedPlaceholder)
			last = end
			i = end
			continue
		}

		i++
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func matchBearerToken(s string, i int) (int, bool) {
	if !hasFoldPrefix(s[i:], "bearer") {
		return 0, false
	}
	j := i + 6
	if j >= len(s) || (s[j] != ' ' && s[j] != '\t') {
		return 0, false
	}
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	tokStart := j
	for j < len(s) && isBearerTokenChar(s[j]) {
		j++
	}
	if j == tokStart {
		return 0, false
	}
	if s[tokStart:j] == redactedPlaceholder {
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

func scrubEmails(s string) string {
	if strings.IndexByte(s, '@') < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	searchFrom := 0
	for searchFrom < len(s) {
		relAt := strings.IndexByte(s[searchFrom:], '@')
		if relAt < 0 {
			break
		}
		at := searchFrom + relAt

		// Scan backwards for local part within [last, at).
		localStart := at
		for localStart > last && isEmailLocalChar(s[localStart-1]) {
			localStart--
		}
		for localStart < at && !isAlphaNum(s[localStart]) {
			localStart++
		}
		if localStart == at || s[at-1] == '.' {
			searchFrom = at + 1
			continue
		}

		// Scan forwards for domain labels separated by '.'.
		domainEnd, ok := matchEmailDomain(s, at+1)
		if !ok {
			searchFrom = at + 1
			continue
		}

		if b.Len() == 0 {
			b.Grow(len(s))
		}
		b.WriteString(s[last:localStart])
		b.WriteString(redactedPlaceholder)
		last = domainEnd
		searchFrom = domainEnd
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func matchEmailDomain(s string, start int) (int, bool) {
	j := start
	labels := 0
	lastLabelStart := 0
	lastLabelEnd := 0

	for {
		if j >= len(s) || !isAlphaNum(s[j]) {
			break
		}
		lblStart := j
		for j < len(s) && (isAlphaNum(s[j]) || s[j] == '-') {
			j++
		}
		// Labels must not end with '-'.
		if s[j-1] == '-' {
			return 0, false
		}
		labels++
		lastLabelStart = lblStart
		lastLabelEnd = j

		if j+1 < len(s) && s[j] == '.' && isAlphaNum(s[j+1]) {
			j++
			continue
		}
		break
	}

	if labels < 2 {
		return 0, false
	}
	tld := s[lastLabelStart:lastLabelEnd]
	if len(tld) < 2 {
		return 0, false
	}
	for k := 0; k < len(tld); k++ {
		if !isASCIIAlpha(tld[k]) {
			return 0, false
		}
	}
	return lastLabelEnd, true
}

func scrubCardNumbers(s string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		if !isDigit(s[i]) {
			i++
			continue
		}
		if i > 0 && isIdentChar(s[i-1]) {
			i++
			continue
		}
		j := i
		digits := 0
		for j < len(s) {
			if isDigit(s[j]) {
				digits++
				j++
				continue
			}
			if (s[j] == ' ' || s[j] == '-') && j+1 < len(s) && isDigit(s[j+1]) {
				j++
				continue
			}
			break
		}
		trailingOK := j == len(s) || !isIdentChar(s[j])
		if trailingOK && digits >= 13 && digits <= 19 {
			if b.Len() == 0 {
				b.Grow(len(s))
			}
			b.WriteString(s[last:i])
			b.WriteString(redactedPlaceholder)
			last = j
			i = j
			continue
		}
		i = j
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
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

func isEmailLocalChar(c byte) bool {
	return isAlphaNum(c) || c == '.' || c == '_' || c == '%' || c == '+' || c == '-'
}

func isBearerTokenChar(c byte) bool {
	if c <= 0x20 || c >= 0x7f {
		return false
	}
	switch c {
	case '"', '\'', ',', ';', ')', ']', '}', '<', '>':
		return false
	default:
		return true
	}
}
