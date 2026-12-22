package devserver

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// serverStartCode marks a build-error diagnostic for an app server that was
// built but did not come up.
const serverStartCode = "FW-DEV-SERVER"

// EventPrinter writes dev server events to the terminal of fw dev. In JSON mode
// every event is one line of JSON on out and nothing else goes there. Otherwise
// only what needs the developer's attention is written, to errOut: failures, as
// fw build prints them, and the first good build after one.
type EventPrinter struct {
	out, errOut io.Writer
	jsonStream  bool

	mu     sync.Mutex
	failed bool
}

// NewEventPrinter returns a printer whose Print method serves as Options.OnEvent.
func NewEventPrinter(out, errOut io.Writer, jsonStream bool) *EventPrinter {
	return &EventPrinter{out: out, errOut: errOut, jsonStream: jsonStream}
}

// Print writes one event. It is safe for concurrent use.
func (p *EventPrinter) Print(ev Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.jsonStream {
		_ = json.NewEncoder(p.out).Encode(ev) // a closed stdout must not stop the server
		return
	}
	switch ev.Type {
	case "build-error":
		p.failed = true
		for _, d := range ev.Diagnostics {
			if d.Code == serverStartCode {
				// The server's own output is already on the terminal.
				d.Message, _, _ = strings.Cut(d.Message, "\n")
			}
			fmt.Fprintln(p.errOut, diag.FormatLine(d))
		}
		if len(ev.Diagnostics) == 0 {
			fmt.Fprintln(p.errOut, "[FW-BUILD-FAILED] "+ev.Message)
		}
		fmt.Fprintln(p.errOut, "fw dev: build failed; it runs again when a file changes")
	case "build-ok":
		if p.failed {
			fmt.Fprintf(p.errOut, "fw dev: build ok (%d ms)\n", ev.DurationMs)
		}
		p.failed = false
	case "watch-error", "browser-error", "preview-error":
		fmt.Fprintf(p.errOut, "fw dev: %s: %s\n", ev.Type, ev.Message)
	}
}
