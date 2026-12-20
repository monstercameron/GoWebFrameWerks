// Package pos is the pure-Go domain core of the restaurant point of sale:
// the floor, orders, kitchen tickets, bills, payments and closed-bill
// records. It has no DOM and no framework dependency, so every rule is unit
// tested natively. All money is integer minor units.
package pos

import (
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
)

// Error is a domain rule violation. Code is a stable key the UI translates
// ("err." + Code).
type Error struct{ Code string }

// Error implements error.
func (e *Error) Error() string { return e.Code }

func fail(code string) error { return &Error{Code: code} }

// Role is a staff permission level.
type Role string

// Staff roles.
const (
	Server    Role = "server"
	Bartender Role = "bartender"
	Manager   Role = "manager"
)

// Staff is a member of the team.
type Staff struct {
	ID   string
	Name string
	Role Role
}

// Status is the live state of a table.
type Status uint8

// Table statuses in the order a party moves through them.
const (
	Free Status = iota
	Reserved
	Seated
	Ordering
	Waiting
	Eating
	BillRequested
	Paid
	NeedsCleaning
)

// Statuses lists every status for legends and tests.
var Statuses = []Status{Free, Reserved, Seated, Ordering, Waiting, Eating, BillRequested, Paid, NeedsCleaning}

// Key returns the stable translation key suffix of a status.
func (s Status) Key() string {
	return [...]string{"free", "reserved", "seated", "ordering", "waiting", "eating", "bill", "paid", "cleaning"}[s]
}

// Shape is the footprint of a table on the floor plan.
type Shape string

// Table shapes.
const (
	Round  Shape = "round"
	Square Shape = "square"
	Rect   Shape = "rect"
	Stool  Shape = "stool"
)

// Section is an area of the restaurant.
type Section string

// Floor sections.
const (
	Dining  Section = "dining"
	Terrace Section = "terrace"
	BarArea Section = "bar"
)

// Sections lists every section in display order.
var Sections = []Section{Dining, Terrace, BarArea}

// Table is one table on the floor plan.
type Table struct {
	ID        int
	Name      string
	Section   Section
	Shape     Shape
	BaseSeats int
	Seats     int
	// X, Y, W, H place the table on the section's grid (in cells).
	X, Y, W, H  int
	Status      Status
	Covers      int
	Server      string
	Guest       string
	SeatedAt    int64
	Order       int
	MergedInto  int
	Reservation int
	Rev         uint64
}

// WaitEntry is a party on the waitlist.
type WaitEntry struct {
	ID    int
	Name  string
	Size  int
	Since int64
	Quote int // quoted wait in minutes
	Rev   uint64
}

// Reservation is a booking.
type Reservation struct {
	ID    int
	Name  string
	Size  int
	At    int64
	Phone string
	Note  string
	Table int
	Done  bool
	Rev   uint64
}

// LineState is where an order line is in its life.
type LineState uint8

// Line states.
const (
	LineDraft LineState = iota
	LineHeld
	LineFired
	LineReady
	LineVoid
)

// Line is one ordered item.
type Line struct {
	ID     int
	Item   string
	Qty    int
	Seat   int // 0 is shared
	Course int
	Sel    []menu.Sel
	Note   string
	Unit   money.Amount
	State  LineState
	Comp   bool
	Reason string
	Ticket int
}

// Value is the billable value of the line: zero for voids and comps.
func (l Line) Value() money.Amount {
	if l.State == LineVoid || l.Comp {
		return 0
	}
	return l.Unit * money.Amount(l.Qty)
}

// Discount reduces the whole bill.
type Discount struct {
	Reason  string
	Percent money.BasisPoints
	Fixed   money.Amount
}

// Split describes how a bill is divided into checks.
type Split struct {
	Mode   string // whole, seat, even, items
	N      int
	Groups [][]int // item mode: line IDs per check
}

// Tender is a way to pay.
type Tender string

// Tenders.
const (
	Cash Tender = "cash"
	Card Tender = "card"
)

// Payment is money taken against one check.
type Payment struct {
	ID       int
	Check    int
	Tender   Tender
	Applied  money.Amount
	Tip      money.Amount
	Tendered money.Amount
	Change   money.Amount
	Ref      string
	At       int64
	Refunded bool
}

// Order is everything a party has ordered at a table.
type Order struct {
	ID          int
	Table       int
	TableName   string
	Server      string
	Covers      int
	Opened      int64
	Lines       []Line
	Note        string
	NextLine    int
	Hold        bool // hold courses after the first until fired
	FiredCourse int
	Discount    Discount
	Billing     bool
	Split       Split
	Payments    []Payment
	Paid        bool
	Record      int
	Rev         uint64
}

// TLine is one line on a kitchen ticket.
type TLine struct {
	Line int
	Item string
	Qty  int
	Seat int
	Sel  []menu.Sel
	Note string
	Void bool
}

// Ticket is a production slip routed to a station.
type Ticket struct {
	ID        int
	Order     int
	Table     int
	TableName string
	Station   menu.Station
	Course    int
	Lines     []TLine
	Fired     int64
	Done      bool
	DoneAt    int64
	Rev       uint64
}

// Settings configures money rules.
type Settings struct {
	Currency         string
	TaxInclusive     bool
	FoodRate         money.BasisPoints
	AlcoholRate      money.BasisPoints
	ServiceRate      money.BasisPoints
	ServiceMinCovers int // service charge applies from this party size (0 disables)
	TipPresets       []int
	TipOnTotal       bool // tip percentages apply to the total instead of the pre-tax subtotal
}

// DefaultSettings returns US-style settings: tax added at the till.
func DefaultSettings() Settings {
	return Settings{Currency: "USD", FoodRate: 800, AlcoholRate: 1000, ServiceRate: 1800, ServiceMinCovers: 6, TipPresets: []int{15, 18, 20, 25}}
}

// Record is a closed bill, flat for fast aggregation of thousands.
type Record struct {
	ID       int
	Time     int64
	Table    string
	Server   string
	Covers   int
	SeatedAt int64
	Items    money.Amount // billable listed value of lines
	Discount money.Amount
	NetExTax money.Amount
	Tax      money.Amount
	Service  money.Amount
	Total    money.Amount // NetExTax + Tax + Service
	Tip      money.Amount
	Cash     money.Amount // collected in cash, tips included, change excluded
	Card     money.Amount
	Cat      [9]money.Amount // listed sales per menu.Categories index
	Voids    money.Amount
	Comps    money.Amount
	Refunded bool
}

// Collected is the money taken for the bill, tips included.
func (r Record) Collected() money.Amount { return r.Cash + r.Card }

// Consistent reports whether the record's figures reconcile to the cent.
func (r Record) Consistent() bool {
	var cat money.Amount
	for _, c := range r.Cat {
		cat += c
	}
	return cat == r.Items &&
		r.NetExTax+r.Tax+r.Service == r.Total &&
		r.Total+r.Tip == r.Cash+r.Card
}

// Refund is a bill that was reopened and its money returned.
type Refund struct {
	Record Record
	Reason string
	At     int64
}

// World is the whole mutable restaurant state.
type World struct {
	Now      int64
	Settings Settings
	Staff    []Staff
	Tables   []Table
	Wait     []WaitEntry
	Res      []Reservation
	Orders   map[int]*Order
	Tickets  []Ticket
	SoldOut  map[string]bool
	Closed   []Record
	Refunds  []Refund
	Next     Counters
	Rev      uint64

	// Changes records what mutations touched since the last consumer reset.
	// It is not persisted.
	Changes Changes

	// Menu is not persisted; set it after loading a snapshot.
	Menu *menu.Catalog `json:"-"`
}

// Counters hands out entity IDs.
type Counters struct{ Order, Ticket, Payment, Wait, Res, Record int }

// Table returns the index of a table by ID, or -1.
func (w *World) tableIdx(id int) int {
	// Table IDs are their position plus one on every floor this app builds, so
	// the common lookup is one comparison.
	if i := id - 1; i >= 0 && i < len(w.Tables) && w.Tables[i].ID == id {
		return i
	}
	for i := range w.Tables {
		if w.Tables[i].ID == id {
			return i
		}
	}
	return -1
}

// TableByID returns a copy of the table.
func (w *World) TableByID(id int) (Table, bool) {
	if i := w.tableIdx(id); i >= 0 {
		return w.Tables[i], true
	}
	return Table{}, false
}

// StaffByID returns the staff member.
func (w *World) StaffByID(id string) Staff {
	for _, s := range w.Staff {
		if s.ID == id {
			return s
		}
	}
	return Staff{ID: id, Name: id}
}

// IsCode reports whether err is a domain error with the given code.
func IsCode(err error, code string) bool {
	e, ok := err.(*Error)
	return ok && e.Code == code
}

// TableIndex returns the position of the table with the given ID in
// World.Tables, or -1.
func (w *World) TableIndex(id int) int { return w.tableIdx(id) }
