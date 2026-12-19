//go:build !js || !wasm

package testkit_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

// exampleTB adapts testing.TB for runnable godoc examples outside a *testing.T.
type exampleTB struct {
	testing.TB
	cleanups []func()
}

func (e *exampleTB) Helper() {}
func (e *exampleTB) Cleanup(fn func()) {
	e.cleanups = append(e.cleanups, fn)
}
func (e *exampleTB) Errorf(format string, args ...any) { panic(fmt.Sprintf(format, args...)) }
func (e *exampleTB) Fatalf(format string, args ...any) { panic(fmt.Sprintf(format, args...)) }
func (e *exampleTB) FailNow()                          { panic("testkit example failed") }
func (e *exampleTB) runCleanups() {
	for i := len(e.cleanups) - 1; i >= 0; i-- {
		e.cleanups[i]()
	}
}

func ExampleNew() {
	tb := &exampleTB{}
	defer tb.runCleanups()

	env := testkit.New(tb, testkit.WithLocale("en"))
	start := env.Clock().Now()
	env.Clock().Advance(5 * time.Second)
	fmt.Println(env.Clock().Now().Sub(start))

	env.Storage().RawSet(storage.AreaLocal, "theme", "dark")
	theme, ok := env.Storage().RawGet(storage.AreaLocal, "theme")
	fmt.Println(theme, ok)
	// Output:
	// 5s
	// dark true
}

func ExampleMount() {
	tb := &exampleTB{}
	defer tb.runCleanups()

	dom := testkit.Mount(tb, func(_ context.Context) h.Node {
		count := rx.New(0)
		return h.Div(
			h.P(h.Attr("data-testid", "count"), h.TextInt(count.Get)),
			h.Button(
				h.T("Increment"),
				h.Click(func() {
					count.Update(func(v int) int { return v + 1 })
				}),
			),
		)
	})

	fmt.Println(dom.ByTestID("count").Text())
	dom.ByRole("button", "Increment").Click()
	fmt.Println(dom.ByTestID("count").Text())
	// Output:
	// 0
	// 1
}
