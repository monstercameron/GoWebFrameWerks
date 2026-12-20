package h

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// HTMLAttr sets an attribute on the document's html element. It is rendered
// into the SSR shell (through head.Collector and DocumentSlots.HTMLAttrs) and
// applied again on the client at mount, so the value survives hydration. The
// value is validated like h.Attr: on*, srcdoc and style are blocked, and URL
// attributes are sanitized. A static empty value is kept as attr="".
//
// lang and dir are owned by i18n.SyncDocumentLang, so they are ignored here.
// When several live owners set the same attribute, the most recently applied
// one wins; when it is disposed the attribute falls back to the next live one,
// and to the value it had before the first binding once none remain.
func HTMLAttr(name, value string) Item {
	return documentAttr(view.HTMLAttrKind, name, value, nil)
}

// BindHTMLAttr binds an html element attribute to fn. It follows the same
// precedence and restoration rules as HTMLAttr. An empty string from fn removes
// the attribute, as BindAttr does, on the server and on the client.
func BindHTMLAttr(name string, fn rx.Getter[string]) Item {
	return documentAttr(view.HTMLAttrKind, name, "", fn)
}

// BodyAttr sets an attribute on the document's body element. It shares the
// validation, SSR, hydration and precedence rules of HTMLAttr.
func BodyAttr(name, value string) Item {
	return documentAttr(view.BodyAttrKind, name, value, nil)
}

// BindBodyAttr binds a body element attribute to fn. It shares the validation,
// SSR, hydration and precedence rules of BindHTMLAttr.
func BindBodyAttr(name string, fn rx.Getter[string]) Item {
	return documentAttr(view.BodyAttrKind, name, "", fn)
}

func documentAttr(kind, name, value string, fn rx.Getter[string]) Item {
	if rejectBlockedAttr(name) {
		return nil
	}
	norm := normalizeAttrName(name)
	if norm == "lang" || norm == "dir" {
		return nil
	}
	if fn == nil {
		return view.HeadDirective{Kind: kind, Key: name, Value: documentAttrValue(norm, value)}
	}
	return view.HeadDirective{
		Kind: kind,
		Key:  name,
		Eval: func(tok view.TrackToken) string {
			return documentAttrValue(norm, fn(toTrack(tok)))
		},
	}
}

// documentAttrValue applies the same value sanitization h.Attr uses.
func documentAttrValue(norm, v string) string {
	switch {
	case norm == "srcset":
		return sanitize.Srcset(v)
	case sanitize.IsURLAttr(norm):
		safe, _ := sanitize.URL(v)
		return safe
	default:
		return v
	}
}
