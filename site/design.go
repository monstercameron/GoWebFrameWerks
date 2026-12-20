package main

import (
	"maps"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/i18n"

	"github.com/monstercameron/GoWebFrameWidgets/charts"
	"github.com/monstercameron/GoWebFrameWidgets/ds"
	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

// siteDesign is the site's look: the widgets' stock design tokens, retuned
// only where the "calibration bench" differs from them.
var siteDesign = ds.Config{Tokens: []ds.Token{
	// The site's buttons are a little roomier than the stock controls.
	{Name: "--fw-control-px-md", Light: "1.05rem"},
	// The old site's tap targets were 34 px; WCAG 2.2 asks for 24.
	{Name: "--fw-touch-target", Light: "2.15rem"},
	{Name: "--fw-text-flow", Light: "1rem"},
	{Name: "--fw-size-bar", Light: "3.75rem"},
	{Name: "--fw-control-py-md", Light: "0.62rem"},
	{Name: "--fw-control-px-sm", Light: "0.65rem"},
	{Name: "--fw-control-py-sm", Light: "0.38rem"},
}}

// siteGlobals registers the design tokens, the base styles and the keyframes
// of the widget library.
func siteGlobals() []css.GlobalRule { return append(siteDesign.Globals(), motionGlobals()...) }

// mergeWidgetCatalogues adds the English strings of the controls, widgets and
// charts to the site's bundle, beside its own messages. The site reads in
// English, and a locale the bundle has no widget strings for falls back to the
// same text, so no other locale's table is linked.
func mergeWidgetCatalogues(b *i18n.Bundle) {
	msgs := kit.CatalogEN()
	maps.Copy(msgs, widgets.CatalogEN())
	maps.Copy(msgs, charts.CatalogEN())
	b.AddMessages("en", msgs)
	b.AddPlurals("en", kit.PluralsEN())
}
