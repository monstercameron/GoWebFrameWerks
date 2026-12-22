//go:build !js || !wasm

// Command stream-server serves the conformance app and hand-written SSE
// endpoints that exercise the Wasm rpc stream reader: events split across
// several TCP writes, a burst for a slow consumer, a stream held open until the
// client goes away, and a body that ends before the end event. It also serves a
// streamed SSR page whose Suspense chunk arrives in two parts (suspense.go).
//
// Usage: stream-server <dir with conformance.wasm and wasm_exec.js>
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
)

const indexHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>stream</title><meta name="fw-build" content="b1"></head>
<body><div id="app"></div><div id="portal-root"></div>
<script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`

const bootJS = `(async () => {
  const go = new Go();
  const res = await fetch("/conformance.wasm");
  const mod = await WebAssembly.compile(await res.arrayBuffer());
  const inst = await WebAssembly.instantiate(mod, go.importObject);
  go.run(inst);
})();`

type counters struct {
	mu     sync.Mutex
	Opened map[string]int `json:"opened"`
	Closed map[string]int `json:"closed"`
	// Writes counts executions of the grpcws Write handler; a retired call
	// must never reach it.
	Writes int `json:"writes"`
}

func (c *counters) add(m map[string]int, name string) {
	c.mu.Lock()
	m[name]++
	c.mu.Unlock()
}

func main() {
	dir := os.Args[1]
	c := &counters{Opened: map[string]int{}, Closed: map[string]int{}}
	mux := http.NewServeMux()
	serve := func(path, ctype string, body func() []byte) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", ctype)
			_, _ = w.Write(body())
		})
	}
	file := func(name string) func() []byte {
		return func() []byte { b, _ := os.ReadFile(filepath.Join(dir, name)); return b }
	}
	serve("/{$}", "text/html; charset=utf-8", func() []byte { return []byte(indexHTML) })
	serve("/boot.js", "application/javascript", func() []byte { return []byte(bootJS) })
	serve("/wasm_exec.js", "application/javascript", file("wasm_exec.js"))
	serve("/conformance.wasm", "application/wasm", file("conformance.wasm"))
	mux.HandleFunc("GET /_state", func(w http.ResponseWriter, _ *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		_ = json.NewEncoder(w).Encode(c)
	})
	mux.HandleFunc("POST /_fw/rpc/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.PathValue("name"), "stream.")
		c.add(c.Opened, name)
		defer c.add(c.Closed, name)
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		fl := w.(http.Flusher)
		// write sends one TCP write and pauses so the browser sees a separate chunk.
		write := func(s string) {
			_, _ = fmt.Fprint(w, s)
			fl.Flush()
			time.Sleep(25 * time.Millisecond)
		}
		switch name {
		case "split":
			// The first event is cut inside a field name, inside the JSON and in
			// the middle of a two-byte UTF-8 rune; the second uses CRLF and cuts
			// the blank line that ends the frame; the end event is cut too.
			e := "h\u00e9llo"
			write("event: da")
			write(`ta` + "\ndata: {\"seq\":1,\"te")
			write(`xt":"` + e[:2])
			write(e[2:] + `"}` + "\n")
			write("\n")
			write("event: data\r\ndata: {\"seq\":2,\"text\":\"two\"}\r")
			write("\n\r")
			write("\nevent: en")
			write("d\ndata: {}\n")
			write("\n")
		case "slow":
			for i := 1; i <= 40; i++ {
				_, _ = fmt.Fprintf(w, "event: data\ndata: {\"seq\":%d,\"text\":\"burst\"}\n\n", i)
			}
			fl.Flush()
			write("event: end\ndata: {}\n\n")
		case "hold":
			write("event: data\ndata: {\"seq\":1,\"text\":\"held\"}\n\n")
			<-r.Context().Done()
		case "dup":
			// Ids 1 and 2 are repeated, as a server that replays after a drop does.
			// The id-less event repeats too and must always be delivered.
			ev := func(id string, seq int) string {
				line := fmt.Sprintf("event: data\ndata: {\"seq\":%d,\"text\":\"dup\"}\n\n", seq)
				if id != "" {
					line = "id: " + id + "\n" + line
				}
				return line
			}
			write(ev("1", 1) + ev("2", 2))
			write(ev("1", 1) + ev("", 7))
			write("id:")
			write(" 2\n" + ev("", 2)[len("event: data\n"):] + ev("", 7))
			write("event: end\ndata: {}\n\n")
		case "flood":
			// Sends until the client goes away, so a cancel always lands mid-send.
			// The first events leave in one write, so one chunk holds several.
			for i := 1; r.Context().Err() == nil; i++ {
				if _, err := fmt.Fprintf(w, "event: data\ndata: {\"seq\":%d,\"text\":\"flood\"}\n\n", i); err != nil {
					return
				}
				if i < 5 {
					continue
				}
				fl.Flush()
				time.Sleep(5 * time.Millisecond)
			}
		case "eof":
			write("event: data\ndata: {\"seq\":1,\"text\":\"partial\"}\n\n")
		}
	})
	registerGRPCWS(mux, c)
	registerSuspense(mux)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("LISTENING http://%s\n", ln.Addr())
	_ = http.Serve(ln, mux)
}

// registerGRPCWS serves a grpcws endpoint whose build policy is changed at run
// time by POST /_retire?build=<current>&tolerate=<build>, so a test can retire
// the build of a page that already holds an open socket.
func registerGRPCWS(mux *http.ServeMux, c *counters) {
	var policy atomic.Pointer[grpcws.BuildPolicy]
	set := func(current string, tolerated ...string) {
		p := grpcws.NewBuildPolicy(current, tolerated...)
		policy.Store(&p)
	}
	set("b1")
	srv := grpcws.NewServer(grpcws.WithBuildPolicy(func(ctx context.Context, build string) (string, bool) {
		return (*policy.Load())(ctx, build)
	}))
	grpcws.RegisterUnary(srv, "/t.S/Write", grpcws.StringCodec{}, grpcws.StringCodec{}, func(_ context.Context, req string) (string, error) {
		c.mu.Lock()
		c.Writes++
		c.mu.Unlock()
		return "ok:" + req, nil
	})
	grpcws.RegisterUnary(srv, "/t.S/Fail", grpcws.StringCodec{}, grpcws.StringCodec{}, func(context.Context, string) (string, error) {
		return "", grpcws.NewStatus(grpcws.FailedPrecondition, "not ready")
	})
	mux.Handle("/_fw/grpc-ws", srv)
	mux.HandleFunc("POST /_retire", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		set(q.Get("build"), q["tolerate"]...)
		w.WriteHeader(http.StatusNoContent)
	})
}
