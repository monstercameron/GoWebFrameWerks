//go:build js && wasm

package main

import (
	"context"
	"strconv"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type scrollRow struct {
	ID int
}

// scrollSection mounts an outer scroll container that holds a tall spacer and an
// inner transcript container whose rows grow reactively. The page is made taller
// than the viewport so window.scrollY can be observed alongside both containers.
func scrollSection(ctx context.Context) h.Node {
	var inner h.ElRef
	var outer h.ElRef
	rows := rx.NewKeyedListEqual(
		[]scrollRow{{ID: 1}, {ID: 2}, {ID: 3}},
		func(r scrollRow) string { return strconv.Itoa(r.ID) },
		func(x, y scrollRow) bool { return x == y },
	)
	next := 4
	metrics := rx.New("")
	outerMetrics := rx.New("")

	appendRow := func() {
		rows.Append(scrollRow{ID: next})
		next++
	}
	atBottom := func() bool {
		return inner.ScrollTop()+inner.ClientHeight() >= inner.ScrollHeight()-1
	}

	return h.Section(
		h.TestID("sec-scroll"),
		css.Style(css.Margin("1200px 0 0"), css.PaddingBottom(css.Px(1200))),
		h.Button(h.TestID("scroll-append"), h.T("Append"), h.Click(appendRow)),
		h.Button(h.TestID("scroll-follow"), h.T("Append and follow"), h.Click(func() {
			follow := atBottom()
			appendRow()
			rx.Flush(ctx)
			if follow {
				inner.SetScrollTop(inner.ScrollHeight())
			}
		})),
		h.Button(h.TestID("scroll-to-end"), h.T("Scroll inner to end"), h.Click(func() {
			inner.SetScrollTop(inner.ScrollHeight())
		})),
		h.Button(h.TestID("scroll-to-top"), h.T("Scroll inner to top"), h.Click(func() {
			inner.SetScrollTop(0)
		})),
		h.Button(h.TestID("scroll-read"), h.T("Read metrics"), h.Click(func() {
			metrics.Set(floatStr(inner.ScrollTop()) + "|" + floatStr(inner.ClientHeight()) + "|" + floatStr(inner.ScrollHeight()))
			outerMetrics.Set(floatStr(outer.ScrollTop()) + "|" + floatStr(outer.ClientHeight()) + "|" + floatStr(outer.ScrollHeight()))
		})),
		h.Span(h.TestID("scroll-metrics"), h.Text(metrics.Get)),
		h.Span(h.TestID("scroll-outer-metrics"), h.Text(outerMetrics.Get)),
		h.Div(
			h.TestID("scroll-outer"),
			h.Ref(&outer),
			css.Style(css.Overflow("auto"), css.Height(css.Px(160)), css.Border("1px solid #888")),
			h.Div(css.Style(css.Height(css.Px(40))), h.T("outer lead")),
			h.Div(
				h.TestID("scroll-inner"),
				h.Ref(&inner),
				css.Style(css.Overflow("auto"), css.Height(css.Px(100)), css.Border("1px solid #444")),
				h.For(rows, func(_ context.Context, row rx.Read[scrollRow], _ rx.Read[int]) h.Node {
					id := row.Peek().ID
					return h.Div(css.Style(css.Height(css.Px(30))), h.T("row "+strconv.Itoa(id)))
				}),
			),
			h.Div(css.Style(css.Height(css.Px(400))), h.T("outer tail")),
		),
	)
}

func floatStr(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

type streamMsg struct {
	Seq  int    `json:"seq"`
	Text string `json:"text"`
}

var streamReg = rpc.NewRegistry()

// streamDefs maps a test mode to the server procedure that exercises it.
var streamDefs = map[string]*rpc.StreamDef[struct{}, streamMsg]{
	"split": rpc.Stream[struct{}, streamMsg](streamReg, "stream.split"),
	"slow":  rpc.Stream[struct{}, streamMsg](streamReg, "stream.slow"),
	"hold":  rpc.Stream[struct{}, streamMsg](streamReg, "stream.hold"),
	"eof":   rpc.Stream[struct{}, streamMsg](streamReg, "stream.eof"),
	"dup":   rpc.Stream[struct{}, streamMsg](streamReg, "stream.dup"),
	"flood": rpc.Stream[struct{}, streamMsg](streamReg, "stream.flood"),
}

// logStream appends one record to window.__streamLog so a test can observe
// callbacks that run after the subscribing component's owner is disposed.
func logStream(kind, detail string) {
	log := js.Global().Get("__streamLog")
	if log.IsUndefined() {
		log = js.Global().Get("Array").New()
		js.Global().Set("__streamLog", log)
	}
	log.Call("push", kind+"|"+detail)
}

// streamSection subscribes to a stream while its branch of h.If is mounted, so
// that hiding the branch disposes the owner whose context the subscription uses.
func streamSection(_ context.Context) h.Node {
	active := rx.New(false)
	mode := rx.New("")
	var cancelSub func()
	start := func(m string) func() {
		return func() {
			mode.Set(m)
			active.Set(true)
		}
	}
	return h.Section(
		h.TestID("sec-stream"),
		h.Button(h.TestID("stream-split"), h.T("Split"), h.Click(start("split"))),
		h.Button(h.TestID("stream-slow"), h.T("Slow"), h.Click(start("slow"))),
		h.Button(h.TestID("stream-hold"), h.T("Hold"), h.Click(start("hold"))),
		h.Button(h.TestID("stream-eof"), h.T("EOF"), h.Click(start("eof"))),
		h.Button(h.TestID("stream-dup"), h.T("Dup"), h.Click(start("dup"))),
		h.Button(h.TestID("stream-dup-plain"), h.T("Dup plain"), h.Click(start("dupplain"))),
		h.Button(h.TestID("stream-flood"), h.T("Flood"), h.Click(start("flood"))),
		h.Button(h.TestID("stream-flood-cb"), h.T("Flood cb"), h.Click(start("floodcb"))),
		h.Button(h.TestID("stream-cancel"), h.T("Cancel"), h.Click(func() {
			if cancelSub != nil {
				cancelSub()
			}
		})),
		h.Button(h.TestID("stream-dispose"), h.T("Dispose"), h.Click(func() { active.Set(false) })),
		h.If(active.Get, func(cctx context.Context) h.Node {
			m := mode.Peek()
			slow := m == "slow"
			def := streamDefs[m]
			var opts []rpc.SubscribeOption
			switch m {
			case "dup":
				// Wasm never reconnects, so this only drops repeated ids.
				opts = append(opts, rpc.ResumeFromCursor())
			case "dupplain":
				def = streamDefs["dup"]
			case "floodcb":
				def = streamDefs["flood"]
			}
			opts = append(opts, rpc.OnDone(func(r rpc.StreamResult) { logStream("done", r.Outcome.String()) }))
			cancelSub = def.SubscribeWith(cctx, struct{}{},
				func(v streamMsg) {
					if slow {
						time.Sleep(15 * time.Millisecond)
					}
					logStream("msg", strconv.Itoa(v.Seq)+":"+v.Text)
					if m == "floodcb" && v.Seq == 3 {
						cancelSub()
					}
				},
				func(err error) { logStream("err", err.Error()) },
				opts...,
			)
			return h.Span(h.TestID("stream-mounted"), h.T("subscribed "+m))
		}),
	)
}
