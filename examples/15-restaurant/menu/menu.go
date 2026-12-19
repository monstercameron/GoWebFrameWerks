// Package menu holds the restaurant menu: items, modifier groups with rules,
// allergen and dietary tags, translated names and search.
package menu

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
)

// Category groups items on the menu.
type Category string

// Menu categories in display order.
const (
	Starters   Category = "starters"
	Mains      Category = "mains"
	Desserts   Category = "desserts"
	Sides      Category = "sides"
	Wines      Category = "wines"
	Beers      Category = "beers"
	Cocktails  Category = "cocktails"
	SoftDrinks Category = "soft"
	Coffee     Category = "coffee"
)

// Categories lists every category in display order.
var Categories = []Category{Starters, Mains, Desserts, Sides, Wines, Beers, Cocktails, SoftDrinks, Coffee}

// Station is the production area a ticket is routed to.
type Station string

// Production stations.
const (
	Kitchen Station = "kitchen"
	Bar     Station = "bar"
)

// TaxClass selects the tax rate that applies to an item.
type TaxClass uint8

// Tax classes. Alcohol carries its own rate.
const (
	TaxFood TaxClass = iota
	TaxAlcohol
)

// Text is a string in each supported language.
type Text struct{ En, Es, Ar string }

// In returns the text for a locale, falling back to English.
func (t Text) In(locale string) string {
	switch locale {
	case "es":
		return t.Es
	case "ar":
		return t.Ar
	}
	return t.En
}

func text(s string) Text {
	p := strings.Split(s, "|")
	for len(p) < 3 {
		p = append(p, p[0])
	}
	return Text{En: p[0], Es: p[1], Ar: p[2]}
}

// Option is one choice inside a modifier group.
type Option struct {
	ID    string
	Name  Text
	Delta money.Amount
}

// Group is a modifier group with selection rules.
type Group struct {
	ID   string
	Name Text
	// Min and Max bound how many options must be chosen. Min 1, Max 1 is a
	// required single choice; Min 0, Max n is an optional multi choice.
	Min, Max int
	Options  []Option
}

// Required reports whether at least one option must be chosen.
func (g Group) Required() bool { return g.Min > 0 }

// Item is one thing on the menu.
type Item struct {
	ID        string
	Cat       Category
	Name      Text
	Desc      Text
	Price     money.Amount
	Station   Station
	Tax       TaxClass
	Course    int // 0 serves immediately (drinks); 1 starters, 2 mains, 3 desserts
	Allergens []string
	Diets     []string
	Groups    []string
}

// Sel is a chosen option in a modifier group.
type Sel struct{ Group, Option string }

// Catalog is an immutable menu.
type Catalog struct {
	Items  []Item
	Groups map[string]Group
	byID   map[string]int
}

// Item returns the item with id.
func (c *Catalog) Item(id string) (Item, bool) {
	i, ok := c.byID[id]
	if !ok {
		return Item{}, false
	}
	return c.Items[i], true
}

// InCategory returns the items of a category in menu order.
func (c *Catalog) InCategory(cat Category) []Item {
	var out []Item
	for _, it := range c.Items {
		if it.Cat == cat {
			out = append(out, it)
		}
	}
	return out
}

// Validate checks selections against the item's group rules and returns the
// ID of the first violated group, or "" when the selection is valid.
func (c *Catalog) Validate(it Item, sel []Sel) string {
	for _, gid := range it.Groups {
		g := c.Groups[gid]
		n := 0
		for _, s := range sel {
			if s.Group == gid {
				n++
			}
		}
		if n < g.Min || n > g.Max {
			return gid
		}
	}
	return ""
}

// Price returns the unit price of an item with the given selections.
func (c *Catalog) Price(it Item, sel []Sel) money.Amount {
	p := it.Price
	for _, s := range sel {
		for _, o := range c.Groups[s.Group].Options {
			if o.ID == s.Option {
				p += o.Delta
			}
		}
	}
	return p
}

// Label describes selections for kitchen tickets in the given locale.
func (c *Catalog) Label(sel []Sel, locale string) string {
	var b strings.Builder
	for _, s := range sel {
		for _, o := range c.Groups[s.Group].Options {
			if o.ID == s.Option {
				if b.Len() > 0 {
					b.WriteString(", ")
				}
				b.WriteString(o.Name.In(locale))
			}
		}
	}
	return b.String()
}

// Search returns items whose name or description (in any language) contains
// every word of q, ignoring case and Latin accents. An empty query matches all.
func (c *Catalog) Search(q string) []Item {
	words := strings.Fields(fold(q))
	if len(words) == 0 {
		return c.Items
	}
	var out []Item
	for _, it := range c.Items {
		hay := fold(it.Name.En + " " + it.Name.Es + " " + it.Name.Ar + " " + it.Desc.En + " " + it.Desc.Es + " " + it.Desc.Ar)
		ok := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, it)
		}
	}
	return out
}

var accents = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n", "à", "a", "è", "e", "ç", "c")

func fold(s string) string { return accents.Replace(strings.ToLower(s)) }

func newCatalog(items []Item, groups []Group) *Catalog {
	c := &Catalog{Items: items, Groups: make(map[string]Group, len(groups)), byID: make(map[string]int, len(items))}
	for _, g := range groups {
		c.Groups[g.ID] = g
	}
	for i, it := range items {
		c.byID[it.ID] = i
	}
	return c
}
