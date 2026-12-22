package feedproof

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// proxy is the public TLS HTTP/2 endpoint. It sends every request to the
// instance it currently points at, gRPC calls to that instance's gRPC port,
// and records what it saw.
type proxy struct {
	origin string // https://127.0.0.1:port
	addr   string

	mu       sync.Mutex
	name     string
	target   instanceAddr
	dropPath string
	dropBody string
	events   []Event
	dropped  int
}

type instanceAddr struct{ app, grpc string }

func (p *proxy) point(name string, addr instanceAddr) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.name, p.target = name, addr
}

// dropNextReply loses the reply of the next request to path whose body
// contains marker, after the instance has finished it.
func (p *proxy) dropNextReply(path, marker string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dropPath, p.dropBody = path, marker
}

// record appends an event and returns its position.
func (p *proxy) record(e Event) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, e)
	return len(p.events) - 1
}

func (p *proxy) seen() ([]Event, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Event(nil), p.events...), p.dropped
}

func startProxy(t *testing.T, listener net.Listener, certificate tls.Certificate, roots *x509.CertPool) *proxy {
	t.Helper()
	p := &proxy{addr: listener.Addr().String(), origin: "https://" + listener.Addr().String()}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, ForceAttemptHTTP2: true,
		HTTP2: &http.HTTP2Config{},
	}
	// Chromium sometimes opens a socket of its own with an HTTP/1.1 Upgrade
	// instead of reusing the HTTP/2 connection, and that hop stays HTTP/1.1.
	upgrades := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, Protocols: new(http.Protocols)}
	upgrades.Protocols.SetHTTP1(true)
	server := &http.Server{
		Handler:   p.handler(transport, upgrades),
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12},
		HTTP2:     &http.HTTP2Config{EnableConnectProtocol: true},
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.ServeTLS(listener, "", "")
	}()
	t.Cleanup(func() {
		_ = server.Close()
		<-done
		transport.CloseIdleConnections()
		upgrades.CloseIdleConnections()
	})
	return p
}

func (p *proxy) handler(transport, upgrades http.RoundTripper) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		name, target := p.name, p.target
		p.mu.Unlock()
		event := Event{
			Hop: "client->proxy", Instance: name, Proto: r.Proto, Method: r.Method, Path: r.URL.Path,
			Protocol: r.Header.Get(":protocol"), Header: r.Header.Clone(),
		}
		if event.Protocol != "" {
			p.tunnel(w, r, transport, target.app, event)
			return
		}
		host := target.app
		grpc := strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc")
		if grpc {
			host = target.grpc
		}
		var body []byte
		drop := false
		if !grpc && r.Body != nil {
			body, _ = io.ReadAll(io.LimitReader(r.Body, 1<<20))
			r.Body = io.NopCloser(bytes.NewReader(body))
			event.Request = string(body)
			p.mu.Lock()
			if p.dropPath == r.URL.Path && bytes.Contains(body, []byte(p.dropBody)) {
				drop, p.dropPath = true, ""
			}
			p.mu.Unlock()
		}
		upgrade := r.Header.Get("Upgrade") != ""
		var started int
		forward := &httputil.ReverseProxy{
			Transport:     transport,
			FlushInterval: -1,
			Rewrite: func(out *httputil.ProxyRequest) {
				out.SetURL(&url.URL{Scheme: "https", Host: host})
				out.Out.Host = out.In.Host
			},
			ModifyResponse: func(response *http.Response) error {
				event.Backend, event.Status = response.Proto, response.StatusCode
				if upgrade {
					// A socket lasts long, so it is recorded when it opens.
					p.record(event)
					return nil
				}
				if grpc {
					p.mu.Lock()
					p.events[started].Backend, p.events[started].Status = response.Proto, response.StatusCode
					p.mu.Unlock()
					// A trailers-only reply carries its status in the headers.
					// Send it as a trailer, which the proxied stream keeps.
					if code := response.Header.Get("Grpc-Status"); code != "" {
						response.Trailer = http.Header{"Grpc-Status": {code}, "Grpc-Message": {response.Header.Get("Grpc-Message")}}
						response.Header.Del("Grpc-Status")
						response.Header.Del("Grpc-Message")
					}
					return nil
				}
				if drop {
					// The instance has answered, so its work is committed.
					reply, err := io.ReadAll(response.Body)
					if err != nil {
						return err
					}
					event.Response, event.LostReply = string(reply), true
					p.mu.Lock()
					p.dropped++
					p.mu.Unlock()
					p.record(event)
					panic(http.ErrAbortHandler)
				}
				if response.ContentLength >= 0 && response.ContentLength < 1<<16 {
					reply, err := io.ReadAll(response.Body)
					if err != nil {
						return err
					}
					response.Body = io.NopCloser(bytes.NewReader(reply))
					event.Response = string(reply)
				}
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				event.Status, event.Response = http.StatusBadGateway, err.Error()
				http.Error(w, "bad gateway", http.StatusBadGateway)
			},
		}
		if upgrade {
			forward.Transport = upgrades
		}
		if grpc {
			// A subscription lasts long, so it is recorded when it starts.
			started = p.record(event)
			forward.ServeHTTP(w, r)
			return
		}
		forward.ServeHTTP(w, r)
		if !upgrade || event.Status != http.StatusSwitchingProtocols {
			p.record(event)
		}
	})
}

// tunnel carries an RFC 8441 Extended CONNECT to the instance over HTTP/2.
func (p *proxy) tunnel(w http.ResponseWriter, r *http.Request, transport http.RoundTripper, host string, event Event) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	out, err := http.NewRequestWithContext(ctx, http.MethodConnect, "https://"+host+r.URL.RequestURI(), r.Body)
	if err != nil {
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return
	}
	out.Header, out.Host, out.ContentLength = r.Header.Clone(), r.Host, -1
	response, err := transport.RoundTrip(out)
	if err != nil {
		event.Status, event.Response = http.StatusBadGateway, ""
		p.record(event)
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	event.Backend, event.Status = response.Proto, response.StatusCode
	p.record(event)
	for name, values := range response.Header {
		w.Header()[name] = values
	}
	w.WriteHeader(response.StatusCode)
	controller := http.NewResponseController(w)
	if controller.Flush() != nil {
		return
	}
	buffer := make([]byte, 32<<10)
	for {
		n, err := response.Body.Read(buffer)
		if n > 0 {
			if _, werr := w.Write(buffer[:n]); werr != nil || controller.Flush() != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
