package h3quic_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/app/h3quic"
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

// freeUDPAddr returns a loopback UDP address that was free a moment ago.
func freeUDPAddr(t *testing.T) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	addr := pc.LocalAddr().String()
	if err := pc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return addr
}

// waitUp polls l.Up until it reports true, failing the test after a deadline.
func waitUp(t *testing.T, l *h3quic.Listener) {
	t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for !l.Up() {
		select {
		case <-deadline.C:
			t.Fatal("listener did not come up")
		case <-tick.C:
		}
	}
}

func newClient(t *testing.T, roots *x509.CertPool) (*http.Client, *http3.Transport) {
	t.Helper()
	tr := &http3.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "localhost"}}
	t.Cleanup(func() { _ = tr.Close() })
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}, tr
}

func TestServesRealHTTP3RequestAndDrains(t *testing.T) {
	serverTLS, roots := selfSigned(t)
	l := h3quic.New(serverTLS)
	addr := freeUDPAddr(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- app.ListenAndServeHTTP3(ctx, addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "hello "+r.Proto)
		}), app.HTTP3Options{Listener: l, Retry: &app.HTTP3RetryPolicy{}})
	}()
	waitUp(t, l)

	client, _ := newClient(t, roots)
	resp, err := client.Get("https://" + addr + "/")
	if err != nil {
		t.Fatalf("GET over h3 failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.ProtoMajor != 3 {
		t.Errorf("got ProtoMajor %d, want 3", resp.ProtoMajor)
	}
	if string(body) != "hello HTTP/3.0" {
		t.Errorf("got body %q, want %q", body, "hello HTTP/3.0")
	}

	if err := app.ShutdownHTTP3(context.Background(), l); err != nil {
		t.Fatalf("ShutdownHTTP3 failed: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("ListenAndServeHTTP3 returned %v after drain, want nil", err)
	}
	if l.Up() {
		t.Error("Up() = true after drain, want false")
	}
}

func TestBindFailureRecoversWithRetry(t *testing.T) {
	serverTLS, roots := selfSigned(t)
	l := h3quic.New(serverTLS)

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
	waitUp(t, l)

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
	if err := <-done; err != nil {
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
