package devserver

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// A service worker that waits for a debugger answers Runtime.enable only after
// it has been resumed (the fake holds the answer until then). Holding it paused until that answer made setup time out
// and Chrome start a second instance, which ran the install handler again.
func TestServiceWorkerIsResumedBeforeItsDomainsAreEnabled(t *testing.T) {
	fromBrowser, toClient := io.Pipe()
	fromClient, toBrowser := io.Pipe()
	client := cdp.NewPipeClient(fromBrowser, toBrowser)
	resumed := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		in := bufio.NewReader(fromClient)
		var pending []int64 // Runtime.enable calls held until the resume
		reply := func(id int64) bool {
			_, err := io.WriteString(toClient, `{"id":`+strconv.FormatInt(id, 10)+`,"result":{}}`+"\x00")
			return err == nil
		}
		wasResumed := false
		for {
			raw, err := in.ReadBytes(0)
			if err != nil {
				return
			}
			var cmd struct {
				ID     int64
				Method string
			}
			if json.Unmarshal(raw[:len(raw)-1], &cmd) != nil {
				return
			}
			switch {
			case cmd.Method == "Runtime.enable" && !wasResumed:
				pending = append(pending, cmd.ID)
				continue
			case cmd.Method == "Runtime.runIfWaitingForDebugger":
				wasResumed = true
				close(resumed)
			}
			if !reply(cmd.ID) {
				return
			}
			if wasResumed {
				for _, id := range pending {
					if !reply(id) {
						return
					}
				}
				pending = nil
			}
		}
	}()
	t.Cleanup(func() {
		_ = client.Close()
		_ = fromClient.Close()
		_ = toClient.Close()
		<-done
	})

	tr := &targetTracker{
		client: client, page: "page", store: telemetry.NewStore(), shared: true,
		children: map[string]*childTarget{}, counts: map[string]int{},
	}
	params, err := json.Marshal(map[string]any{
		"sessionId":          "sw-session",
		"waitingForDebugger": true,
		"targetInfo":         map[string]any{"type": "service_worker", "targetId": "sw", "url": "http://localhost/sw.js"},
	})
	if err != nil {
		t.Fatal(err)
	}
	tr.onAttached(context.Background(), cdp.Event{Method: "Target.attachedToTarget", Params: params})

	select {
	case <-resumed:
	default:
		t.Fatal("got a service worker still paused, want it resumed")
	}
	children := tr.list()
	if len(children) != 1 || children[0].collector == nil {
		t.Errorf("got children %+v, want one service worker with a collector", children)
	}
	if len(children) == 1 && children[0].collector != nil {
		children[0].collector.Stop()
	}
}
