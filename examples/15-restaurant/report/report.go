// Package report aggregates closed bills into shift and end-of-day figures and
// filters, sorts and searches the transaction history.
package report

import (
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
)

// ServerTotals is one server's sales and tips.
type ServerTotals struct {
	Server string
	Bills  int
	Sales  money.Amount
	Tips   money.Amount
}

// Summary is the aggregate of a set of closed bills.
type Summary struct {
	Bills, Covers                            int
	Items, Discounts, NetExTax, Tax, Service money.Amount
	Total, Tips, Cash, Card, Voids, Comps    money.Amount
	Cat                                      [9]money.Amount
	Hour                                     [24]money.Amount
	Servers                                  []ServerTotals
	TurnSeconds                              int64
	Turns                                    int
}

// Aggregate sums the records with from <= Time < to (to 0 means no upper
// bound). Refunded records are excluded.
func Aggregate(recs []pos.Record, from, to int64) Summary {
	var s Summary
	byServer := map[string]*ServerTotals{}
	for _, r := range recs {
		if r.Refunded || r.Time < from || (to > 0 && r.Time >= to) {
			continue
		}
		s.Bills++
		s.Covers += r.Covers
		s.Items += r.Items
		s.Discounts += r.Discount
		s.NetExTax += r.NetExTax
		s.Tax += r.Tax
		s.Service += r.Service
		s.Total += r.Total
		s.Tips += r.Tip
		s.Cash += r.Cash
		s.Card += r.Card
		s.Voids += r.Voids
		s.Comps += r.Comps
		for i, c := range r.Cat {
			s.Cat[i] += c
		}
		s.Hour[(r.Time%86400)/3600] += r.Total
		if r.SeatedAt > 0 && r.Time > r.SeatedAt {
			s.TurnSeconds += r.Time - r.SeatedAt
			s.Turns++
		}
		st := byServer[r.Server]
		if st == nil {
			st = &ServerTotals{Server: r.Server}
			byServer[r.Server] = st
		}
		st.Bills++
		st.Sales += r.Total
		st.Tips += r.Tip
	}
	for _, st := range byServer {
		s.Servers = append(s.Servers, *st)
	}
	slices.SortFunc(s.Servers, func(a, b ServerTotals) int { return strings.Compare(a.Server, b.Server) })
	return s
}

// AvgCheck is the average billed total per bill.
func (s Summary) AvgCheck() money.Amount {
	if s.Bills == 0 {
		return 0
	}
	return s.Total.MulDiv(1, int64(s.Bills))
}

// AvgTurnMinutes is the average time a table was occupied.
func (s Summary) AvgTurnMinutes() int {
	if s.Turns == 0 {
		return 0
	}
	return int(s.TurnSeconds) / s.Turns / 60
}

// Collected is every tender taken, tips included.
func (s Summary) Collected() money.Amount { return s.Cash + s.Card }

// Difference is collected money minus what the bills say should have been
// collected (net sales + tax + service + tips). It is zero when the books
// reconcile to the cent.
func (s Summary) Difference() money.Amount {
	return s.Collected() - (s.NetExTax + s.Tax + s.Service + s.Tips)
}

// Column is a sortable history column.
type Column string

// History columns.
const (
	ByTime   Column = "time"
	ByID     Column = "id"
	ByTable  Column = "table"
	ByServer Column = "server"
	ByCovers Column = "covers"
	ByTotal  Column = "total"
	ByTip    Column = "tip"
)

// Query filters and sorts the history.
type Query struct {
	Text   string // matches bill number, table or server
	Server string
	Tender string // "cash", "card" or ""
	Sort   Column
	Desc   bool
}

// Apply returns the matching records ordered by the query.
func Apply(recs []pos.Record, q Query) []pos.Record {
	text := strings.ToLower(strings.TrimSpace(q.Text))
	text = strings.TrimPrefix(text, "#")
	out := make([]pos.Record, 0, len(recs))
	for _, r := range recs {
		if q.Server != "" && r.Server != q.Server {
			continue
		}
		switch q.Tender {
		case "cash":
			if r.Cash == 0 {
				continue
			}
		case "card":
			if r.Card == 0 {
				continue
			}
		}
		if text != "" && !strings.Contains(strings.ToLower(r.Table), text) &&
			!strings.Contains(strconv.Itoa(abs(r.ID)), text) && !strings.Contains(strings.ToLower(r.Server), text) {
			continue
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, q.order)
	return out
}

// order compares two records the way the query sorts them.
func (q Query) order(a, b pos.Record) int {
	c := compare(a, b, q.Sort)
	if q.Desc {
		return -c
	}
	return c
}

// Merge joins two lists that Apply already ordered by q into one ordered list, in time linear in
// their length. Records that compare equal keep a before b, so merging Apply(x, q) with
// Apply(y, q) gives the same list as Apply(append(x, y...), q). Merge does not filter.
func Merge(a, b []pos.Record, q Query) []pos.Record {
	out := make([]pos.Record, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if q.order(b[j], a[i]) < 0 {
			out = append(out, b[j])
			j++
			continue
		}
		out = append(out, a[i])
		i++
	}
	out = append(out, a[i:]...)
	return append(out, b[j:]...)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func compare(a, b pos.Record, col Column) int {
	cmp := func(x, y int64) int {
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}
	switch col {
	case ByID:
		return cmp(int64(abs(a.ID)), int64(abs(b.ID)))
	case ByTable:
		return strings.Compare(a.Table, b.Table)
	case ByServer:
		return strings.Compare(a.Server, b.Server)
	case ByCovers:
		return cmp(int64(a.Covers), int64(b.Covers))
	case ByTotal:
		return cmp(int64(a.Total), int64(b.Total))
	case ByTip:
		return cmp(int64(a.Tip), int64(b.Tip))
	}
	return cmp(a.Time, b.Time)
}
