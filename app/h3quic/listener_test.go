package h3quic_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/app/h3quic"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

var (
	_ app.HTTP3Listener   = (*h3quic.Listener)(nil)
	_ app.HTTP3Shutdowner = (*h3quic.Listener)(nil)
	_ app.HTTP3Liveness   = (*h3quic.Listener)(nil)
)

// selfSigned returns a server TLS config and a client root pool for a
// throwaway certificate valid for localhost and 127.0.0.1.
func selfSigned(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, pool
}

// testWait bounds every wait, so a hang fails instead of stalling the run.
const testWait = 60 * time.Second

func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testWait):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// newListener returns a Listener and a channel that receives each bound address.
func newListener(tlsConfig *tls.Config) (*h3quic.Listener, <-chan net.Addr) {
	bound := make(chan net.Addr, 1)
	return h3quic.New(tlsConfig, h3quic.WithListenHook(func(a net.Addr) { bound <- a })), bound
}

// server is a Listener serving on a loopback port.
type server struct {
	l      *h3quic.Listener
	addr   string
	roots  *x509.CertPool
	cancel context.CancelFunc
	done   chan error
}

func serve(t *testing.T, h http.HandlerFunc) *server {
	t.Helper()
	serverTLS, roots := selfSigned(t)
	l, bound := newListener(serverTLS)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s := &server{l: l, roots: roots, cancel: cancel, done: make(chan error, 1)}
	go func() { s.done <- l.ListenAndServeHTTP3(ctx, "127.0.0.1:0", h) }()
	s.addr = recv(t, bound, "the listener to bind").String()
	return s
}

// stopped waits for ListenAndServeHTTP3 to return nil and checks that the UDP
// port can be bound again.
func (s *server) stopped(t *testing.T) {
	t.Helper()
	if err := recv(t, s.done, "ListenAndServeHTTP3 to return"); err != nil {
		t.Fatalf("ListenAndServeHTTP3 returned %v, want nil", err)
	}
	if s.l.Up() {
		t.Error("Up() = true after stop, want false")
	}
	assertPortFree(t, s.addr)
}

func assertPortFree(t *testing.T, addr string) {
	t.Helper()
	pc, err := net.ListenPacket("udp", addr)
	if err != nil {
		t.Fatalf("UDP port is not free: %v", err)
	}
	_ = pc.Close()
}

func newClient(t *testing.T, roots *x509.CertPool) (*http.Client, *http3.Transport) {
	t.Helper()
	tr := &http3.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "localhost"},
		QUICConfig:      &quic.Config{HandshakeIdleTimeout: testWait},
	}
	t.Cleanup(func() { _ = tr.Close() })
	return &http.Client{Transport: tr, Timeout: testWait}, tr
}

// awaitRefusal sends requests on fresh connections until one fails, which shows
// the drain is in effect, and checks that the failure was not a timeout.
func awaitRefusal(t *testing.T, s *server) {
	t.Helper()
	deadline := time.Now().Add(testWait)
	for time.Now().Before(deadline) {
		client, tr := newClient(t, s.roots)
		resp, err := client.Get("https://" + s.addr + "/quick")
		if err == nil {
			_ = resp.Body.Close()
			_ = tr.Close()
			continue
		}
		_ = tr.Close()
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			t.Fatalf("new request timed out instead of being refused: %v", err)
		}
		return
	}
	t.Fatal("new requests were still served while draining")
}

// assertNoLeaks waits for every quic-go and h3quic goroutine to exit.
func assertNoLeaks(t *testing.T) {
	t.Helper()
	deadline := time.After(testWait)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	buf := make([]byte, 1<<20)
	for {
		var leaked []string
		for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			if strings.Contains(g, "github.com/quic-go/") || strings.Contains(g, "app/h3quic.(") {
				leaked = append(leaked, g)
			}
		}
		if len(leaked) == 0 {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("%d goroutines leaked:\n%s", len(leaked), strings.Join(leaked, "\n\n"))
		case <-tick.C:
		}
	}
}

// streaming writes "first,", flushes, waits for release, then writes "second".
func streaming(release <-chan struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/stream" {
			_, _ = io.WriteString(w, "hello "+r.Proto)
			return
		}
		_, _ = io.WriteString(w, "first,")
		_ = http.NewResponseController(w).Flush()
		<-release
		_, _ = io.WriteString(w, "second")
	}
}

// openStream starts the streaming request and reads its first chunk.
func openStream(t *testing.T, s *server) (*http.Response, *http3.Transport) {
	t.Helper()
	client, tr := newClient(t, s.roots)
	resp, err := client.Get("https://" + s.addr + "/stream")
	if err != nil {
		t.Fatalf("GET /stream: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	first := make([]byte, len("first,"))
	if _, err := io.ReadFull(resp.Body, first); err != nil || string(first) != "first," {
		t.Fatalf("first chunk = %q, %v", first, err)
	}
	return resp, tr
}

func shutdownAsync(ctx context.Context, l *h3quic.Listener) <-chan error {
	ch := make(chan error, 1)
	go func() { ch <- app.ShutdownHTTP3(ctx, l) }()
	return ch
}

func TestServesRealHTTP3Request(t *testing.T) {
	s := serve(t, streaming(nil))
	client, tr := newClient(t, s.roots)
	resp, err := client.Get("https://" + s.addr + "/")
	if err != nil {
		t.Fatalf("GET over h3 failed: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || resp.ProtoMajor != 3 || string(body) != "hello HTTP/3.0" {
		t.Errorf("got proto %d body %q err %v", resp.ProtoMajor, body, err)
	}
	if !s.l.Up() {
		t.Error("Up() = false while serving, want true")
	}

	// The connection is now idle; the client closes it on GOAWAY.
	if err := recv(t, shutdownAsync(context.Background(), s.l), "Shutdown"); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	s.stopped(t)
	_ = tr.Close()
	assertNoLeaks(t)
}

func TestShutdownFinishesStreamingResponseAndRefusesNewRequests(t *testing.T) {
	release := make(chan struct{})
	s := serve(t, streaming(release))
	resp, tr := openStream(t, s)

	shut := shutdownAsync(context.Background(), s.l)
	awaitRefusal(t, s)
	if s.l.Up() {
		t.Error("Up() = true while draining, want false")
	}
	// The connection with the request in flight takes no new request either.
	sameConn := &http.Client{Transport: tr, Timeout: testWait}
	if again, err := sameConn.Get("https://" + s.addr + "/quick"); err == nil {
		_ = again.Body.Close()
		t.Error("a new request on the draining connection was served")
	}
	select {
	case err := <-shut:
		t.Fatalf("Shutdown returned %v with a request in flight", err)
	case err := <-s.done:
		t.Fatalf("ListenAndServeHTTP3 returned %v with a request in flight", err)
	default:
	}

	close(release)
	rest, err := io.ReadAll(resp.Body)
	if err != nil || string(rest) != "second" {
		t.Fatalf("rest of body = %q, %v, want %q", rest, err, "second")
	}
	if err := recv(t, shut, "Shutdown"); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	s.stopped(t)
	_ = tr.Close()
	assertNoLeaks(t)
}

// The handler ignores the request context, so this also shows that neither
// Shutdown nor the socket waits for a handler once the deadline has passed.
func TestShutdownDeadlineClosesEverything(t *testing.T) {
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	defer releaseOnce()
	s := serve(t, streaming(release))
	resp, tr := openStream(t, s)

	// Cancelling stands in for the deadline, so the drain is in effect first.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shut := shutdownAsync(ctx, s.l)
	awaitRefusal(t, s)
	cancel()

	if err := recv(t, shut, "Shutdown"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Shutdown = %v, want context.Canceled", err)
	}
	assertPortFree(t, s.addr)
	s.stopped(t)
	if rest, err := io.ReadAll(resp.Body); err == nil {
		t.Errorf("truncated body read as complete: %q", rest)
	}
	releaseOnce()
	_ = tr.Close()
	assertNoLeaks(t)
}

func TestContextCancelStopsAtOnce(t *testing.T) {
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	defer releaseOnce()
	s := serve(t, streaming(release))
	resp, tr := openStream(t, s)

	s.cancel()
	s.stopped(t)
	if rest, err := io.ReadAll(resp.Body); err == nil {
		t.Errorf("truncated body read as complete: %q", rest)
	}
	releaseOnce()
	_ = tr.Close()
	assertNoLeaks(t)
}

func TestShutdownTwiceAndConcurrently(t *testing.T) {
	release := make(chan struct{})
	s := serve(t, streaming(release))
	resp, tr := openStream(t, s)

	first := shutdownAsync(context.Background(), s.l)
	second := shutdownAsync(context.Background(), s.l)
	awaitRefusal(t, s)
	close(release)
	if rest, err := io.ReadAll(resp.Body); err != nil || string(rest) != "second" {
		t.Fatalf("rest of body = %q, %v", rest, err)
	}
	for _, ch := range []<-chan error{first, second} {
		if err := recv(t, ch, "Shutdown"); err != nil {
			t.Errorf("concurrent Shutdown: %v", err)
		}
	}
	s.stopped(t)
	if err := s.l.Shutdown(context.Background()); err != nil {
		t.Errorf("Shutdown after stop: %v", err)
	}
	_ = tr.Close()
	assertNoLeaks(t)
}

func TestShutdownBeforeServe(t *testing.T) {
	serverTLS, _ := selfSigned(t)
	l := h3quic.New(serverTLS)
	for range 2 {
		if err := l.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown before serve: %v", err)
		}
	}
	// The port is taken, so any attempt to bind would return an error.
	occupier, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	defer func() { _ = occupier.Close() }()
	if err := l.ListenAndServeHTTP3(context.Background(), occupier.LocalAddr().String(), http.NotFoundHandler()); err != nil {
		t.Fatalf("ListenAndServeHTTP3 after Shutdown = %v, want nil", err)
	}
	if l.Up() {
		t.Error("Up() = true, want false")
	}
}

func TestSecondConcurrentServeIsRejected(t *testing.T) {
	s := serve(t, streaming(nil))
	if err := s.l.ListenAndServeHTTP3(context.Background(), "127.0.0.1:0", http.NotFoundHandler()); err == nil {
		t.Error("got nil, want an error while already serving")
	}
	if !s.l.Up() {
		t.Error("Up() = false after the rejected call, want true")
	}
	s.cancel()
	s.stopped(t)
}

func TestBindFailureRecoversWithRetry(t *testing.T) {
	serverTLS, roots := selfSigned(t)
	l, bound := newListener(serverTLS)

	// Hold the UDP port so the first bind fails. The OnError hook releases
	// it, so the retry that follows binds and serves.
	occupier, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	addr := occupier.LocalAddr().String()
	var attempts atomic.Int32
	policy := &app.HTTP3RetryPolicy{
		Initial: time.Millisecond,
		Max:     time.Millisecond,
		OnError: func(attempt int, err error) {
			attempts.Store(int32(attempt))
			if attempt == 1 {
				_ = occupier.Close()
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- app.ListenAndServeHTTP3(ctx, addr, http.NotFoundHandler(), app.HTTP3Options{Listener: l, Retry: policy})
	}()
	recv(t, bound, "the retry to bind")
	if !l.Up() {
		t.Error("Up() = false after recovery, want true")
	}

	if got := attempts.Load(); got != 1 {
		t.Errorf("got %d failed attempts before recovery, want 1", got)
	}
	client, _ := newClient(t, roots)
	resp, err := client.Get("https://" + addr + "/")
	if err != nil {
		t.Fatalf("GET after recovery failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || resp.ProtoMajor != 3 {
		t.Errorf("got status %d proto %d, want 404 over HTTP/3", resp.StatusCode, resp.ProtoMajor)
	}

	cancel()
	if err := recv(t, done, "ListenAndServeHTTP3 to return"); err != nil {
		t.Errorf("ListenAndServeHTTP3 returned %v after cancel, want nil", err)
	}
	if l.Up() {
		t.Error("Up() = true after cancel, want false")
	}
}

func TestBindFailureWithoutRetryIsReturned(t *testing.T) {
	serverTLS, _ := selfSigned(t)
	occupier, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	defer func() { _ = occupier.Close() }()

	l := h3quic.New(serverTLS)
	err = app.ListenAndServeHTTP3(context.Background(), occupier.LocalAddr().String(), http.NotFoundHandler(), app.HTTP3Options{Listener: l})
	if err == nil {
		t.Fatal("got nil, want the bind error when Retry is unset")
	}
	if l.Up() {
		t.Error("Up() = true after a failed bind, want false")
	}
}

func TestNewWithoutTLSConfigFails(t *testing.T) {
	err := h3quic.New(nil).ListenAndServeHTTP3(context.Background(), "127.0.0.1:0", http.NotFoundHandler())
	if err == nil {
		t.Fatal("got nil, want an error for a missing TLS config")
	}
}
