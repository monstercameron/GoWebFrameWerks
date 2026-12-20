package restaurant

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

// Flat vector art for the menu, drawn with the typed SVG builders on a 64 x 64
// grid. Every colour is a theme token (--art-*), so one drawing follows the
// light, dark and contrast themes and stays sharp at any pixel density.

// artTones lists the theme tokens the drawings paint with.
var artTones = [...]string{"plate", "rim", "ink", "dark", "bg", "red", "brown", "gold", "green", "cream", "pink", "plum", "ice", "orange"}

var (
	artFill   = toneSheets("fill: var(--art-%s)")
	artStroke = toneSheets("fill: none; stroke: var(--art-%s); stroke-linecap: round; stroke-linejoin: round")
)

func toneSheets(format string) map[string]cssSheet {
	out := make(map[string]cssSheet, len(artTones))
	for _, tone := range artTones {
		out[tone] = css.Style(css.Decls(replaceVerb(format, tone)))
	}
	return out
}

// replaceVerb swaps the single %s of format for tone, without fmt.
func replaceVerb(format, tone string) string {
	for i := 0; i+1 < len(format); i++ {
		if format[i] == '%' && format[i+1] == 's' {
			return format[:i] + tone + format[i+2:]
		}
	}
	return format
}

var (
	artSvg   = css.Style(css.Decls("display: block; flex: none; overflow: visible"))
	art22    = css.Style(css.Decls("width: 22px; height: 22px"))
	art30    = css.Style(css.Decls("width: 30px; height: 30px"))
	art40    = css.Style(css.Decls("width: 40px; height: 40px"))
	art56    = css.Style(css.Decls("width: 56px; height: 56px"))
	artTile  = css.Style(css.Decls("display: inline-grid; place-items: center; flex: none; border-radius: var(--r2); background: var(--art-bg); box-shadow: inset 0 0 0 1px var(--line)"))
	artTile3 = css.Style(css.Decls("width: 36px; height: 36px; border-radius: 10px"))
	artTile5 = css.Style(css.Decls("width: 64px; height: 64px"))
	artTile4 = css.Style(css.Decls("width: 30px; height: 30px; border-radius: 8px"))
)

func n(v int) string { return strconv.Itoa(v) }

// ci is a filled circle.
func ci(cx, cy, r int, tone string) h.Node {
	return h.Circle(artFill[tone], h.Attr("cx", n(cx)), h.Attr("cy", n(cy)), h.R(n(r)))
}

// rr is a filled rounded rectangle.
func rr(x, y, w, hh, r int, tone string) h.Node {
	return h.SVGRect(artFill[tone], h.Attr("x", n(x)), h.Attr("y", n(y)), h.Width(n(w)), h.Height(n(hh)), h.Attr("rx", n(r)))
}

// fl is a filled path.
func fl(d, tone string) h.Node { return h.Path(artFill[tone], h.D(d)) }

// ln is a stroked path.
func ln(d, tone string, w int) h.Node {
	return h.Path(artStroke[tone], h.D(d), h.StrokeWidth(n(w)))
}

// oval is a filled ellipse as a path, so no extra element is needed.
func oval(cx, cy, rx, ry int, tone string) h.Node {
	return fl("M"+n(cx-rx)+" "+n(cy)+"a"+n(rx)+" "+n(ry)+" 0 1 0 "+n(2*rx)+" 0a"+n(rx)+" "+n(ry)+" 0 1 0 "+n(-2*rx)+" 0z", tone)
}

// plate is the round dish seen from above.
func plate() []h.Node {
	return []h.Node{ci(32, 33, 29, "rim"), ci(32, 32, 28, "plate"), ci(32, 32, 19, "rim"), ci(32, 32, 18, "plate")}
}

func onPlate(food ...h.Node) []h.Node { return append(plate(), food...) }

// bowl is a round bowl seen from above with its content colour.
func bowl(content string, extra ...h.Node) []h.Node {
	out := []h.Node{ci(32, 33, 29, "rim"), ci(32, 32, 28, "plate"), ci(32, 32, 21, "rim"), ci(32, 32, 20, content)}
	return append(out, extra...)
}

// ---- food ----

func steakArt() []h.Node {
	return onPlate(
		fl("M18 32c-1-7 6-12 14-11 8 0 14 5 13 12-1 7-7 11-15 10-7 0-11-4-12-11z", "brown"),
		ln("M24 26l8 13M30 24l8 13M36 23l6 10", "dark", 2),
		ci(41, 27, 3, "gold"), fl("M15 42c4-3 8-2 10 2-4 3-8 2-10-2z", "green"))
}

func salmonArt() []h.Node {
	return onPlate(
		fl("M16 30c4-6 14-8 22-5 5 2 9 5 10 9-3 5-12 8-21 6-6-1-10-5-11-10z", "pink"),
		ln("M22 28c2 4 2 8 0 12M29 26c2 4 2 9 0 14M36 26c2 4 2 8 0 12", "cream", 2),
		ci(14, 44, 5, "gold"), ln("M11 44h6M14 41v6", "orange", 1), fl("M44 40c4 0 6 2 6 5-4 0-6-2-6-5z", "green"))
}

func soupArt() []h.Node {
	return bowl("red",
		ln("M24 30c4 4 8-4 12 0s6 0 6-2", "cream", 3), fl("M30 38c3-2 7-1 8 2-3 2-7 1-8-2z", "green"), ci(26, 36, 2, "cream"))
}

func risottoArt() []h.Node {
	return bowl("cream",
		ci(26, 28, 4, "brown"), ci(37, 30, 4, "brown"), ci(31, 38, 4, "brown"), ci(40, 40, 2, "green"), ci(24, 38, 2, "green"), ci(33, 25, 2, "gold"))
}

func raguArt() []h.Node {
	return onPlate(
		ln("M19 32c0-8 6-12 13-12s13 5 13 12", "gold", 3), ln("M22 34c0-6 5-9 10-9s10 4 10 9", "gold", 3),
		ln("M25 35c0-4 3-6 7-6s7 3 7 6", "gold", 3), fl("M26 31c3-4 9-4 12 0-3 4-9 4-12 0z", "red"), fl("M30 25c3-2 6-1 6 2-3 1-5 0-6-2z", "green"))
}

func burgerArt() []h.Node {
	return []h.Node{
		fl("M10 50h44c0 4-3 6-7 6H17c-4 0-7-2-7-6z", "rim"),
		fl("M14 40h36c2 0 3 2 3 4s-1 4-3 4H14c-2 0-3-2-3-4s1-4 3-4z", "gold"),
		fl("M12 34h40c1 0 2 1 2 3s-1 3-2 3H12c-1 0-2-1-2-3s1-3 2-3z", "dark"),
		fl("M10 30c4 3 6-1 11 2s7-1 11 2 7-1 11 2 6-1 11-1v3H10z", "green"),
		fl("M32 14c13 0 21 7 21 15H11c0-8 8-15 21-15z", "brown"),
		oval(24, 21, 2, 1, "cream"), oval(33, 18, 2, 1, "cream"), oval(41, 22, 2, 1, "cream"), oval(30, 25, 2, 1, "cream")}
}

func chickenArt() []h.Node {
	return onPlate(
		fl("M16 36c-2-8 5-15 14-15 8 0 14 5 13 12-1 8-8 12-16 11-6-1-10-3-11-8z", "brown"),
		fl("M40 22l10-8c2-1 5 1 4 3l-6 10z", "cream"), ln("M24 28c3-3 8-3 12 0", "gold", 2),
		ci(18, 45, 5, "gold"), ln("M14 45h8M18 41v8", "cream", 1))
}

func lambArt() []h.Node {
	return onPlate(
		fl("M18 30c0-6 7-9 14-8 8 1 13 5 12 11-1 6-8 9-15 8-7-1-11-5-11-11z", "brown"),
		ln("M24 28c3 2 6 2 9 0M26 35c3 2 7 2 10 0", "dark", 2),
		ci(15, 42, 2, "cream"), ci(20, 46, 2, "cream"), ci(26, 48, 2, "cream"), ci(44, 44, 2, "cream"), ci(48, 38, 3, "red"))
}

func cauliArt() []h.Node {
	return onPlate(
		fl("M18 32c0-7 6-11 14-11 8 0 14 4 14 11s-6 11-14 11c-8 0-14-4-14-11z", "cream"),
		ln("M20 36c4 4 18 4 24 0", "brown", 3), ci(26, 28, 2, "red"), ci(34, 26, 2, "red"), ci(40, 31, 2, "red"), ci(31, 32, 2, "red"), ci(44, 41, 3, "green"))
}

func burrataArt() []h.Node {
	return onPlate(
		ci(32, 32, 9, "cream"), ln("M28 30c2-3 6-3 8 0", "plate", 2),
		ci(18, 32, 5, "red"), ci(46, 32, 5, "red"), ci(32, 17, 5, "red"), ci(32, 47, 5, "red"),
		fl("M21 21c3-3 6-2 6 1-3 2-5 2-6-1z", "green"), fl("M43 43c3-3 6-2 6 1-3 2-5 2-6-1z", "green"))
}

func tartareArt() []h.Node {
	return onPlate(
		ci(32, 33, 11, "red"), ci(32, 28, 5, "gold"), ci(31, 27, 1, "cream"),
		rr(13, 38, 9, 5, 2, "brown"), rr(42, 20, 9, 5, 2, "brown"), rr(42, 42, 9, 5, 2, "brown"), ci(22, 20, 2, "green"), ci(24, 46, 2, "green"))
}

func calamariArt() []h.Node {
	ring := func(cx, cy int) h.Node {
		return h.Circle(artStroke["gold"], h.Attr("cx", n(cx)), h.Attr("cy", n(cy)), h.R("5"), h.StrokeWidth("4"))
	}
	return onPlate(ring(25, 27), ring(37, 25), ring(31, 37), ring(42, 37), ring(21, 39),
		fl("M44 18l6 10c-5 2-9 0-10-5z", "green"), ci(47, 23, 1, "cream"))
}

func saladArt() []h.Node {
	return onPlate(
		fl("M20 34c-3-8 4-14 11-11 3 5 1 11-4 14z", "green"), fl("M44 34c3-8-4-14-11-11-3 5-1 11 4 14z", "green"),
		fl("M24 42c-2-7 6-11 11-6 1 5-3 9-8 9z", "green"), fl("M40 42c2-7-6-11-11-6-1 5 3 9 8 9z", "green"),
		rr(28, 28, 8, 7, 2, "gold"), ci(32, 20, 3, "cream"), ci(20, 44, 2, "cream"))
}

func greensArt() []h.Node {
	return onPlate(
		ln("M20 42c4-10 6-14 8-16M32 46c1-10 1-14 1-20M44 42c-4-10-6-14-8-16", "green", 3),
		ci(28, 24, 4, "green"), ci(33, 24, 4, "green"), ci(37, 24, 4, "green"), ci(24, 34, 2, "red"), ci(41, 36, 2, "red"), ln("M16 47c6 3 26 3 32 0", "cream", 2))
}

func mashArt() []h.Node {
	return onPlate(
		fl("M16 38c0-12 7-18 16-18s16 6 16 18c0 3-6 5-16 5s-16-2-16-5z", "cream"),
		ci(32, 24, 4, "gold"), ln("M22 36c4 2 8 2 11 0", "rim", 2), ci(24, 29, 1, "green"), ci(40, 31, 1, "green"), ci(34, 38, 1, "green"))
}

func friesArt() []h.Node {
	stick := func(x, y, hh int) h.Node { return rr(x, y, 5, hh, 2, "gold") }
	return []h.Node{
		stick(17, 12, 28), stick(23, 6, 34), stick(29, 10, 30), stick(35, 4, 36), stick(41, 12, 28),
		fl("M14 32h36l-3 26H17z", "red"), fl("M15 40h34l-.6 6H15.6z", "cream"), ln("M14 32h36", "dark", 2)}
}

func tiramisuArt() []h.Node {
	return []h.Node{
		fl("M8 52h48v3c0 2-1 3-3 3H11c-2 0-3-1-3-3z", "rim"),
		fl("M10 20h44v8H10z", "cream"), fl("M10 28h44v7H10z", "brown"), fl("M10 35h44v8H10z", "cream"), fl("M10 43h44v9H10z", "brown"),
		ci(16, 19, 2, "dark"), ci(26, 18, 2, "dark"), ci(36, 19, 2, "dark"), ci(46, 18, 2, "dark"), ci(22, 21, 1, "dark"), ci(42, 21, 1, "dark")}
}

func bruleeArt() []h.Node {
	return []h.Node{ci(32, 33, 29, "rim"), ci(32, 32, 28, "plate"), ci(32, 32, 22, "cream"), ci(32, 32, 18, "gold"),
		ln("M22 28c3-5 8-7 13-6", "cream", 2), ci(40, 40, 1, "brown"), ci(26, 40, 1, "brown"), ci(34, 34, 1, "brown")}
}

func fondantArt() []h.Node {
	return onPlate(
		fl("M18 44c-2-14 6-22 14-22s16 8 14 22z", "dark"), fl("M26 24c3 8 8 8 10 0 3 6 6 8 8 14-6-6-12-10-18-14z", "gold"),
		ci(32, 22, 3, "red"), ln("M24 36c4 3 12 3 16 0", "brown", 2), ci(46, 42, 3, "cream"))
}

func sorbetArt() []h.Node {
	return []h.Node{
		fl("M14 36h36c0 10-8 18-18 18S14 46 14 36z", "rim"),
		ci(22, 30, 9, "pink"), ci(42, 30, 9, "orange"), ci(32, 22, 9, "green"), ln("M14 36h36", "ink", 2),
		ci(19, 27, 2, "plate"), ci(39, 27, 2, "plate"), ci(29, 19, 2, "plate")}
}

// ---- drinks ----

func wineArt(tone string) []h.Node {
	return []h.Node{
		fl("M24 20h16c-1 8-3 12-8 12s-7-4-8-12z", tone), ln("M23 9h18c0 14-3 23-9 23S23 23 23 9z", "ink", 2),
		ln("M32 32v19M23 54h18", "ink", 2), ln("M26 14c0 3 1 6 2 8", "plate", 1)}
}

func fluteArt() []h.Node {
	return []h.Node{
		fl("M27 14h10l-.8 20c-.1 2-1.4 3-2.2 3s-2.1-1-2.2-3z", "gold"), ln("M26 5h12l-1 29c-.1 3-2 4-5 4s-4.9-1-5-4z", "ink", 2),
		ci(31, 28, 1, "plate"), ci(34, 22, 1, "plate"), ci(32, 18, 1, "plate"), ln("M32 38v13M24 54h16", "ink", 2)}
}

func beerArt(liquid string) []h.Node {
	return []h.Node{
		fl("M21 21h20l-1.8 30c-.1 2-1.1 3-3 3H26c-2 0-2.9-1-3-3z", liquid),
		fl("M19 14c0-4 5-5 8-3 3-3 8-2 9 1 4-1 8 1 7 5v4H19z", "cream"),
		ln("M20 13l3 39c0 2 1 3 3 3h10c2 0 3-1 3-3l3-39", "ink", 2), ln("M43 22h4c4 0 4 15 0 15h-4", "ink", 2)}
}

func coupeArt(liquid, rim string) []h.Node {
	return []h.Node{
		fl("M19 16h26c0 8-5 13-13 13s-13-5-13-13z", liquid), ln("M16 12h32c0 11-7 18-16 18S16 23 16 12z", "ink", 2),
		ln("M16 12h32", rim, 3), ln("M32 30v21M23 54h18", "ink", 2), ci(44, 14, 4, "green"), ln("M41 11l6 6", "plate", 1)}
}

func tumblerArt(liquid string) []h.Node {
	return []h.Node{
		fl("M21 25h22l-1.7 26c-.1 2-1 3-3 3H25.7c-2 0-2.9-1-3-3z", liquid),
		rr(25, 28, 11, 10, 2, "ice"), rr(32, 38, 9, 9, 2, "ice"),
		ln("M20 14h24l-2.5 38c-.1 2-1 3-3 3H25.5c-2 0-2.9-1-3-3z", "ink", 2), ln("M38 8c4 2 6 6 5 10", "orange", 3)}
}

func spritzArt() []h.Node {
	return []h.Node{
		fl("M21 22h22c-1 9-4 13-11 13s-10-4-11-13z", "orange"), ln("M20 10h24c0 15-4 26-12 26S20 25 20 10z", "ink", 2),
		rr(26, 22, 8, 8, 2, "ice"), ci(41, 14, 6, "orange"), ln("M41 8v12M35 14h12", "cream", 1), ln("M32 36v15M23 54h18", "ink", 2)}
}

func espMartArt() []h.Node {
	return []h.Node{
		fl("M19 18h26c0 7-5 11-13 11s-13-4-13-11z", "dark"), fl("M18 14h28c0 2-1 4-2 5H20c-1-1-2-3-2-5z", "cream"),
		ln("M16 12h32c0 11-7 18-16 18S16 23 16 12z", "ink", 2), ln("M32 30v21M23 54h18", "ink", 2), ci(28, 15, 2, "dark"), ci(33, 15, 2, "dark"), ci(38, 15, 2, "dark")}
}

func colaArt() []h.Node {
	return []h.Node{
		fl("M21 19h22l-1.6 33c-.1 2-1 3-3 3H25.6c-2 0-2.9-1-3-3z", "dark"), rr(26, 25, 10, 9, 2, "ice"), rr(33, 36, 8, 8, 2, "ice"),
		ln("M20 12h24l-2.5 41c-.1 2-1 3-3 3H25.5c-2 0-2.9-1-3-3z", "ink", 2), ln("M36 14l7-10h6", "red", 3)}
}

func waterArt() []h.Node {
	return []h.Node{
		fl("M27 4h10v6c0 3 5 6 5 12v30c0 3-2 5-5 5H27c-3 0-5-2-5-5V22c0-6 5-9 5-12z", "ice"),
		rr(22, 26, 20, 14, 0, "plate"), ln("M27 4h10M27 4v6c0 3-5 6-5 12v30c0 3 2 5 5 5h10c3 0 5-2 5-5V22c0-6-5-9-5-12V4", "ink", 2),
		ci(30, 46, 1, "plate"), ci(35, 50, 1, "plate"), ci(33, 44, 1, "plate")}
}

func fruitGlass(liquid, slice string) []h.Node {
	return []h.Node{
		fl("M21 22h22l-1.6 30c-.1 2-1 3-3 3H25.6c-2 0-2.9-1-3-3z", liquid),
		ln("M20 12h24l-2.5 41c-.1 2-1 3-3 3H25.5c-2 0-2.9-1-3-3z", "ink", 2),
		ci(44, 14, 8, slice), ci(44, 14, 5, "cream"), ln("M44 9v10M39 14h10", slice, 1), rr(24, 28, 8, 8, 2, "ice")}
}

func cupArt(drink string, big bool) []h.Node {
	w := 30
	if big {
		w = 34
	}
	x := 32 - w/2 - 3
	return []h.Node{
		oval(32, 52, 25, 5, "rim"),
		fl("M"+n(x)+" 26h"+n(w)+"v10c0 9-6 14-"+n(w/2)+" 14S"+n(x)+" 45 "+n(x)+" 36z", "plate"),
		ln("M"+n(x+w)+" 29h4c4 0 4 10 0 10h-4", "rim", 3), oval(x+w/2, 26, w/2, 4, drink),
		ln("M"+n(x)+" 26v10c0 9 6 14 "+n(w/2)+" 14s"+n(w/2)+"-5 "+n(w/2)+"-14V26", "rim", 2)}
}

func latteCupArt() []h.Node {
	return append(cupArt("brown", true), fl("M29 26c-2-2 1-4 3-2 2-2 5 0 3 2l-3 2z", "cream"))
}

func teaArt() []h.Node {
	return []h.Node{
		oval(32, 54, 22, 4, "rim"),
		fl("M16 32c0-8 7-12 16-12s16 4 16 12-4 20-16 20-16-12-16-20z", "plate"),
		ln("M48 28h4c4 0 4 12 0 12h-4M16 30c-4-2-8-1-9 3 3 0 7 1 9 3", "rim", 3),
		fl("M24 20c0-5 4-8 8-8s8 3 8 8z", "green"), ci(32, 10, 2, "green"),
		ln("M16 32c0 8 4 20 16 20s16-12 16-20", "rim", 2)}
}

// ---- lookup ----

type motif func() []h.Node

// dishMotifs gives each dish its own drawing.
var dishMotifs = map[string]motif{
	"burrata": burrataArt, "tartare": tartareArt, "soup": soupArt, "calamari": calamariArt, "caesar": saladArt,
	"ribeye": steakArt, "salmon": salmonArt, "risotto": risottoArt, "burger": burgerArt, "ragu": raguArt,
	"chicken": chickenArt, "lamb": lambArt, "cauli": cauliArt,
	"tiramisu": tiramisuArt, "brulee": bruleeArt, "fondant": fondantArt, "sorbet": sorbetArt,
	"fries": friesArt, "greens": greensArt, "mash": mashArt, "sidesalad": saladArt,
	"red": func() []h.Node { return wineArt("plum") }, "white": func() []h.Node { return wineArt("gold") },
	"rose": func() []h.Node { return wineArt("pink") }, "prosecco": fluteArt, "redbottle": func() []h.Node { return wineArt("red") },
	"lager": func() []h.Node { return beerArt("gold") }, "ipa": func() []h.Node { return beerArt("orange") },
	"stout": func() []h.Node { return beerArt("dark") }, "nolo": func() []h.Node { return beerArt("cream") },
	"negroni": func() []h.Node { return tumblerArt("red") }, "margarita": func() []h.Node { return coupeArt("green", "cream") },
	"oldfash": func() []h.Node { return tumblerArt("brown") }, "espmart": espMartArt, "spritz": spritzArt,
	"cola": colaArt, "water": waterArt, "lemonade": func() []h.Node { return fruitGlass("gold", "gold") },
	"oj":       func() []h.Node { return fruitGlass("orange", "orange") },
	"espresso": func() []h.Node { return cupArt("dark", false) }, "cappu": latteCupArt,
	"flatwhite": func() []h.Node { return cupArt("brown", true) }, "tea": teaArt,
}

// categoryMotifs gives each menu category one representative drawing.
var categoryMotifs = map[menu.Category]motif{
	menu.Starters: burrataArt, menu.Mains: steakArt, menu.Desserts: sorbetArt, menu.Sides: friesArt,
	menu.Wines: func() []h.Node { return wineArt("plum") }, menu.Beers: func() []h.Node { return beerArt("gold") },
	menu.Cocktails: func() []h.Node { return coupeArt("red", "cream") }, menu.SoftDrinks: func() []h.Node { return fruitGlass("gold", "gold") },
	menu.Coffee: latteCupArt,
}

// artSvgNode wraps a drawing in its square canvas. It is decoration: the
// control around it carries the name.
func artSvgNode(size cssSheet, parts []h.Node) h.Node {
	items := make([]h.Item, 0, len(parts)+4)
	items = append(items, h.ViewBox("0 0 64 64"), h.Aria("hidden", "true"), artSvg, size)
	for _, p := range parts {
		items = append(items, p)
	}
	return h.Svg(items...)
}

// dishArt draws a menu item at the given size, on its own tile when tile is
// not the zero sheet. An unknown item falls back to its category.
func dishArt(it menu.Item, size, tile cssSheet) h.Node {
	m, ok := dishMotifs[it.ID]
	if !ok {
		m = categoryMotifs[it.Cat]
	}
	if m == nil {
		m = plate
	}
	return h.Span(artTile, tile, h.Aria("hidden", "true"), artSvgNode(size, m()))
}

// categoryArt draws the representative picture of a category.
func categoryArt(cat menu.Category, size cssSheet) h.Node {
	m := categoryMotifs[cat]
	if m == nil {
		m = plate
	}
	return artSvgNode(size, m())
}

// dishThumb draws the art of the menu item with the given id on a tile, for a
// line of an order or a ticket. An item no longer on the menu gets a plain plate.
func dishThumb(st *Store, id string, size, tile cssSheet) h.Node {
	it, ok := st.Menu.Item(id)
	if !ok {
		return h.Span(artTile, tile, h.Aria("hidden", "true"), artSvgNode(size, plate()))
	}
	return dishArt(it, size, tile)
}
