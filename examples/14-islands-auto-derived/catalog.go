// Package catalog provides example 14: a 2,000-item product catalogue
// demonstrating GoWebFrameWerks v1.3 features working together: app.ModeAuto,
// //fw:island + app.NewIslandRegistry/MountIslands, rx.NewDerivedList
// (Filter + Compare + Deps), rx.Transition with rx.IsPending, h.Static, and
// virtual.List.
package catalog

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	// ProductCount is the default number of generated catalogue products.
	ProductCount = 2000
	// CartIslandName is the registered data-fw-island identifier for the cart counter.
	CartIslandName = "cart-counter"
)

// SortOption identifies the active sort order for the derived product list.
type SortOption string

const (
	// SortNameAsc sorts products alphabetically by name, then by ID.
	SortNameAsc SortOption = "name-asc"
	// SortPriceAsc sorts products by ascending price, then by ID.
	SortPriceAsc SortOption = "price-asc"
	// SortPriceDesc sorts products by descending price, then by ID.
	SortPriceDesc SortOption = "price-desc"
	// SortRatingDesc sorts products by descending rating, then by ID.
	SortRatingDesc SortOption = "rating-desc"
)

// Product represents a single item in the catalogue.
type Product struct {
	ID         int
	SKU        string
	Name       string
	Category   string
	PriceCents int
	Rating     int // Tenths of a star, e.g. 45 == 4.5.
}

var (
	productCategories = [...]string{
		"Audio",
		"Keyboards",
		"Monitors",
		"Lighting",
		"Storage",
		"Networking",
		"Accessories",
		"Chairs",
	}
	productAdjectives = [...]string{
		"Compact",
		"Studio",
		"Wireless",
		"Mechanical",
		"Ergonomic",
		"Portable",
		"Precision",
		"Acoustic",
		"Modular",
		"Travel",
	}
	productNouns = [...]string{
		"Deck",
		"Dock",
		"Stand",
		"Hub",
		"Controller",
		"Lamp",
		"Mixer",
		"Drive",
		"Switch",
		"Monitor",
	}
)

// GenerateProducts builds count deterministic catalogue items without PRNG or fmt bloat.
func GenerateProducts(count int) []Product {
	if count <= 0 {
		return nil
	}
	items := make([]Product, count)
	for i := range count {
		id := i + 1
		cat := productCategories[i%len(productCategories)]
		adj := productAdjectives[(i*3+i/len(productCategories))%len(productAdjectives)]
		noun := productNouns[(i*7+i/len(productAdjectives))%len(productNouns)]
		priceCents := 999 + ((i*137)%490)*100
		rating := 30 + ((i * 19) % 21) // 3.0 .. 5.0
		items[i] = Product{
			ID:         id,
			SKU:        "FW-" + pad4(id),
			Name:       adj + " " + noun + " " + strconv.Itoa(id),
			Category:   cat,
			PriceCents: priceCents,
			Rating:     rating,
		}
	}
	return items
}

func pad4(n int) string {
	s := strconv.Itoa(n)
	switch len(s) {
	case 1:
		return "000" + s
	case 2:
		return "00" + s
	case 3:
		return "0" + s
	default:
		return s
	}
}

// FormatPrice formats a price in cents as a dollar string (for example 1299 -> "$12.99").
func FormatPrice(cents int) string {
	neg := cents < 0
	if neg {
		cents = -cents
	}
	dollars := cents / 100
	rem := cents % 100
	remStr := strconv.Itoa(rem)
	if rem < 10 {
		remStr = "0" + remStr
	}
	if neg {
		return "-$" + strconv.Itoa(dollars) + "." + remStr
	}
	return "$" + strconv.Itoa(dollars) + "." + remStr
}

// FormatRating formats a rating stored in tenths as a decimal string (for example 45 -> "4.5").
func FormatRating(tenths int) string {
	return strconv.Itoa(tenths/10) + "." + strconv.Itoa(tenths%10)
}

func normalizeQuery(q string) string {
	return strings.ToLower(strings.TrimSpace(q))
}

// MatchesQuery reports whether p matches the lowercased, trimmed search query.
func MatchesQuery(p Product, normalizedQuery string) bool {
	if normalizedQuery == "" {
		return true
	}
	return strings.Contains(strings.ToLower(p.Name), normalizedQuery) ||
		strings.Contains(strings.ToLower(p.Category), normalizedQuery) ||
		strings.Contains(strings.ToLower(p.SKU), normalizedQuery)
}

// CompareProducts orders a and b according to sortBy with ID as a deterministic tie-breaker.
func CompareProducts(sortBy SortOption, a, b Product) int {
	var c int
	switch sortBy {
	case SortPriceAsc:
		c = cmp.Compare(a.PriceCents, b.PriceCents)
	case SortPriceDesc:
		c = cmp.Compare(b.PriceCents, a.PriceCents)
	case SortRatingDesc:
		c = cmp.Compare(b.Rating, a.Rating)
	default:
		c = cmp.Compare(a.Name, b.Name)
	}
	if c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

// ReferenceFilterSort computes the filtered and sorted slice directly with slices.SortStableFunc.
func ReferenceFilterSort(products []Product, query string, sortBy SortOption) []Product {
	q := normalizeQuery(query)
	out := make([]Product, 0, len(products))
	for _, p := range products {
		if MatchesQuery(p, q) {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b Product) int {
		return CompareProducts(sortBy, a, b)
	})
	return out
}

// ParseCartInitial parses an island props string such as "initial=3" or "3"
// into a non-negative initial cart item count.
func ParseCartInitial(props string) int {
	raw := strings.TrimSpace(props)
	if raw == "" {
		return 0
	}
	for _, part := range strings.Split(raw, "&") {
		kv := strings.TrimSpace(part)
		if after, ok := strings.CutPrefix(kv, "initial="); ok {
			raw = strings.TrimSpace(after)
			break
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// CatalogState holds the reactive source list, transition-driven filter/sort
// controls, pending transition state, and the single rx.NewDerivedList view.
type CatalogState struct {
	Source     *rx.KeyedList[int, Product]
	Derived    *rx.KeyedList[int, Product]
	InputQuery *rx.Signal[string]
	Query      *rx.Signal[string]
	SortBy     *rx.Signal[SortOption]
	Pending    rx.Read[bool]
}

// ParseSortOption validates and normalizes a raw sort query value, defaulting to SortNameAsc.
func ParseSortOption(raw string) SortOption {
	switch SortOption(strings.TrimSpace(raw)) {
	case SortPriceAsc:
		return SortPriceAsc
	case SortPriceDesc:
		return SortPriceDesc
	case SortRatingDesc:
		return SortRatingDesc
	default:
		return SortNameAsc
	}
}

// NewCatalogState creates a CatalogState populated with items and wired to a
// single rx.NewDerivedList using Filter, Compare, and Deps.
func NewCatalogState(ctx context.Context, items []Product) *CatalogState {
	return NewCatalogStateWithInitial(ctx, items, "", SortNameAsc)
}

// NewCatalogStateWithInitial creates a CatalogState initialized synchronously
// with the given query and sort option (used for SSR and Auto-mode server renders).
func NewCatalogStateWithInitial(ctx context.Context, items []Product, initialQuery string, initialSort SortOption) *CatalogState {
	sortOpt := ParseSortOption(string(initialSort))
	source := rx.NewKeyedList(items, func(p Product) int { return p.ID })
	inputQuery := rx.New(initialQuery)
	query := rx.New(initialQuery)
	sortBy := rx.New(sortOpt)

	derived := rx.NewDerivedList(ctx, source, rx.DerivedListOptions[Product]{
		Filter: func(p Product) bool {
			return MatchesQuery(p, normalizeQuery(query.Peek()))
		},
		Compare: func(a, b Product) int {
			return CompareProducts(sortBy.Peek(), a, b)
		},
		Deps: func(t *rx.Track) {
			_ = query.Get(t)
			_ = sortBy.Get(t)
		},
	})

	return &CatalogState{
		Source:     source,
		Derived:    derived,
		InputQuery: inputQuery,
		Query:      query,
		SortBy:     sortBy,
		Pending:    rx.IsPending(ctx),
	}
}

// SetQuery updates the input box synchronously and commits the derived-list
// query inside rx.Transition so urgent typing never blocks on filtering/sorting.
func (s *CatalogState) SetQuery(ctx context.Context, q string) {
	if s == nil {
		return
	}
	s.InputQuery.Set(q)
	rx.Transition(ctx, func() {
		s.Query.Set(q)
	})
}

// SetSort updates the active sort option synchronously.
// TODO(rx): route SetSort through rx.Transition once fix/transition-lost-update
// stops earlier queued transitions from being dropped in the same scope.
func (s *CatalogState) SetSort(opt SortOption) {
	if s == nil {
		return
	}
	s.SortBy.Set(ParseSortOption(string(opt)))
}
