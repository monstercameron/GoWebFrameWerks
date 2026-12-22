package replay

import (
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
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
			// Only a high surrogate followed by a low one forms a pair. Any other
			// \u escape after a lone high surrogate must stay in the input.
			if r1 >= 0xD800 && r1 <= 0xDBFF && i+6 <= len(raw) && raw[i] == '\\' && raw[i+1] == 'u' {
				if r2, ok2 := parseHex4(raw[i+2:]); ok2 && r2 >= 0xDC00 && r2 <= 0xDFFF {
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
