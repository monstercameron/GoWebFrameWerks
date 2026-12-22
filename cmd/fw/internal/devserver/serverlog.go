package devserver

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
)

// serverLogCap bounds the ring of app-server output lines kept for agents and
// for startup failure reports. Older lines are dropped first.
const serverLogCap = 500

// maxServerLogLine caps one output line. A longer line is cut and marked, so a
// runaway print cannot grow memory without bound or stall the reader.
const maxServerLogLine = 16 << 10

// ServerLogLine is one line the app server wrote to stdout or stderr.
type ServerLogLine struct {
	Seq    uint64 `json:"seq"`
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

// serverLog keeps the most recent app-server output and echoes each line to
// the fw dev log with a [server] prefix. The ring is redacted before storage
// and before printing, so tokens printed by the app do not reach the log or
// MCP clients.
type serverLog struct {
	mu    sync.Mutex
	out   io.Writer
	seq   uint64
	lines []ServerLogLine
}

func newServerLog(out io.Writer) *serverLog {
	return &serverLog{out: out}
}

// Mark returns the sequence number of the last stored line. Pass it to Since
// to get only the lines written after the mark.
func (l *serverLog) Mark() uint64 {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seq
}

// Since returns the stored lines with a sequence number after mark, oldest
// first. It keeps at most the last max lines.
func (l *serverLog) Since(mark uint64, max int) []ServerLogLine {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []ServerLogLine
	for _, ln := range l.lines {
		if ln.Seq > mark {
			out = append(out, ln)
		}
	}
	if max > 0 && len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}

// Lines returns the last n stored lines, oldest first. n <= 0 returns all.
func (l *serverLog) Lines(n int) []ServerLogLine {
	return l.Since(0, n)
}

func (l *serverLog) add(stream, text string) {
	text = redactServerLine(text)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	l.lines = append(l.lines, ServerLogLine{Seq: l.seq, Stream: stream, Text: text})
	if over := len(l.lines) - serverLogCap; over > 0 {
		l.lines = append(l.lines[:0:0], l.lines[over:]...)
	}
	if l.out != nil {
		_, _ = fmt.Fprintf(l.out, "[server] %s\n", text)
	}
}

// writer returns an io.Writer for one output stream of the app server. It
// splits the bytes into lines, so a partial line from a Write never reaches
// the log, and emits a line only when its newline arrives. Close flushes a
// final unterminated line.
func (l *serverLog) writer(stream string) *lineWriter {
	return &lineWriter{stream: stream, sink: l.add}
}

// lineWriter assembles complete lines from a child's output pipe. Write never
// blocks on a line that is still open; it only buffers up to maxServerLogLine.
type lineWriter struct {
	mu        sync.Mutex
	stream    string
	sink      func(stream, text string)
	buf       []byte
	truncated bool
}

// Write buffers p and emits every complete line in it.
func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			w.appendPart(p)
			break
		}
		w.appendPart(p[:i])
		w.flushLocked()
		p = p[i+1:]
	}
	return n, nil
}

// Close emits a final line that had no newline.
func (w *lineWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 || w.truncated {
		w.flushLocked()
	}
	return nil
}

func (w *lineWriter) appendPart(p []byte) {
	room := maxServerLogLine - len(w.buf)
	if room <= 0 {
		w.truncated = true
		return
	}
	if len(p) > room {
		p = p[:room]
		w.truncated = true
	}
	w.buf = append(w.buf, p...)
}

func (w *lineWriter) flushLocked() {
	text := strings.TrimSuffix(string(w.buf), "\r")
	if w.truncated {
		text += " [truncated]"
	}
	w.buf = w.buf[:0]
	w.truncated = false
	w.sink(w.stream, text)
}

// redactKeys are the names whose value is replaced when they appear in a line
// as "name=value", "name: value" or "name": "value". Matching ignores case.
var redactKeys = []string{
	"authorization", "cookie", "set-cookie", "password", "passwd", "secret",
	"token", "api_key", "apikey", "api-key", "session",
}

// redactServerLine hides the value after a sensitive name and any bearer
// credential. It works on bytes, so a malformed line is passed through as is.
func redactServerLine(s string) string {
	lower := strings.ToLower(s)
	var b strings.Builder
	i := 0
	for i < len(s) {
		hit, keyEnd := matchRedactKey(lower, i)
		if !hit {
			b.WriteByte(s[i])
			i++
			continue
		}
		// Skip separators and quotes after the key, then the value.
		j := keyEnd
		for j < len(s) && (s[j] == '"' || s[j] == '\'' || s[j] == ' ' || s[j] == '=' || s[j] == ':') {
			j++
		}
		if j == keyEnd {
			b.WriteByte(s[i])
			i++
			continue
		}
		b.WriteString(s[i:j])
		k := j
		for k < len(s) && !strings.ContainsRune(" \t,;\"'&", rune(s[k])) {
			k++
		}
		// An Authorization value is a scheme and a credential: hide both.
		if scheme := strings.ToLower(s[j:k]); scheme == "bearer" || scheme == "basic" {
			k2 := k
			for k2 < len(s) && s[k2] == ' ' {
				k2++
			}
			for k2 < len(s) && !strings.ContainsRune(" \t,;\"'&", rune(s[k2])) {
				k2++
			}
			if k2 > k {
				k = k2
			}
		}
		if k > j {
			b.WriteString("[redacted]")
		}
		i = k
	}
	out := b.String()
	return redactBearer(out)
}

// matchRedactKey reports whether a redact key starts at lower[i] and must be
// a whole word, so "tokenizer" does not match "token". It returns the index
// just past the key.
func matchRedactKey(lower string, i int) (bool, int) {
	if i > 0 && isWordByte(lower[i-1]) {
		return false, 0
	}
	for _, k := range redactKeys {
		if strings.HasPrefix(lower[i:], k) {
			end := i + len(k)
			if end < len(lower) && isWordByte(lower[end]) {
				continue
			}
			return true, end
		}
	}
	return false, 0
}

func isWordByte(c byte) bool {
	return c == '_' || c == '-' || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

// redactBearer replaces the credential in "Bearer <value>".
func redactBearer(s string) string {
	const marker = "bearer "
	lower := strings.ToLower(s)
	idx := strings.Index(lower, marker)
	if idx < 0 {
		return s
	}
	start := idx + len(marker)
	end := start
	for end < len(s) && !strings.ContainsRune(" \t,;\"'", rune(s[end])) {
		end++
	}
	if end == start {
		return s
	}
	return s[:start] + "[redacted]" + s[end:]
}
