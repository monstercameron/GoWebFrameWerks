package replay

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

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
