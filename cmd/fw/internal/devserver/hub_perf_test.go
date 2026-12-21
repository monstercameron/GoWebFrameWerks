package devserver

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/netfault"
)

func TestRecordingPathKeepsTheNewestFiles(t *testing.T) {
	root := t.TempDir()
	h := &AgentHub{browsers: NewBrowserManager(BrowserManagerOptions{ProjectDir: root})}
	dir := filepath.Join(root, ".fw", "traces")
	var first, last string
	for i := range keptRecordings + 3 {
		path, err := h.recordingPath("traces", ".json")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = path
		}
		last = path
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != keptRecordings {
		t.Errorf("got %d recordings, want %d", len(entries), keptRecordings)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Errorf("got %v for the oldest recording, want it removed", err)
	}
	if _, err := os.Stat(last); err != nil {
		t.Errorf("got %v for the newest recording, want it kept", err)
	}
}

func TestModuleNames(t *testing.T) {
	dir := t.TempDir()
	mod := "module example.com/shop\n\ngo 1.25.0\n\nrequire example.com/one v1.0.0\n\nrequire (\n\texample.com/two v0.2.0 // indirect\n)\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	got := moduleNames(dir)
	if got.AppModule != "example.com/shop" || len(got.Modules) != 3 {
		t.Errorf("got %+v, want module example.com/shop and the framework plus two requirements", got)
	}
}

// throttleRecorder is a browser that answers every command and remembers the
// throttling ones, so the calls of a recording can be checked exactly.
type throttleRecorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *throttleRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	calls := r.calls
	r.calls = nil
	return calls
}

func newThrottleBrowser(t *testing.T, env mcpserver.EmulationState) (*ManagedBrowser, *throttleRecorder) {
	t.Helper()
	fromBrowser, toClient := io.Pipe()
	fromClient, toBrowser := io.Pipe()
	client := cdp.NewPipeClient(fromBrowser, toBrowser)
	rec := &throttleRecorder{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		in := bufio.NewReader(fromClient)
		for {
			raw, err := in.ReadBytes(0)
			if err != nil {
				return
			}
			var cmd struct {
				ID     int64
				Method string
				Params struct {
					Rate    float64
					Offline bool
					Latency float64
				}
			}
			if json.Unmarshal(raw[:len(raw)-1], &cmd) != nil {
				return
			}
			rec.mu.Lock()
			switch cmd.Method {
			case "Emulation.setCPUThrottlingRate":
				rec.calls = append(rec.calls, "cpu "+strconv.FormatFloat(cmd.Params.Rate, 'f', -1, 64))
			case "Network.emulateNetworkConditions":
				call := "net " + strconv.FormatFloat(cmd.Params.Latency, 'f', -1, 64)
				if cmd.Params.Offline {
					call += " offline"
				}
				rec.calls = append(rec.calls, call)
			}
			rec.mu.Unlock()
			if _, err := io.WriteString(toClient, `{"id":`+strconv.FormatInt(cmd.ID, 10)+`,"result":{}}`+"\x00"); err != nil {
				return
			}
		}
	}()
	page := client.Browser()
	mb := &ManagedBrowser{page: page, faults: netfault.New(page), env: env}
	t.Cleanup(func() {
		mb.faults.Stop()
		_ = client.Close()
		_ = fromClient.Close()
		_ = toClient.Close()
		<-done
	})
	return mb, rec
}

func TestRecordingThrottleRestoresTheEmulatedEnvironment(t *testing.T) {
	ctx := context.Background()
	emulated := mcpserver.EmulationState{CPUThrottle: 4, Network: cdp.NetworkSlow3G}
	tests := []struct {
		name    string
		env     mcpserver.EmulationState
		offline bool
		record  mcpserver.RecordOptions
		// during runs between applying and lifting the recording's limits.
		during          func(*ManagedBrowser)
		applied, lifted []string
	}{
		{name: "back to the emulated rate and network", env: emulated,
			record:  mcpserver.RecordOptions{CPUThrottle: 8, Network: cdp.NetworkFast4G},
			applied: []string{"cpu 8", "net 165"}, lifted: []string{"cpu 4", "net 2000"}},
		{name: "a rate of 1 is full speed for the recording only", env: emulated,
			record:  mcpserver.RecordOptions{CPUThrottle: 1},
			applied: []string{"cpu 1"}, lifted: []string{"cpu 4"}},
		{name: "nothing asked, nothing touched", env: emulated, record: mcpserver.RecordOptions{}},
		{name: "nothing emulated", record: mcpserver.RecordOptions{CPUThrottle: 6, Network: cdp.NetworkSlow3G},
			applied: []string{"cpu 6", "net 2000"}, lifted: []string{"cpu 1", "net 0"}},
		{name: "fw_offline stays in force", offline: true, record: mcpserver.RecordOptions{Network: cdp.NetworkSlow3G},
			applied: []string{"net 2000", "net 0 offline"}, lifted: []string{"net 0", "net 0 offline"}},
		{name: "a change made while recording is kept", env: emulated,
			record:  mcpserver.RecordOptions{CPUThrottle: 8},
			during:  func(mb *ManagedBrowser) { mb.env.CPUThrottle = 2 },
			applied: []string{"cpu 8"}, lifted: []string{"cpu 2"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mb, rec := newThrottleBrowser(t, tc.env)
			if tc.offline {
				if _, err := mb.faults.SetOffline(ctx, true); err != nil {
					t.Fatal(err)
				}
				rec.take()
			}
			restore, err := throttle(ctx, mb, tc.record)
			if err != nil {
				t.Fatal(err)
			}
			if got := rec.take(); !slices.Equal(got, tc.applied) {
				t.Errorf("applying: got %q, want %q", got, tc.applied)
			}
			if tc.during != nil {
				tc.during(mb)
			}
			restore()
			if got := rec.take(); !slices.Equal(got, tc.lifted) {
				t.Errorf("lifting: got %q, want %q", got, tc.lifted)
			}
		})
	}
}
