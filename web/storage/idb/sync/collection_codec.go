package idbsync

import (
	"strconv"
)

func equalPeerStates(a, b []PeerState) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// encodeFields packs arbitrary strings into length-prefixed frames without
// reflection, fmt, or encoding/json.
func encodeFields(fields ...string) []byte {
	total := 0
	for _, f := range fields {
		total += len(f) + 8
	}
	buf := make([]byte, 0, total)
	for _, f := range fields {
		buf = strconv.AppendInt(buf, int64(len(f)), 10)
		buf = append(buf, ':')
		buf = append(buf, f...)
	}
	return buf
}

// decodeFields unpacks length-prefixed frames encoded by encodeFields.
func decodeFields(data []byte) ([]string, bool) {
	if len(data) == 0 {
		return nil, false
	}
	var out []string
	pos := 0
	for pos < len(data) {
		colon := -1
		for i := pos; i < len(data); i++ {
			if data[i] == ':' {
				colon = i
				break
			}
		}
		if colon <= pos {
			return nil, false
		}
		n, err := strconv.Atoi(string(data[pos:colon]))
		if err != nil || n < 0 {
			return nil, false
		}
		start := colon + 1
		// Compare against remaining bytes before adding to start to prevent int overflow.
		if n > len(data)-start {
			return nil, false
		}
		end := start + n
		out = append(out, string(data[start:end]))
		pos = end
	}
	return out, true
}
