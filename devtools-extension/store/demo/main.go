//go:build js && wasm

// Command demo is the small shop page in the Chrome Web Store screenshots. Build it with
// -tags fwdev; scripts/store-images.mjs does.
package main

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type item struct {
	ID    int
	Name  string
	Cents int
}

func main() {
	_ = app.Mount("#app", shop)
}

func price(cents int) string {
	return "$" + strconv.FormatFloat(float64(cents)/100, 'f', 2, 64)
}

func shop(ctx context.Context) h.Node {
	rx.DevName(ctx, "Shop")
	items := rx.NewKeyedList([]item{{1, "Coffee beans", 1450}, {2, "Paper filters", 390}, {3, "Glass kettle", 3825}},
		func(i item) int { return i.ID })
	count := rx.New(0).DevKey("cart.count")
	total := rx.New(0).DevKey("cart.total")
	coupon := rx.New("").DevKey("cart.coupon")
	add := func(i item) {
		count.Set(count.Peek() + 1)
		total.Set(total.Peek() + i.Cents)
		devtools.Break("cart.add", devtools.Str("item", i.Name), devtools.Int("total", total.Peek()))
		devtools.Probe("cart.add", devtools.Str("item", i.Name), devtools.Int("count", count.Peek()))
	}
	return h.Main(
		h.H1(h.T("Corner shop")),
		h.Ul(h.For(items, func(rowCtx context.Context, it rx.Read[item], _ rx.Read[int]) h.Node {
			rx.DevName(rowCtx, "ProductRow")
			return h.Li(
				h.Span(h.Text(func(t *rx.Track) string { return it.Get(t).Name })),
				h.Span(h.Text(func(t *rx.Track) string { return price(it.Get(t).Cents) })),
				h.Button(h.Type("button"), h.Click(func() { add(it.Get(rx.Untracked())) }), h.T("Add")),
			)
		})),
		h.If(rx.Const(true), func(ctx context.Context) h.Node {
			rx.DevName(ctx, "CartSummary")
			rx.Effect(ctx, func(_ context.Context, t *rx.Track) { _ = coupon.Get(t) })
			return h.Section(
				h.H2(h.T("Cart")),
				h.P(h.Text(func(t *rx.Track) string { return strconv.Itoa(count.Get(t)) + " items" })),
				h.P(h.Text(func(t *rx.Track) string { return "Total " + price(total.Get(t)) })),
			)
		}),
	)
}
