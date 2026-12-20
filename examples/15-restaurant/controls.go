package restaurant

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
)

// This file is the seam between the restaurant's domain code and the widget
// library: small adapters so a screen reads as "a button with this label and
// this test id" instead of repeating the library's option plumbing.

// msg is a translated label; the library resolves it against the app bundle and
// follows a language switch.
func msg(key string, args ...i18n.Arg) kit.Text { return kit.Msg(key, args...) }

// live is a label that changes with state.
func live(get rx.Getter[string]) kit.Text { return kit.Fn(get) }

// glyph draws a domain icon inside a library control.
func glyph(name string) func(context.Context) h.Node {
	return func(context.Context) h.Node { return icon(name) }
}

// testID is the attribute the end-to-end test finds a control by.
func testID(id string) []h.Item { return []h.Item{h.TestID(id)} }

// button is a library button with a test id, a translated label and an icon.
func button(ctx context.Context, id string, variant kit.Variant, label kit.Text, iconName string, click func(), more ...h.Item) h.Node {
	o := kit.ButtonOpts{Label: label, Variant: variant, OnClick: click}
	o.Attrs = append(testID(id), more...)
	if iconName != "" {
		o.Leading = glyph(iconName)
	}
	return kit.Button(ctx, o)
}

// iconButton is a square, icon-only library button that is named for assistive
// technology.
func iconButton(ctx context.Context, id, iconName string, name kit.Text, click func(), disabled rx.Getter[bool]) h.Node {
	attrs := []h.Item{h.BindAttr("title", name.Getter(ctx))}
	if id != "" {
		attrs = append(attrs, h.TestID(id))
	}
	return kit.Button(ctx, kit.ButtonOpts{
		Common:  kit.Common{AriaLabel: name, Disabled: disabled, Attrs: attrs},
		Variant: kit.Ghost, IconOnly: true, Leading: glyph(iconName), OnClick: click})
}

// linkButton is a link to a screen of the app that looks like a button.
func linkButton(ctx context.Context, id string, variant kit.Variant, label kit.Text, iconName, href string) h.Node {
	o := kit.ButtonOpts{Label: label, Variant: variant, Href: href}
	if id != "" {
		o.Attrs = testID(id)
	}
	if iconName != "" {
		o.Leading = glyph(iconName)
	}
	return kit.Button(ctx, o)
}

// mirror is a signal that follows a value held elsewhere (the store's
// settings, a typed form) and writes back through set, which is how a library
// control that owns a *rx.Signal[string] edits state it does not own.
func mirror(ctx context.Context, get func(*rx.Track) string, set func(string)) *rx.Signal[string] {
	s := rx.New(get(rx.Untracked()))
	rx.WatchSync(ctx, func(t *rx.Track) {
		if v := get(t); s.Peek() != v {
			s.Set(v)
		}
	})
	rx.WatchSync(ctx, func(t *rx.Track) {
		if v := s.Get(t); get(rx.Untracked()) != v {
			set(v)
		}
	})
	return s
}

// bridge connects a validated form field to a library control.
func bridge(ctx context.Context, f h.BoundField) *rx.Signal[string] {
	return mirror(ctx, f.Get, f.Set)
}

// problem is the translated validation error of a field, for a control's
// Error text, and whether there is one for its Invalid state.
func problem(ctx context.Context, f h.BoundField) (kit.Text, rx.Getter[bool]) {
	text := kit.Fn(func(t *rx.Track) string {
		if m := f.Error(t); m != "" {
			return i18n.BindT(ctx, m)(t)
		}
		return ""
	})
	return text, func(t *rx.Track) bool { return f.Error(t) != "" }
}

// textField is a labelled library text field wired to a validated form field.
// hint is an optional message key for the helper text under the field.
func textField(ctx context.Context, labelKey, hint string, f h.BoundField, o kit.TextFieldOpts) h.Node {
	o.Label = msg(labelKey)
	o.Value = bridge(ctx, f)
	o.Error, o.Invalid = problem(ctx, f)
	o.Common.Attrs = append(testID("f-"+labelKey), o.Common.Attrs...)
	if hint != "" {
		o.Common.Description = msg(hint)
	}
	prev := o.OnChange
	o.OnChange = func(s string) {
		f.MarkTouched()
		if prev != nil {
			prev(s)
		}
	}
	return kit.TextField(ctx, o)
}

// timeField is a labelled library time-of-day field wired to a validated form
// field; the value is "15:04".
func timeField(ctx context.Context, labelKey, hint string, f h.BoundField) h.Node {
	o := kit.DateFieldOpts{Kind: kit.DateClock, Label: msg(labelKey), Value: bridge(ctx, f)}
	o.Error, o.Invalid = problem(ctx, f)
	o.Common.Attrs = testID("f-" + labelKey)
	if hint != "" {
		o.Common.Description = msg(hint)
	}
	return kit.DateField(ctx, o)
}

// selectField is a labelled library select wired to a validated form field.
func selectField(ctx context.Context, labelKey string, f h.BoundField, o kit.SelectOpts) h.Node {
	o.Label = msg(labelKey)
	o.Value = bridge(ctx, f)
	o.Error, o.Invalid = problem(ctx, f)
	o.Common.Attrs = append(testID("f-"+labelKey), o.Common.Attrs...)
	return kit.Select(ctx, o)
}

// pickField is a labelled library select over a plain signal.
func pickField(ctx context.Context, id string, label kit.Text, sig *rx.Signal[string], opts []kit.Option) h.Node {
	return kit.Select(ctx, kit.SelectOpts{Common: kit.Common{Attrs: testID(id)}, Label: label, Value: sig, Options: opts})
}
