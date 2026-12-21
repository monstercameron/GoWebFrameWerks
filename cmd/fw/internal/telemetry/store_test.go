package telemetry

import (
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestConsoleRingIsBounded(t *testing.T) {
	s := newStore(5, 3)
	for i := 0; i < 12; i++ {
		s.AddConsole(ConsoleEntry{Level: "log", Text: strconv.Itoa(i)})
	}
	res := s.Console(ConsoleQuery{})
	if len(res.Entries) != 5 {
		t.Fatalf("len(Entries) = %d, want 5", len(res.Entries))
	}
	if got := res.Entries[0].Text; got != "7" {
		t.Errorf("oldest kept entry = %q, want %q", got, "7")
	}
	if res.LastSeq != 12 {
		t.Errorf("LastSeq = %d, want 12", res.LastSeq)
	}
	late := s.Console(ConsoleQuery{Since: 2})
	if late.Missed != 5 {
		t.Errorf("Missed = %d, want 5 (seq 3..7 left the ring)", late.Missed)
	}
}

func TestConsoleFilters(t *testing.T) {
	s := NewStore()
	s.AddConsole(ConsoleEntry{Level: "log", Source: SourceJS, Text: "a"})
	s.AddConsole(ConsoleEntry{Level: "warning", Source: SourceFramework, Text: "b"})
	s.AddConsole(ConsoleEntry{Level: "error", Source: SourceGo, Text: "c"})
	tests := []struct {
		name string
		q    ConsoleQuery
		want int
	}{
		{"all", ConsoleQuery{}, 3},
		{"warn or worse", ConsoleQuery{Level: "warn"}, 2},
		{"error", ConsoleQuery{Level: "error"}, 1},
		{"source", ConsoleQuery{Source: SourceFramework}, 1},
		{"since", ConsoleQuery{Since: 2}, 1},
		{"limit keeps newest", ConsoleQuery{Limit: 1}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := len(s.Console(tc.q).Entries); got != tc.want {
				t.Errorf("len(Entries) = %d, want %d", got, tc.want)
			}
		})
	}
	if e := s.Console(ConsoleQuery{Limit: 1}).Entries[0]; e.Text != "c" {
		t.Errorf("limit kept %q, want the newest entry c", e.Text)
	}
}

func TestAlerts(t *testing.T) {
	s := NewStore()
	var mu sync.Mutex
	var got []string
	s.SetAlertHandler(func(a Alert) {
		mu.Lock()
		got = append(got, a.Name)
		mu.Unlock()
	})
	s.AddConsole(ConsoleEntry{Level: "log", Text: "quiet"})
	s.AddConsole(ConsoleEntry{Level: "warn", Text: "quiet too"})
	s.AddConsole(ConsoleEntry{Level: "error", Source: SourceJS, Kind: KindConsole, Text: "bad"})
	s.AddConsole(ConsoleEntry{Level: "error", Source: SourceJS, Kind: KindException, Text: "uncaught"})
	s.AddConsole(ConsoleEntry{Level: "error", Source: SourceCSP, Kind: KindLog, Text: "blocked"})
	want := []string{"console-error", "uncaught-exception", "csp-violation"}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != len(want) {
		t.Fatalf("alerts = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("alert %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestNetworkLifecycleAndIdle(t *testing.T) {
	now := time.Unix(1000, 0)
	s := NewStore()
	s.now = func() time.Time { return now }
	s.BeginRequest("1", NetworkEntry{Method: "GET", URL: "http://h/a", Path: "/a"}, 10, false)
	s.BeginRequest("ws", NetworkEntry{Method: "WS", URL: "ws://h/live", Path: "/live"}, 0, true)
	if got := s.InFlight(); got != 1 {
		t.Fatalf("InFlight = %d, want 1 (the WebSocket is long-lived)", got)
	}
	if got := s.IdleFor(500 * time.Millisecond); got != 500*time.Millisecond {
		t.Errorf("IdleFor with a request in flight = %v, want the full quiet period", got)
	}
	now = now.Add(100 * time.Millisecond)
	s.FinishRequest("1", func(e *NetworkEntry, start float64) bool {
		e.Status = 403
		e.DurationMs = (10.25 - start) * 1000
		return false
	})
	if got := s.InFlight(); got != 0 {
		t.Errorf("InFlight after finish = %d, want 0", got)
	}
	if got := s.IdleFor(500 * time.Millisecond); got != 500*time.Millisecond {
		t.Errorf("IdleFor just after finish = %v, want 500ms", got)
	}
	now = now.Add(600 * time.Millisecond)
	if got := s.IdleFor(500 * time.Millisecond); got != 0 {
		t.Errorf("IdleFor after the quiet period = %v, want 0", got)
	}
	res := s.Network(NetworkQuery{Failed: true})
	if len(res.Entries) != 1 || res.Entries[0].Status != 403 || res.Entries[0].Pending {
		t.Fatalf("failed entries = %+v, want the finished 403", res.Entries)
	}
	if res.Entries[0].DurationMs != 250 {
		t.Errorf("DurationMs = %v, want 250", res.Entries[0].DurationMs)
	}
}

func TestNetworkRingEvictsAndFixesInflight(t *testing.T) {
	s := newStore(10, 2)
	for i := 0; i < 4; i++ {
		s.BeginRequest(strconv.Itoa(i), NetworkEntry{Method: "GET", URL: "http://h/" + strconv.Itoa(i)}, 0, false)
	}
	if got := s.InFlight(); got != 2 {
		t.Errorf("InFlight = %d, want 2: evicted requests stop counting", got)
	}
	if got := len(s.Network(NetworkQuery{}).Entries); got != 2 {
		t.Errorf("entries = %d, want 2", got)
	}
}

func TestNetworkHidesHeadersAndBodiesByDefault(t *testing.T) {
	s := NewStore()
	s.BeginRequest("1", NetworkEntry{
		Method: "POST", URL: "http://h/a",
		RequestHeaders: map[string]string{"Authorization": Redacted},
		RequestBody:    "{}", ResponseBody: "{}",
	}, 0, false)
	e := s.Network(NetworkQuery{}).Entries[0]
	if e.RequestHeaders != nil || e.RequestBody != "" || e.ResponseBody != "" {
		t.Errorf("default read leaked headers or bodies: %+v", e)
	}
	e = s.Network(NetworkQuery{IncludeHeaders: true, IncludeBodies: true}).Entries[0]
	if e.RequestHeaders["Authorization"] != Redacted || e.RequestBody != "{}" {
		t.Errorf("opt-in read lost data: %+v", e)
	}
}

func TestChangedWakesWaiters(t *testing.T) {
	s := NewStore()
	ch := s.Changed()
	select {
	case <-ch:
		t.Fatal("Changed fired before any change")
	default:
	}
	s.AddConsole(ConsoleEntry{Level: "log", Text: "x"})
	select {
	case <-ch:
	default:
		t.Fatal("Changed did not fire after AddConsole")
	}
}

func TestFindConsole(t *testing.T) {
	s := NewStore()
	s.AddConsole(ConsoleEntry{Level: "log", Source: SourceJS, Text: "ready"})
	s.AddConsole(ConsoleEntry{Level: "error", Source: SourceGo, Text: "panic: boom"})
	if e, ok := s.FindConsole(0, "error", "", "boom"); !ok || e.Seq != 2 {
		t.Errorf("FindConsole(error, boom) = %+v, %v, want seq 2", e, ok)
	}
	if _, ok := s.FindConsole(2, "", "", ""); ok {
		t.Error("FindConsole(since 2) matched, want nothing newer")
	}
	if _, ok := s.FindConsole(0, "", SourceCSP, ""); ok {
		t.Error("FindConsole(source csp) matched, want nothing")
	}
}
