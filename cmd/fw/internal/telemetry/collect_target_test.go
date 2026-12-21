package telemetry

import (
	"encoding/json"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

func TestWorkerEntriesAreLabelled(t *testing.T) {
	store := NewStore()
	page := &Collector{store: store, skip: map[string]bool{}, open: map[string]bool{}}
	worker := &Collector{store: store, skip: map[string]bool{}, open: map[string]bool{}, target: "worker-1"}
	event := func(method, params string) cdp.Event {
		return cdp.Event{Method: method, Params: json.RawMessage(params)}
	}

	// The page's log repeats what the worker logged; only the worker's copy stays.
	page.handle(event("Log.entryAdded", `{"entry":{"source":"javascript","level":"info","text":"hi","workerId":"w"}}`))
	worker.handle(event("Runtime.consoleAPICalled", `{"type":"log","args":[{"type":"string","value":"hi"}]}`))
	con := store.Console(ConsoleQuery{})
	if len(con.Entries) != 1 || con.Entries[0].Target != "worker-1" {
		t.Errorf("console: got %+v, want one entry from worker-1", con.Entries)
	}

	// The same request ID in two targets is two requests.
	request := `{"requestId":"1","timestamp":1,"type":"Fetch","request":{"url":"http://h/a","method":"GET"}}`
	page.handle(event("Network.requestWillBeSent", request))
	worker.handle(event("Network.requestWillBeSent", request))
	net := store.Network(NetworkQuery{})
	if len(net.Entries) != 2 || net.Entries[0].Target != "" || net.Entries[1].Target != "worker-1" {
		t.Errorf("network: got %+v, want one request each from the page and worker-1", net.Entries)
	}
}
