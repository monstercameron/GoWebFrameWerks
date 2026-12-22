// Package measureapp is the fixture for the measured-rows browser test
// (tests/browser/virtual-measure.test.mjs): virtual lists of messages from one
// line to several screens tall, whose heights are only known once drawn.
package measureapp

import (
	"context"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

// Messages is the length of the list on every page but "/empty".
const Messages = 1200

// Message is one row. Its height follows from Words and the container width.
type Message struct {
	ID    int
	Words int
}

// Page is what the test drives.
type Page struct {
	List  *rx.KeyedList[int, Message]
	Ctrl  *virtual.ScrollController
	Show  *rx.Signal[bool]
	Width *rx.Signal[float64]
}

// words gives rows of very different lengths in a fixed, irregular order. IDs
// can be negative, for messages that are added before the first one.
func words(id int) int {
	x := uint32(id)*2654435761 + 12345
	x ^= x >> 13
	if x%23 == 0 {
		return 700
	}
	if x%5 == 0 {
		return 120 + int(x%97)
	}
	return 1 + int(x%31)
}

// NewMessage returns the message with the given ID.
func NewMessage(id int) Message { return Message{ID: id, Words: words(id)} }

// NewApp returns the fixture app. onPage receives the page that is drawn.
func NewApp(onPage func(*Page), opts ...app.Option) *app.App {
	mux := router.New()
	add := func(path string, count int, o virtual.Options, setup func(*Page)) {
		mux.Handle(path, func(ctx context.Context, _ *router.Context) h.Node {
			return page(ctx, onPage, count, o, setup)
		})
	}
	add("/", Messages, virtual.Options{Measure: true}, nil)
	add("/fixed", Messages, virtual.Options{}, nil)
	add("/chat", Messages, virtual.Options{Measure: true, StickToEnd: true}, func(p *Page) { p.Ctrl.ScrollToEnd() })
	add("/empty", 0, virtual.Options{Measure: true, StickToEnd: true}, nil)
	return app.New(mux, opts...)
}

var (
	frameStyle = css.Style(css.Width(css.Var("--width")))
	rowStyle   = css.Style(css.RawDecl("margin", "8px 12px"), css.RawDecl("font", "14px/1.45 sans-serif"))
)

func page(ctx context.Context, onPage func(*Page), count int, o virtual.Options, setup func(*Page)) h.Node {
	seed := make([]Message, count)
	for i := range seed {
		seed[i] = NewMessage(i)
	}
	p := &Page{
		List:  rx.NewKeyedList(seed, func(m Message) int { return m.ID }),
		Ctrl:  virtual.NewScrollController(),
		Show:  rx.New(true),
		Width: rx.New(700.0),
	}
	o.Height = css.Px(600)
	o.ItemHeight = 80
	o.Controller = p.Ctrl
	o.ContainerItems = []h.Item{h.ID("list")}
	onPage(p)
	return h.Main(frameStyle, css.BindPx("--width", p.Width.Get),
		h.If(p.Show.Get, func(ctx context.Context) h.Node {
			list := virtual.List(ctx, p.List, o, row)
			if setup != nil {
				setup(p)
			}
			return list
		}),
	)
}

func row(_ context.Context, m rx.Read[Message], _ rx.Read[int]) h.Node {
	id := m.Peek().ID
	return h.Article(
		rowStyle,
		h.Data("row", strconv.Itoa(id)),
		h.Text(func(t *rx.Track) string {
			return "#" + strconv.Itoa(id) + strings.Repeat(" lorem ipsum", m.Get(t).Words)
		}),
		h.Input(h.Type("text"), h.Data("input", strconv.Itoa(id)), h.Aria("label", "Reply")),
	)
}
