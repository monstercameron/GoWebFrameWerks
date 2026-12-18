package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

type bridgeMockHub struct {
	mu           sync.Mutex
	sessions     []SessionInfo
	signals      map[string]SignalSnapshot
	owners       OwnerNode
	causal       []CausalEvent
	crash        *CrashReport
	navigatedURL string
	reloadCount  int
	lastHard     bool
}

func newBridgeMockHub() *bridgeMockHub {
	return &bridgeMockHub{
		sessions: []SessionInfo{
			{
				ID:          "tab-1",
				URL:         "http://127.0.0.1:3000/",
				ConnectedAt: "2026-12-17T00:00:00Z",
				LastSeenAt:  "2026-12-17T00:00:01Z",
			},
		},
		signals: map[string]SignalSnapshot{
			"count": {Key: "count", TypeTag: "int", Value: float64(42)},
		},
		owners: OwnerNode{
			ID:      "root",
			Name:    "AppRoot",
			Kind:    "root",
			Signals: []string{"count"},
		},
		causal: []CausalEvent{
			{Kind: "signal:write", Target: "count", Detail: "42"},
		},
		crash: &CrashReport{
			SessionID: "tab-1",
			Code:      "FW-RX-001",
			Message:   "test panic",
			Timestamp: "2026-12-17T00:00:02Z",
		},
	}
}

func (m *bridgeMockHub) Status() RuntimeStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return RuntimeStatus{
		Running:        true,
		Addr:           "127.0.0.1:3000",
		Port:           3000,
		PID:            1234,
		BuildStatus:    "ready",
		ActiveSessions: len(m.sessions),
	}
}

func (m *bridgeMockHub) Sessions() []SessionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]SessionInfo(nil), m.sessions...)
}

func (m *bridgeMockHub) Signals(_ string) ([]SignalSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]SignalSnapshot, 0, len(m.signals))
	for _, s := range m.signals {
		out = append(out, s)
	}
	return out, nil
}

func (m *bridgeMockHub) GetSignal(_, key string) (SignalSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.signals[key]
	if !ok {
		return SignalSnapshot{}, errors.New("signal not found")
	}
	return s, nil
}

func (m *bridgeMockHub) SetSignal(_ context.Context, _, key string, value any) (SignalSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.signals[key]
	s.Key = key
	s.Value = value
	m.signals[key] = s
	return s, nil
}

func (m *bridgeMockHub) OwnerTree(_ string) (OwnerNode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.owners, nil
}

func (m *bridgeMockHub) Navigate(_ context.Context, _, targetURL string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.navigatedURL = targetURL
	return nil
}

func (m *bridgeMockHub) Reload(_ context.Context, _ string, hard bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reloadCount++
	m.lastHard = hard
	return nil
}

func (m *bridgeMockHub) CausalTrace(_ string) ([]CausalEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]CausalEvent(nil), m.causal...), nil
}

func (m *bridgeMockHub) CrashReport(_ string) (*CrashReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.crash, nil
}

var _ = diag.Diagnostic{}

func writeDevDiscoveryFile(t *testing.T, projectDir string, disc DevDiscovery) {
	t.Helper()
	fwDir := filepath.Join(projectDir, ".fw")
	if err := os.MkdirAll(fwDir, 0o700); err != nil {
		t.Fatalf("mkdir .fw: %v", err)
	}
	data, err := json.Marshal(disc)
	if err != nil {
		t.Fatalf("marshal dev.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fwDir, "dev.json"), data, 0o600); err != nil {
		t.Fatalf("write dev.json: %v", err)
	}
}

func TestDevBridgeOffline(t *testing.T) {
	t.Run("empty_project_dir", func(t *testing.T) {
		_, err := DiscoverDevFile("")
		if !errors.Is(err, ErrDevServerOffline) {
			t.Fatalf("got %v, want ErrDevServerOffline", err)
		}
	})

	t.Run("missing_dev_json", func(t *testing.T) {
		dir := t.TempDir()
		_, err := DiscoverDevFile(dir)
		if !errors.Is(err, ErrDevServerOffline) {
			t.Fatalf("got %v, want ErrDevServerOffline", err)
		}

		hub := NewRemoteHub(dir)
		ctx := context.Background()

		if st := hub.Status(); st.Running {
			t.Errorf("Status().Running = true, want false")
		}
		if sess := hub.Sessions(); len(sess) != 0 {
			t.Errorf("Sessions() = %v, want empty", sess)
		}
		if _, err := hub.Signals("tab-1"); !errors.Is(err, ErrDevServerOffline) {
			t.Errorf("Signals err = %v, want ErrDevServerOffline", err)
		}
		if _, err := hub.GetSignal("tab-1", "count"); !errors.Is(err, ErrDevServerOffline) {
			t.Errorf("GetSignal err = %v, want ErrDevServerOffline", err)
		}
		if _, err := hub.SetSignal(ctx, "tab-1", "count", 1); !errors.Is(err, ErrDevServerOffline) {
			t.Errorf("SetSignal err = %v, want ErrDevServerOffline", err)
		}
		if _, err := hub.OwnerTree("tab-1"); !errors.Is(err, ErrDevServerOffline) {
			t.Errorf("OwnerTree err = %v, want ErrDevServerOffline", err)
		}
		if err := hub.Navigate(ctx, "tab-1", "/next"); !errors.Is(err, ErrDevServerOffline) {
			t.Errorf("Navigate err = %v, want ErrDevServerOffline", err)
		}
		if err := hub.Reload(ctx, "tab-1", false); !errors.Is(err, ErrDevServerOffline) {
			t.Errorf("Reload err = %v, want ErrDevServerOffline", err)
		}
		if _, err := hub.CausalTrace("tab-1"); !errors.Is(err, ErrDevServerOffline) {
			t.Errorf("CausalTrace err = %v, want ErrDevServerOffline", err)
		}
		if _, err := hub.CrashReport("tab-1"); !errors.Is(err, ErrDevServerOffline) {
			t.Errorf("CrashReport err = %v, want ErrDevServerOffline", err)
		}
	})

	t.Run("unreachable_loopback_server", func(t *testing.T) {
		ts := httptest.NewServer(http.NewServeMux())
		u, err := url.Parse(ts.URL)
		if err != nil {
			t.Fatalf("parse url: %v", err)
		}
		ts.Close() // closed immediately so dial fails

		dir := t.TempDir()
		writeDevDiscoveryFile(t, dir, DevDiscovery{
			Addr:     u.Host,
			MCPURL:   ts.URL + "/_fw/mcp",
			MCPToken: "secret-token",
			PID:      9999,
		})

		hub := NewRemoteHub(dir)
		if _, err := hub.Signals("tab-1"); !errors.Is(err, ErrDevServerOffline) {
			t.Fatalf("got %v, want ErrDevServerOffline", err)
		}
	})
}

func TestDevBridgeNonLoopbackRejected(t *testing.T) {
	tests := []struct {
		name    string
		disc    DevDiscovery
		wantErr bool
	}{
		{
			name: "reject_lan_ipv4_mcpUrl",
			disc: DevDiscovery{
				MCPURL:   "http://192.168.1.50:3000/_fw/mcp",
				MCPToken: "tok",
			},
			wantErr: true,
		},
		{
			name: "reject_external_domain_mcpUrl",
			disc: DevDiscovery{
				MCPURL:   "http://evil.example.com:3000/_fw/mcp",
				MCPToken: "tok",
			},
			wantErr: true,
		},
		{
			name: "reject_spoofed_subdomain_mcpUrl",
			disc: DevDiscovery{
				MCPURL:   "http://127.0.0.1.evil.com/_fw/mcp",
				MCPToken: "tok",
			},
			wantErr: true,
		},
		{
			name: "reject_wildcard_bind_mcpUrl",
			disc: DevDiscovery{
				MCPURL:   "http://0.0.0.0:3000/_fw/mcp",
				MCPToken: "tok",
			},
			wantErr: true,
		},
		{
			name: "reject_userinfo_in_mcpUrl",
			disc: DevDiscovery{
				MCPURL:   "http://user@127.0.0.1:3000/_fw/mcp",
				MCPToken: "tok",
			},
			wantErr: true,
		},
		{
			name: "reject_non_loopback_addr",
			disc: DevDiscovery{
				Addr:     "10.0.0.5:3000",
				MCPToken: "tok",
			},
			wantErr: true,
		},
		{
			name: "allow_127_0_0_1",
			disc: DevDiscovery{
				Addr:     "127.0.0.1:3000",
				MCPToken: "tok",
			},
			wantErr: false,
		},
		{
			name: "allow_localhost",
			disc: DevDiscovery{
				MCPURL:   "http://localhost:3000/_fw/mcp",
				MCPToken: "tok",
			},
			wantErr: false,
		},
		{
			name: "allow_ipv6_loopback",
			disc: DevDiscovery{
				MCPURL:   "http://[::1]:3000/_fw/mcp",
				MCPToken: "tok",
			},
			wantErr: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDevDiscoveryFile(t, dir, tc.disc)
			got, err := DiscoverDevFile(dir)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("DiscoverDevFile(%+v) succeeded (%+v), want error", tc.disc, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("DiscoverDevFile(%+v) unexpected error: %v", tc.disc, err)
			}
			if got.MCPURL == "" {
				t.Errorf("got empty MCPURL")
			}
		})
	}
}

func TestDevBridgeLiveLoopbackProxy(t *testing.T) {
	const token = "devbridge-secret-token-256bit"
	srvDir := t.TempDir()
	clientDir := t.TempDir()
	mock := newBridgeMockHub()

	srv := New(Options{
		ProjectDir: srvDir,
		MCPToken:   token,
		Runtime:    mock,
	})

	var sawAuthHeader string
	var sawOriginHeader string
	mux := http.NewServeMux()
	mux.Handle("/_fw/mcp", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuthHeader = r.Header.Get("Authorization")
		sawOriginHeader = r.Header.Get("Origin")
		srv.HTTPHandler().ServeHTTP(w, r)
	}))

	ts := httptest.NewServer(mux)
	defer ts.Close()

	parsedURL, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatalf("parse test server url: %v", err)
	}

	// Construct RemoteHub BEFORE .fw/dev.json exists to verify lazy discovery.
	hub := NewRemoteHub(clientDir)
	if _, err := hub.Signals("tab-1"); !errors.Is(err, ErrDevServerOffline) {
		t.Fatalf("before dev.json: got %v, want ErrDevServerOffline", err)
	}

	writeDevDiscoveryFile(t, clientDir, DevDiscovery{
		Addr:      parsedURL.Host,
		MCPURL:    ts.URL + "/_fw/mcp",
		MCPToken:  token,
		PID:       4321,
		StartedAt: "2026-12-17T00:00:00Z",
	})

	ctx := context.Background()

	st := hub.Status()
	if !st.Running || st.ActiveSessions != 1 {
		t.Errorf("Status() = %+v, want Running=true ActiveSessions=1", st)
	}
	if sawAuthHeader != "Bearer "+token {
		t.Errorf("Authorization header = %q, want %q", sawAuthHeader, "Bearer "+token)
	}
	if sawOriginHeader != "" {
		t.Errorf("Origin header = %q, want empty", sawOriginHeader)
	}

	sessions := hub.Sessions()
	if len(sessions) != 1 || sessions[0].ID != "tab-1" {
		t.Fatalf("Sessions() = %+v, want [tab-1]", sessions)
	}

	sigs, err := hub.Signals("tab-1")
	if err != nil {
		t.Fatalf("Signals error: %v", err)
	}
	if len(sigs) != 1 || sigs[0].Key != "count" || sigs[0].Value != float64(42) {
		t.Errorf("Signals() = %+v, want count=42", sigs)
	}

	gotSig, err := hub.GetSignal("tab-1", "count")
	if err != nil {
		t.Fatalf("GetSignal error: %v", err)
	}
	if gotSig.Value != float64(42) {
		t.Errorf("GetSignal().Value = %v, want 42", gotSig.Value)
	}

	updatedSig, err := hub.SetSignal(ctx, "tab-1", "count", 99)
	if err != nil {
		t.Fatalf("SetSignal error: %v", err)
	}
	if updatedSig.Value != float64(99) {
		t.Errorf("SetSignal().Value = %v, want 99", updatedSig.Value)
	}

	tree, err := hub.OwnerTree("tab-1")
	if err != nil {
		t.Fatalf("OwnerTree error: %v", err)
	}
	if tree.ID != "root" || tree.Name != "AppRoot" {
		t.Errorf("OwnerTree() = %+v, want root/AppRoot", tree)
	}

	if err := hub.Navigate(ctx, "tab-1", "/settings"); err != nil {
		t.Fatalf("Navigate error: %v", err)
	}
	mock.mu.Lock()
	navURL := mock.navigatedURL
	mock.mu.Unlock()
	if navURL != "/settings" {
		t.Errorf("navigatedURL = %q, want /settings", navURL)
	}

	if err := hub.Reload(ctx, "tab-1", true); err != nil {
		t.Fatalf("Reload error: %v", err)
	}
	mock.mu.Lock()
	reloads := mock.reloadCount
	hard := mock.lastHard
	mock.mu.Unlock()
	if reloads != 1 || !hard {
		t.Errorf("reloadCount=%d lastHard=%v, want 1, true", reloads, hard)
	}

	causal, err := hub.CausalTrace("tab-1")
	if err != nil {
		t.Fatalf("CausalTrace error: %v", err)
	}
	if len(causal) != 1 || causal[0].Target != "count" {
		t.Errorf("CausalTrace() = %+v, want 1 event targeting count", causal)
	}

	crash, err := hub.CrashReport("tab-1")
	if err != nil {
		t.Fatalf("CrashReport error: %v", err)
	}
	if crash == nil || crash.Code != "FW-RX-001" {
		t.Errorf("CrashReport() = %+v, want FW-RX-001", crash)
	}
}
