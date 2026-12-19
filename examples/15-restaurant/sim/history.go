package sim

import (
	"slices"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
)

// History generates n closed bills spread over the 90 days before the demo
// evening, priced under settings s with the real billing maths. The result is
// deterministic in seed and sorted by time.
func History(seed uint64, n int, m *menu.Catalog, s pos.Settings) []pos.Record {
	out := HistoryChunk(seed, 0, n, m, s)
	SortByTime(out)
	return out
}

// SortByTime orders records by closing time.
func SortByTime(out []pos.Record) {
	slices.SortStableFunc(out, func(a, b pos.Record) int {
		switch {
		case a.Time < b.Time:
			return -1
		case a.Time > b.Time:
			return 1
		}
		return 0
	})
}

// HistoryChunk generates bills number from+1 to to. Each bill depends only on
// the seed and its own number, so chunks can be generated in any order, in
// slices that yield to the browser between them, and concatenated.
func HistoryChunk(seed uint64, from, to int, m *menu.Catalog, s pos.Settings) []pos.Record {
	n := to - from
	byCat := make([][]menu.Item, len(menu.Categories))
	for _, it := range m.Items {
		i := slices.Index(menu.Categories, it.Cat)
		byCat[i] = append(byCat[i], it)
	}
	servers := []string{"s1", "s2", "s3", "b1"}
	tables := []string{"D1", "D2", "D3", "D4", "D5", "D6", "D7", "D8", "D9", "D10", "D11", "D12", "T1", "T2", "T3", "T4", "T5", "T6", "B1", "B2", "B3", "B4", "B5", "B6", "B7", "B8"}
	out := make([]pos.Record, 0, n)
	lines := make([]pos.BillLine, 0, 40)
	for id := from + 1; id <= to; id++ {
		rng := &Rand{S: seed ^ (uint64(id) * 0x9E3779B97F4A7C15)}
		day := int64(rng.Intn(90) + 1)
		var hour int
		if rng.Chance(25) {
			hour = rng.Range(12, 14)
		} else {
			hour = [...]int{17, 18, 19, 19, 20, 20, 21, 21, 22}[rng.Intn(9)]
		}
		at := pos.ServiceStart - 18*3600 - day*86400 + int64(hour)*3600 + int64(rng.Intn(3600))
		covers := [...]int{1, 2, 2, 2, 3, 4, 4, 5, 6, 8}[rng.Intn(10)]
		lines = lines[:0]
		add := func(cat menu.Category, seat int, qty int) {
			items := byCat[slices.Index(menu.Categories, cat)]
			it := items[rng.Intn(len(items))]
			price := it.Price
			for _, gid := range it.Groups {
				g := m.Groups[gid]
				price += g.Options[rng.Intn(len(g.Options))].Delta * money.Amount(rng.Intn(2)) // optional extras
			}
			bl := pos.BillLine{ID: len(lines) + 1, Class: it.Tax, Cat: slices.Index(menu.Categories, cat), Seat: seat,
				Listed: price * money.Amount(qty)}
			switch {
			case rng.Chance(1):
				bl.Void = true
			case rng.Chance(1):
				bl.Comp = true
			default:
				bl.Value = bl.Listed
			}
			lines = append(lines, bl)
		}
		for seat := 1; seat <= covers; seat++ {
			if rng.Chance(55) {
				add(menu.Starters, seat, 1)
			}
			add(menu.Mains, seat, 1)
			if rng.Chance(40) {
				add(menu.Desserts, seat, 1)
			}
			switch rng.Weighted(30, 25, 20, 25) {
			case 0:
				add(menu.Wines, seat, 1+rng.Intn(2))
			case 1:
				add(menu.Beers, seat, 1+rng.Intn(2))
			case 2:
				add(menu.Cocktails, seat, 1)
			default:
				add(menu.SoftDrinks, seat, 1)
			}
			if rng.Chance(30) {
				add(menu.Coffee, seat, 1)
			}
		}
		for k := 0; k < covers/2 && rng.Chance(60); k++ {
			add(menu.Sides, 0, 1)
		}
		disc := pos.Discount{}
		if rng.Chance(4) {
			disc = pos.Discount{Reason: "loyalty", Percent: money.BasisPoints(500 * (1 + rng.Intn(3)))}
		}
		t := pos.ComputeTotals(s, covers, lines, disc)
		rec := t.Record(s)
		pct := [...]int{0, 10, 15, 18, 20, 25}[rng.Weighted(5, 10, 25, 30, 20, 10)]
		rec.Tip = pos.TipAmount(t.TipBase, pct)
		collected := rec.Total + rec.Tip
		if rng.Chance(30) {
			rec.Cash = collected
		} else {
			rec.Card = collected
		}
		dur := int64(rng.Range(40, 115)) * 60
		rec.ID, rec.Time, rec.SeatedAt = -id, at+dur, at // negative IDs: history never collides with live records
		rec.Table, rec.Covers = tables[rng.Intn(len(tables))], covers
		rec.Server = servers[rng.Intn(len(servers))]
		out = append(out, rec)
	}
	return out
}
