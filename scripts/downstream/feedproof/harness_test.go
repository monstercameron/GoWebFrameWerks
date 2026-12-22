package feedproof

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

const (
	previousWerks  = "v1.19.0"
	widgetsVersion = "v0.15.3"
	wireVersion    = "v0.3.0"
	grpcVersion    = "v1.85.0"
	toolchain      = "go1.28rc1"

	modWerks   = "github.com/monstercameron/GoWebFrameWerks"
	modWidgets = "github.com/monstercameron/GoWebFrameWidgets"
	modWire    = "github.com/monstercameron/GoWebFrameWire"
)

// require reports the prerequisites, or skips the test without them.
func require(t *testing.T) (dsn, chrome string) {
	t.Helper()
	missing := func(format string, args ...any) {
		if os.Getenv("FEEDPROOF_REQUIRE") != "" {
			t.Fatalf(format, args...)
		}
		t.Skipf(format, args...)
	}
	dsn = os.Getenv("FEEDPROOF_DSN")
	if dsn == "" {
		missing("feedproof needs PostgreSQL: set FEEDPROOF_DSN to a URL whose user may create databases")
	}
	for _, name := range []string{os.Getenv("FEEDPROOF_CHROME"), os.Getenv("FW_CHROME"), "google-chrome-stable", "google-chrome", "chromium"} {
		if name == "" {
			continue
		}
		if path, err := exec.LookPath(name); err == nil {
			return dsn, path
		}
	}
	missing("feedproof needs Chromium: set FEEDPROOF_CHROME")
	return "", ""
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// run executes a build command in dir and returns its standard output.
func run(t *testing.T, dir string, env []string, name string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = dir, append(append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN="+toolchain, "GOFLAGS="), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %s in %s: %v\n%s%s", name, strings.Join(args, " "), dir, err, stdout.String(), stderr.String())
	}
	return strings.TrimSpace(stdout.String())
}

type build struct{ server, feedctl, werks string }

type builds struct {
	current, old build
	versions     map[string]string
}

// generate creates the feed with fw new in a clean directory, adds the
// testdata files and builds it twice: against this checkout, and against the
// previous Werks release for the deployment that the open tab comes from.
func generate(t *testing.T) builds {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	fw := filepath.Join(work, "fw")
	run(t, filepath.Join(root, "cmd", "fw"), nil, "go", "build", "-o", fw, ".")

	out := builds{versions: map[string]string{}}
	for _, variant := range []string{"current", "old"} {
		dir := filepath.Join(work, variant)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		run(t, dir, nil, fw, "new", "app", "--template=feed")
		app := filepath.Join(dir, "app")
		for _, name := range []string{"cmd/server/server.go", "cmd/server/server_test.go", "README.md"} {
			if err := os.Remove(filepath.Join(app, name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := copyTree("testdata/app", app); err != nil {
			t.Fatal(err)
		}
		edit := []string{"mod", "edit", "-require=" + modWire + "/mcp@" + wireVersion, "-require=google.golang.org/grpc@" + grpcVersion}
		if variant == "current" {
			edit = append(edit, "-replace="+modWerks+"="+root)
		} else {
			// The template pins the release being made, which has no tag yet.
			edit = append(edit, "-require="+modWerks+"@"+previousWerks)
		}
		run(t, app, nil, "go", edit...)
		run(t, app, nil, "go", "mod", "tidy")

		werks := run(t, app, nil, "go", "list", "-m", "-f", "{{.Version}}{{with .Replace}} => {{.Path}}{{end}}", modWerks)
		for module, want := range map[string]string{modWidgets: widgetsVersion, modWire: wireVersion, modWire + "/providers/sql": wireVersion, modWire + "/mcp": wireVersion} {
			got := run(t, app, nil, "go", "list", "-m", "-f", "{{.Version}}{{with .Replace}} replaced{{end}}", module)
			if got != want {
				t.Fatalf("%s resolved to %s, want published %s", module, got, want)
			}
			out.versions[strings.TrimPrefix(module, "github.com/monstercameron/")] = got
		}
		if variant == "current" {
			if !strings.HasSuffix(werks, "=> "+root) {
				t.Fatalf("Werks resolved to %q, want this checkout", werks)
			}
			run(t, app, nil, fw, "build")
		} else {
			if werks != previousWerks {
				t.Fatalf("old build resolved Werks %q, want %s", werks, previousWerks)
			}
			// The previous release's own fw builds the old client.
			run(t, app, nil, "go", "run", modWerks+"/cmd/fw@"+previousWerks, "build")
		}
		result := build{server: filepath.Join(dir, "server"), feedctl: filepath.Join(dir, "feedctl"), werks: werks}
		run(t, app, nil, "go", "build", "-o", result.server, "./cmd/server")
		run(t, app, nil, "go", "build", "-o", result.feedctl, "./cmd/feedctl")
		if variant == "current" {
			out.current = result
			out.versions["go"] = strings.Fields(run(t, app, nil, "go", "version", result.server))[1]
		} else {
			out.old = result
		}
	}
	commit := run(t, root, nil, "git", "rev-parse", "HEAD")
	if run(t, root, nil, "git", "status", "--porcelain", "--untracked-files=no") != "" {
		commit += " with uncommitted changes"
	}
	out.versions["werksCommit"] = commit
	out.versions["werksOldClient"] = previousWerks
	out.versions["grpc-go"] = grpcVersion
	return out
}

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

type pki struct {
	certFile, keyFile, caFile string
	leaf                      tls.Certificate
	roots                     *x509.CertPool
}

func newPKI(t *testing.T) pki {
	t.Helper()
	key := func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	now := time.Now()
	caKey, leafKey := key(), key()
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "feedproof CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(6 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, kind string, der []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	out := pki{certFile: write("tls.pem", "CERTIFICATE", leafDER), keyFile: write("tls.key", "PRIVATE KEY", keyDER), caFile: write("ca.pem", "CERTIFICATE", caDER)}
	if out.leaf, err = tls.LoadX509KeyPair(out.certFile, out.keyFile); err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	out.roots = x509.NewCertPool()
	out.roots.AddCert(parsed)
	return out
}

// newDatabase creates a database of its own for one run and drops it after.
func newDatabase(t *testing.T, dsn string) (string, *sql.DB) {
	t.Helper()
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := "feedproof_" + randomHex(t, 6)
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		if _, err := admin.Exec("DROP DATABASE " + name + " WITH (FORCE)"); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
		_ = admin.Close()
	})
	return u.String(), db
}

// process is one child process whose output lines are kept.
type process struct {
	name  string
	cmd   *exec.Cmd
	mu    sync.Mutex
	lines []string
	done  chan struct{}
	err   error
}

func startProcess(t *testing.T, name string, env []string, bin string, args ...string) *process {
	t.Helper()
	p := &process{name: name, cmd: exec.Command(bin, args...), done: make(chan struct{})}
	p.cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}, env...)
	reader, writer := io.Pipe()
	p.cmd.Stdout, p.cmd.Stderr = writer, writer
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	read := make(chan struct{})
	go func() {
		defer close(read)
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(nil, 1<<20)
		for scanner.Scan() {
			p.mu.Lock()
			p.lines = append(p.lines, scanner.Text())
			p.mu.Unlock()
		}
		if scanner.Err() != nil {
			// An over-long line: keep the child from blocking on its output.
			_, _ = io.Copy(io.Discard, reader)
		}
	}()
	go func() {
		p.err = p.cmd.Wait()
		_ = writer.Close()
		<-read
		close(p.done)
	}()
	t.Cleanup(func() {
		select {
		case <-p.done:
		default:
			_ = p.cmd.Process.Kill()
			<-p.done
		}
		if t.Failed() {
			t.Logf("output of %s:\n%s", p.name, strings.Join(p.output(), "\n"))
		}
	})
	return p
}

func (p *process) output() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.lines...)
}

func (p *process) find(prefix string) (string, bool) {
	for _, line := range p.output() {
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			return rest, true
		}
	}
	return "", false
}

// stop asks the process to end and requires a clean exit.
func (p *process) stop(t *testing.T, signal syscall.Signal) {
	t.Helper()
	if err := p.cmd.Process.Signal(signal); err != nil {
		t.Fatalf("signal %s: %v", p.name, err)
	}
	select {
	case <-p.done:
	case <-time.After(40 * time.Second):
		t.Fatalf("%s did not exit; output:\n%s", p.name, strings.Join(p.output(), "\n"))
	}
	if p.err != nil {
		t.Fatalf("%s exited with %v:\n%s", p.name, p.err, strings.Join(p.output(), "\n"))
	}
}

type instance struct {
	*process
	addr  instanceAddr
	admin string
}

func startInstance(t *testing.T, name string, b build, env []string) *instance {
	t.Helper()
	p := startProcess(t, name, append(env, "INSTANCE="+name), b.server)
	// fw:realtime the server is a separate process.
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if raw, ok := p.find("READY "); ok {
			var ready map[string]string
			if err := json.Unmarshal([]byte(raw), &ready); err != nil {
				t.Fatal(err)
			}
			return &instance{process: p, addr: instanceAddr{app: ready["app"], grpc: ready["grpc"]}, admin: ready["admin"]}
		}
		select {
		case <-p.done:
			t.Fatalf("%s exited before it was ready:\n%s", name, strings.Join(p.output(), "\n"))
		default:
		}
	}
	t.Fatalf("%s never became ready:\n%s", name, strings.Join(p.output(), "\n"))
	return nil
}

// drain stops the instance and requires that no goroutine outlives it.
func (i *instance) drain(t *testing.T) {
	t.Helper()
	i.stop(t, syscall.SIGTERM)
	raw, ok := i.find("EXIT goroutines=")
	count, err := strconv.Atoi(raw)
	// The main goroutine and the signal watcher remain.
	if !ok || err != nil || count > 2 {
		t.Fatalf("%s left %q goroutines:\n%s", i.name, raw, strings.Join(i.output(), "\n"))
	}
}
