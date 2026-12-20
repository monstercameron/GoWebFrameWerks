package validate

import (
	"strconv"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// PatternMatcher matches a string against a compiled pattern.
// *regexp.Regexp satisfies this interface directly without validate importing
// regexp, preserving GOOS=js GOARCH=wasm dependency purity.
type PatternMatcher interface {
	MatchString(s string) bool
}

// Pattern validates non-empty strings against m (such as *regexp.Regexp or a
// pattern compiled by CompilePattern). Pair with Required to disallow empty
// strings.
func Pattern(m PatternMatcher, msg string) FieldRule[string] {
	return func(v string) string {
		if v == "" || m == nil {
			return ""
		}
		if !m.MatchString(v) {
			return msg
		}
		return ""
	}
}

// PatternString compiles expr using validate's zero-dependency pattern engine
// (compatible with GOOS=js GOARCH=wasm) and returns a FieldRule[string] that
// rejects non-empty strings not matching expr. If expr is syntactically invalid,
// non-empty values fail with msg. Pair with Required to disallow empty strings.
func PatternString(expr, msg string) FieldRule[string] {
	compiled, err := CompilePattern(expr)
	if err != nil {
		return func(v string) string {
			if v == "" {
				return ""
			}
			return msg
		}
	}
	return Pattern(compiled, msg)
}

type instOp uint8

const (
	opLiteral instOp = iota
	opAny
	opClass
	opStart
	opEnd
	opJump
	opSplit
	opMatch
)

type runeRange struct {
	lo rune
	hi rune
}

type charClass struct {
	negated   bool
	ranges    []runeRange
	shorthand []byte // 'd', 'D', 'w', 'W', 's', 'S'
}

func (cc *charClass) match(r rune) bool {
	matched := false
	for _, rr := range cc.ranges {
		if r >= rr.lo && r <= rr.hi {
			matched = true
			break
		}
	}
	if !matched {
		for _, sh := range cc.shorthand {
			if matchShorthand(sh, r) {
				matched = true
				break
			}
		}
	}
	if cc.negated {
		return !matched
	}
	return matched
}

func matchShorthand(sh byte, r rune) bool {
	switch sh {
	case 'd':
		return r >= '0' && r <= '9'
	case 'D':
		return !(r >= '0' && r <= '9')
	case 'w':
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
	case 'W':
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_')
	case 's':
		return isJSSpace(r)
	case 'S':
		return !isJSSpace(r)
	default:
		return false
	}
}

type inst struct {
	op   instOp
	r    rune
	cc   *charClass
	out1 int
	out2 int
}

type compiledPattern struct {
	prog []inst
}

const maxRepeatCount = 1000

// maxPatternInsts bounds the compiled NFA program length. Counted repeats
// are unrolled, so nested quantifiers such as (((a{1000}){1000}){1000}) would
// otherwise multiply into billions of instructions; CompilePattern rejects
// such patterns with errcode.ValidatePattern instead of exhausting memory.
const maxPatternInsts = 1 << 16

// maxPatternDepth bounds group nesting so the recursive-descent parser cannot
// overflow the goroutine stack on adversarial input such as "((((...".
// CompilePattern rejects deeper patterns with errcode.ValidatePattern.
const maxPatternDepth = 100

// CompilePattern compiles a regular expression subset into a PatternMatcher
// without importing regexp. It supports literals, '.', '^', '$', character
// classes ([abc], [a-z], [^...]), shorthand classes (\d, \D, \w, \W, \s, \S),
// escapes, quantifiers (*, +, ?, {n}, {n,}, {n,m}), grouping ((...), (?:...)),
// and alternation (|), running in linear O(N*M) time via Thompson NFA.
//
// Escapes are limited to \t \n \r \f \v, escaped ASCII punctuation, and the
// shorthand classes. Any other escape (for example \b, \A, \z, \x41, \p{L},
// \1) and POSIX classes such as [[:alpha:]] return errcode.ValidatePattern
// instead of being matched as literal characters.
func CompilePattern(expr string) (PatternMatcher, error) {
	p := &patternParser{runes: []rune(expr)}
	frag, err := p.parseAlt()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.runes) {
		return nil, errcode.New(errcode.ValidatePattern, "validate: unexpected trailing token in pattern", nil)
	}
	prog := append(frag, inst{op: opMatch})
	return &compiledPattern{prog: prog}, nil
}

// MatchString reports whether s contains any match of the compiled pattern.
func (cp *compiledPattern) MatchString(s string) bool {
	if cp == nil || len(cp.prog) == 0 {
		return false
	}
	runes := []rune(s)
	n := len(runes)
	prog := cp.prog
	visited := make([]int, len(prog))
	gen := 0

	// addState threads dst through its return value instead of taking *[]int:
	// a pointer to the caller's slice header forced both headers to the heap
	// on Go 1.25 (two extra allocations per match).
	var addState func(dst []int, pc, pos, curGen int) []int
	addState = func(dst []int, pc, pos, curGen int) []int {
		if pc < 0 || pc >= len(prog) || visited[pc] == curGen {
			return dst
		}
		visited[pc] = curGen
		ins := prog[pc]
		switch ins.op {
		case opJump:
			return addState(dst, ins.out1, pos, curGen)
		case opSplit:
			dst = addState(dst, ins.out1, pos, curGen)
			return addState(dst, ins.out2, pos, curGen)
		case opStart:
			if pos == 0 {
				return addState(dst, pc+1, pos, curGen)
			}
		case opEnd:
			if pos == n {
				return addState(dst, pc+1, pos, curGen)
			}
		default:
			return append(dst, pc)
		}
		return dst
	}

	curr := make([]int, 0, 16)
	next := make([]int, 0, 16)

	for pos := 0; pos <= n; pos++ {
		gen++
		// Re-seed existing states into this generation so startPC does not duplicate them.
		for _, pc := range curr {
			visited[pc] = gen
		}
		curr = addState(curr, 0, pos, gen)

		for _, pc := range curr {
			if prog[pc].op == opMatch {
				return true
			}
		}
		if pos == n {
			break
		}

		r := runes[pos]
		next = next[:0]
		gen++
		for _, pc := range curr {
			ins := prog[pc]
			matched := false
			switch ins.op {
			case opLiteral:
				matched = (r == ins.r)
			case opAny:
				matched = (r != '\n')
			case opClass:
				matched = ins.cc.match(r)
			}
			if matched {
				next = addState(next, pc+1, pos+1, gen)
			}
		}
		curr, next = next, curr[:0]
	}
	return false
}

type patternParser struct {
	runes []rune
	pos   int
	depth int
}

// checkBudget rejects fragments whose projected instruction count exceeds
// maxPatternInsts.
func checkBudget(n int) error {
	if n > maxPatternInsts {
		return errcode.New(errcode.ValidatePattern, "validate: pattern exceeds maximum compiled size", nil)
	}
	return nil
}

func (p *patternParser) parseAlt() ([]inst, error) {
	left, err := p.parseConcat()
	if err != nil {
		return nil, err
	}
	for p.pos < len(p.runes) && p.runes[p.pos] == '|' {
		p.pos++
		right, err := p.parseConcat()
		if err != nil {
			return nil, err
		}
		left = buildAlt(left, right)
		if err := checkBudget(len(left)); err != nil {
			return nil, err
		}
	}
	return left, nil
}

func (p *patternParser) parseConcat() ([]inst, error) {
	var out []inst
	for p.pos < len(p.runes) {
		ch := p.runes[p.pos]
		if ch == '|' || ch == ')' {
			break
		}
		piece, err := p.parseQuant()
		if err != nil {
			return nil, err
		}
		out = appendFrag(out, piece)
		if err := checkBudget(len(out)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (p *patternParser) parseQuant() ([]inst, error) {
	atom, err := p.parseAtom()
	if err != nil {
		return nil, err
	}
	if p.pos >= len(p.runes) {
		return atom, nil
	}
	switch p.runes[p.pos] {
	case '*':
		p.pos++
		p.consumeLazy()
		return buildStar(atom), nil
	case '+':
		p.pos++
		p.consumeLazy()
		return buildPlus(atom), nil
	case '?':
		p.pos++
		p.consumeLazy()
		return buildQuest(atom), nil
	case '{':
		minN, maxN, ok, err := p.tryParseBraces()
		if err != nil {
			return nil, err
		}
		if ok {
			p.consumeLazy()
			reps := maxN
			if maxN < 0 {
				reps = minN + 1
			}
			// Why: check the projected size before unrolling so the allocation never happens.
			if err := checkBudget((len(atom) + 2) * (reps + 1)); err != nil {
				return nil, err
			}
			return buildRepeat(atom, minN, maxN), nil
		}
	}
	return atom, nil
}

func (p *patternParser) consumeLazy() {
	if p.pos < len(p.runes) && p.runes[p.pos] == '?' {
		p.pos++
	}
}

func (p *patternParser) tryParseBraces() (minN, maxN int, ok bool, err error) {
	save := p.pos
	p.pos++ // skip '{'
	startDigits := p.pos
	for p.pos < len(p.runes) && p.runes[p.pos] >= '0' && p.runes[p.pos] <= '9' {
		p.pos++
	}
	if p.pos == startDigits {
		p.pos = save
		return 0, 0, false, nil
	}
	lo, convErr := strconv.Atoi(string(p.runes[startDigits:p.pos]))
	if convErr != nil || lo > maxRepeatCount {
		return 0, 0, false, errcode.New(errcode.ValidatePattern, "validate: invalid repeat count in pattern", convErr)
	}
	if p.pos < len(p.runes) && p.runes[p.pos] == '}' {
		p.pos++
		return lo, lo, true, nil
	}
	if p.pos >= len(p.runes) || p.runes[p.pos] != ',' {
		p.pos = save
		return 0, 0, false, nil
	}
	p.pos++ // skip ','
	if p.pos < len(p.runes) && p.runes[p.pos] == '}' {
		p.pos++
		return lo, -1, true, nil
	}
	hiStart := p.pos
	for p.pos < len(p.runes) && p.runes[p.pos] >= '0' && p.runes[p.pos] <= '9' {
		p.pos++
	}
	if p.pos == hiStart || p.pos >= len(p.runes) || p.runes[p.pos] != '}' {
		p.pos = save
		return 0, 0, false, nil
	}
	hi, convErr := strconv.Atoi(string(p.runes[hiStart:p.pos]))
	if convErr != nil || hi < lo || hi > maxRepeatCount {
		return 0, 0, false, errcode.New(errcode.ValidatePattern, "validate: invalid repeat bounds in pattern", convErr)
	}
	p.pos++ // skip '}'
	return lo, hi, true, nil
}

func (p *patternParser) parseAtom() ([]inst, error) {
	if p.pos >= len(p.runes) {
		return nil, errcode.New(errcode.ValidatePattern, "validate: unexpected end of pattern", nil)
	}
	ch := p.runes[p.pos]
	switch ch {
	case '*', '+', '?':
		return nil, errcode.New(errcode.ValidatePattern, "validate: missing argument to repetition operator", nil)
	case '^':
		p.pos++
		return []inst{{op: opStart}}, nil
	case '$':
		p.pos++
		return []inst{{op: opEnd}}, nil
	case '.':
		p.pos++
		return []inst{{op: opAny}}, nil
	case '(':
		p.pos++
		if p.pos+1 < len(p.runes) && p.runes[p.pos] == '?' && p.runes[p.pos+1] == ':' {
			p.pos += 2
		}
		if p.depth >= maxPatternDepth {
			return nil, errcode.New(errcode.ValidatePattern, "validate: pattern groups nested too deeply", nil)
		}
		p.depth++
		inner, err := p.parseAlt()
		p.depth--
		if err != nil {
			return nil, err
		}
		if p.pos >= len(p.runes) || p.runes[p.pos] != ')' {
			return nil, errcode.New(errcode.ValidatePattern, "validate: missing closing ')' in pattern", nil)
		}
		p.pos++
		return inner, nil
	case '[':
		return p.parseClass()
	case '\\':
		return p.parseEscape()
	default:
		p.pos++
		return []inst{{op: opLiteral, r: ch}}, nil
	}
}

func (p *patternParser) parseEscape() ([]inst, error) {
	p.pos++ // skip '\'
	if p.pos >= len(p.runes) {
		return nil, errcode.New(errcode.ValidatePattern, "validate: trailing backslash in pattern", nil)
	}
	ch := p.runes[p.pos]
	p.pos++
	switch ch {
	case 'd', 'D', 'w', 'W', 's', 'S':
		return []inst{{op: opClass, cc: &charClass{shorthand: []byte{byte(ch)}}}}, nil
	}
	lit, ok := simpleEscape(ch)
	if !ok {
		return nil, errcode.New(errcode.ValidatePattern, "validate: unsupported escape sequence in pattern", nil)
	}
	return []inst{{op: opLiteral, r: lit}}, nil
}

// simpleEscape maps the character after a backslash, outside or inside a
// character class, to the rune it matches. It accepts the control escapes and
// escaped ASCII punctuation, as Go regexp does. Any other letter, digit or
// non-ASCII character is unsupported syntax (for example \b, \x41, \p{L}, \1),
// and is rejected rather than silently treated as a literal.
func simpleEscape(ch rune) (rune, bool) {
	switch ch {
	case 't':
		return '\t', true
	case 'n':
		return '\n', true
	case 'r':
		return '\r', true
	case 'f':
		return '\f', true
	case 'v':
		return '\v', true
	}
	if ch < utf8.RuneSelf && !isASCIIAlnum(ch) {
		return ch, true
	}
	return 0, false
}

func isASCIIAlnum(ch rune) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
}

func (p *patternParser) parseClass() ([]inst, error) {
	p.pos++ // skip '['
	cc := &charClass{}
	if p.pos < len(p.runes) && p.runes[p.pos] == '^' {
		cc.negated = true
		p.pos++
	}
	first := true
	for p.pos < len(p.runes) {
		ch := p.runes[p.pos]
		if ch == ']' && !first {
			p.pos++
			return []inst{{op: opClass, cc: cc}}, nil
		}
		first = false
		if ch == '[' && p.pos+1 < len(p.runes) && p.runes[p.pos+1] == ':' {
			return nil, errcode.New(errcode.ValidatePattern, "validate: POSIX character classes are unsupported in pattern", nil)
		}

		lo, sh, err := p.parseClassAtom()
		if err != nil {
			return nil, err
		}
		if sh != 0 {
			cc.shorthand = append(cc.shorthand, sh)
			continue
		}
		if p.pos+1 < len(p.runes) && p.runes[p.pos] == '-' && p.runes[p.pos+1] != ']' {
			p.pos++ // skip '-'
			hi, hiSh, err := p.parseClassAtom()
			if err != nil {
				return nil, err
			}
			if hiSh != 0 {
				return nil, errcode.New(errcode.ValidatePattern, "validate: invalid character class range", nil)
			}
			if hi < lo {
				return nil, errcode.New(errcode.ValidatePattern, "validate: invalid character class range", nil)
			}
			cc.ranges = append(cc.ranges, runeRange{lo: lo, hi: hi})
		} else {
			cc.ranges = append(cc.ranges, runeRange{lo: lo, hi: lo})
		}
	}
	return nil, errcode.New(errcode.ValidatePattern, "validate: missing closing ']' in character class", nil)
}

func (p *patternParser) parseClassAtom() (rune, byte, error) {
	if p.pos >= len(p.runes) {
		return 0, 0, errcode.New(errcode.ValidatePattern, "validate: unexpected end of character class", nil)
	}
	ch := p.runes[p.pos]
	p.pos++
	if ch != '\\' {
		return ch, 0, nil
	}
	if p.pos >= len(p.runes) {
		return 0, 0, errcode.New(errcode.ValidatePattern, "validate: trailing backslash in character class", nil)
	}
	esc := p.runes[p.pos]
	p.pos++
	switch esc {
	case 'd', 'D', 'w', 'W', 's', 'S':
		return 0, byte(esc), nil
	}
	lit, ok := simpleEscape(esc)
	if !ok {
		return 0, 0, errcode.New(errcode.ValidatePattern, "validate: unsupported escape sequence in character class", nil)
	}
	return lit, 0, nil
}

func shiftFrag(frag []inst, offset int) []inst {
	cp := make([]inst, len(frag))
	for i, ins := range frag {
		if ins.op == opJump || ins.op == opSplit {
			ins.out1 += offset
		}
		if ins.op == opSplit {
			ins.out2 += offset
		}
		cp[i] = ins
	}
	return cp
}

func appendFrag(a, b []inst) []inst {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	off := len(a)
	return append(a, shiftFrag(b, off)...)
}

func buildAlt(a, b []inst) []inst {
	// 0: Split(1, 1+len(a)+1)
	// 1..len(a): shifted a
	// len(a)+1: Jump(len(a)+len(b)+2)
	// len(a)+2..: shifted b
	out := make([]inst, 0, len(a)+len(b)+2)
	out = append(out, inst{op: opSplit, out1: 1, out2: len(a) + 2})
	out = append(out, shiftFrag(a, 1)...)
	out = append(out, inst{op: opJump, out1: len(a) + len(b) + 2})
	out = append(out, shiftFrag(b, len(a)+2)...)
	return out
}

func buildQuest(a []inst) []inst {
	// 0: Split(1, len(a)+1)
	// 1..len(a): shifted a
	out := make([]inst, 0, len(a)+1)
	out = append(out, inst{op: opSplit, out1: 1, out2: len(a) + 1})
	out = append(out, shiftFrag(a, 1)...)
	return out
}

func buildStar(a []inst) []inst {
	// 0: Split(1, len(a)+2)
	// 1..len(a): shifted a
	// len(a)+1: Jump(0)
	out := make([]inst, 0, len(a)+2)
	out = append(out, inst{op: opSplit, out1: 1, out2: len(a) + 2})
	out = append(out, shiftFrag(a, 1)...)
	out = append(out, inst{op: opJump, out1: 0})
	return out
}

func buildPlus(a []inst) []inst {
	// 0..len(a)-1: a
	// len(a): Split(0, len(a)+1)
	out := make([]inst, 0, len(a)+1)
	out = append(out, a...)
	out = append(out, inst{op: opSplit, out1: 0, out2: len(a) + 1})
	return out
}

func buildRepeat(a []inst, minN, maxN int) []inst {
	var out []inst
	for i := 0; i < minN; i++ {
		out = appendFrag(out, shiftFrag(a, 0))
	}
	if maxN < 0 {
		out = appendFrag(out, buildStar(a))
		return out
	}
	for i := minN; i < maxN; i++ {
		out = appendFrag(out, buildQuest(a))
	}
	return out
}

// isJSSpace reports whether r is in the set JavaScript's \s matches, which is
// also the set browsers use for the HTML pattern attribute. It is not
// unicode.IsSpace: that includes U+0085 and omits U+FEFF.
func isJSSpace(r rune) bool {
	switch {
	case r >= 0x09 && r <= 0x0d, r == ' ', r == 0xa0, r == 0x1680,
		r >= 0x2000 && r <= 0x200a, r == 0x2028, r == 0x2029,
		r == 0x202f, r == 0x205f, r == 0x3000, r == 0xfeff:
		return true
	}
	return false
}
