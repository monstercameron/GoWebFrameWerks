package h

import (
	"context"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func TestWave2AllocElementsAndAttrs(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	noop := func() {}
	sigStr := rx.New("hello")
	sigInt := rx.New(42)
	sigBool := rx.New(true)
	list := rx.NewKeyedList([]int{1, 2, 3}, func(v int) int { return v })

	var sinkNode Node
	var sinkItem Item
	var sinkStr string

	cases := []struct {
		name      string
		fn        func()
		check     func(t *testing.T)
		maxAllocs float64
	}{
		{
			name:      "T",
			fn:        func() { sinkNode = T("hello") },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 1,
		},
		{
			name:      "Int",
			fn:        func() { sinkNode = Int(42) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 1,
		},
		{
			name:      "Float",
			fn:        func() { sinkNode = Float(3.14, 2) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 2,
		},
		{
			name:      "None",
			fn:        func() { sinkNode = None() },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 0,
		},
		{
			name:      "WhenItem/false_no_args",
			fn:        func() { sinkItem = WhenItem(false) },
			check:     func(t *testing.T) { assertNilItem(t, sinkItem) },
			maxAllocs: 0,
		},
		{
			name:      "WhenItem/false_with_attr",
			fn:        func() { sinkItem = WhenItem(false, ID("x")) },
			check:     func(t *testing.T) { assertNilItem(t, sinkItem) },
			maxAllocs: 2,
		},
		{
			name:      "RawHTML",
			fn:        func() { sinkNode = RawHTML(sanitize.TrustedHTML("<b>ok</b>")) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 1,
		},
		{
			name:      "Div/simple",
			fn:        func() { sinkNode = Div(ID("app"), T("hi")) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 4,
		},
		{
			name:      "Span/Aria_fast",
			fn:        func() { sinkNode = Span(Aria("label", "close"), T("x")) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 4,
		},
		{
			name:      "Span/Aria_custom",
			fn:        func() { sinkNode = Span(Aria("modal", "true"), T("x")) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 5,
		},
		{
			name:      "A/Href_clean",
			fn:        func() { sinkNode = A(Href("/dashboard"), T("Dashboard")) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 4,
		},
		{
			name:      "Button/Click",
			fn:        func() { sinkNode = Button(Type("button"), Click(noop), T("Save")) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 8,
		},
		{
			name:      "Fragment/2",
			fn:        func() { sinkNode = Fragment(T("a"), T("b")) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 4,
		},
		{
			name:      "Div/Items_flatten",
			fn:        func() { sinkNode = Div(Items(ID("a"), Role("main")), T("x")) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 9,
		},
		{
			name:      "Div/nested_3",
			fn:        func() { sinkNode = Div(Div(Span(T("leaf")))) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 8,
		},
		{
			name: "Card/10_items",
			fn: func() {
				sinkNode = Article(
					ID("card-1"),
					Role("region"),
					Header(H2(T("Title")), Span(T("Meta"))),
					P(T("Body text content")),
					Footer(
						A(Href("/details"), T("View")),
						Button(Type("button"), Click(noop), T("Edit")),
					),
				)
			},
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 29,
		},
		{
			name: "KeyString/string",
			fn:   func() { sinkStr = KeyString("abc") },
			check: func(t *testing.T) {
				if sinkStr != "abc" {
					t.Fatalf("got %q, want %q", sinkStr, "abc")
				}
			},
			maxAllocs: 1,
		},
		{
			name: "KeyString/int",
			fn:   func() { sinkStr = KeyString(123) },
			check: func(t *testing.T) {
				if sinkStr != "123" {
					t.Fatalf("got %q, want %q", sinkStr, "123")
				}
			},
			maxAllocs: 1,
		},
		{
			name: "KeyString/int64",
			fn:   func() { sinkStr = KeyString(int64(99)) },
			check: func(t *testing.T) {
				if sinkStr != "99" {
					t.Fatalf("got %q, want %q", sinkStr, "99")
				}
			},
			maxAllocs: 2,
		},
		{
			name:      "BindText",
			fn:        func() { sinkNode = BindText(sigStr.Get) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 3,
		},
		{
			name:      "BindInt",
			fn:        func() { sinkNode = BindInt(sigInt.Get) },
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 3,
		},
		{
			name: "If",
			fn: func() {
				sinkNode = If(sigBool.Get, func(context.Context) Node { return Span(T("yes")) })
			},
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 3,
		},
		{
			name: "For/descriptor",
			fn: func() {
				sinkNode = For(list, func(context.Context, rx.Read[int], rx.Read[int]) Node {
					return Li(T("row"))
				})
			},
			check:     func(t *testing.T) { assertNonNil(t, sinkNode) },
			maxAllocs: 4,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allocs := testing.AllocsPerRun(100, tc.fn)
			tc.check(t)
			t.Logf("%-26s: %.2f allocs/op (ceiling %.2f)", tc.name, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Errorf("%s allocs = %.2f, want <= %.2f", tc.name, allocs, tc.maxAllocs)
			}
		})
	}
}

func assertNonNil(t *testing.T, n Node) {
	t.Helper()
	if n == nil {
		t.Fatal("got nil node, want non-nil")
	}
}

func assertNilItem(t *testing.T, it Item) {
	t.Helper()
	if it != nil {
		t.Fatalf("got %#v, want nil", it)
	}
}

func TestWave2AllocTableTreeScaling(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	sizes := []int{10, 100, 1000}
	allocsPerRow := make(map[int]float64, len(sizes))

	for _, n := range sizes {
		var node Node
		allocs := testing.AllocsPerRun(20, func() {
			rows := make([]Item, n)
			for i := range n {
				rows[i] = Tr(
					ID("row-"+strconv.Itoa(i)),
					Td(Int(i)),
					Td(T("item")),
					Td(A(Href("/items/"+strconv.Itoa(i)), T("open"))),
				)
			}
			node = Table(Tbody(rows...))
		})
		if node == nil {
			t.Fatalf("Table(n=%d) returned nil", n)
		}
		apr := allocs / float64(n)
		allocsPerRow[n] = apr
		t.Logf("Table tree n=%4d: %.2f allocs/op (%.2f allocs/row)", n, allocs, apr)
	}

	if allocsPerRow[1000] > allocsPerRow[10]*1.5+2 {
		t.Errorf("Table tree allocs/row grew from %.2f (n=10) to %.2f (n=1000)", allocsPerRow[10], allocsPerRow[1000])
	}
}

func BenchmarkWave2H(b *testing.B) {
	noop := func() {}
	b.Run("T", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = T("hello")
		}
	})
	b.Run("Div/simple", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = Div(ID("app"), T("hi"))
		}
	})
	b.Run("Card/10_items", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = Article(
				ID("card-1"),
				Role("region"),
				Header(H2(T("Title")), Span(T("Meta"))),
				P(T("Body text content")),
				Footer(
					A(Href("/details"), T("View")),
					Button(Type("button"), Click(noop), T("Edit")),
				),
			)
		}
	})
	b.Run("WhenItem/false", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = WhenItem(false, ID("x"))
		}
	})
	b.Run("Items/flatten", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = Div(Items(ID("a"), Role("main")), T("x"))
		}
	})
	for _, n := range []int{10, 100, 1000} {
		b.Run("Table_"+strconv.Itoa(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				rows := make([]Item, n)
				for i := range n {
					rows[i] = Tr(
						Td(Int(i)),
						Td(T("item")),
						Td(A(Href("/items"), T("open"))),
					)
				}
				_ = Table(Tbody(rows...))
			}
		})
	}
}
