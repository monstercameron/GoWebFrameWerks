package css

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// ViewTransitionNavigation is the value of the navigation descriptor of an
// @view-transition rule. Only the constants below are accepted.
type ViewTransitionNavigation string

const (
	// ViewTransitionNavigationAuto lets the browser animate same-origin full
	// page navigations (cross-document view transitions), so a link clicked
	// before the client is ready, or a hard reload, animates too.
	ViewTransitionNavigationAuto ViewTransitionNavigation = "auto"
	// ViewTransitionNavigationNone turns cross-document transitions off.
	ViewTransitionNavigationNone ViewTransitionNavigation = "none"
)

// ViewTransition emits `@view-transition { navigation: <nav>; }`, which enables
// cross-document view transitions for full page loads. The rule is placed at
// the top level of the stylesheet, outside any @layer, because the
// specification allows @view-transition only there. Style the transition with
// ::view-transition-old(root) and ::view-transition-new(root) in css.Global.
//
// router.WithViewTransition makes the SSR document emit
// ViewTransitionNavigationAuto automatically. Any other nav value panics with
// FW-CSS-BAD-DECL.
func ViewTransition(nav ViewTransitionNavigation) GlobalRule {
	switch nav {
	case ViewTransitionNavigationAuto, ViewTransitionNavigationNone:
	default:
		panic(errcode.New(errcode.CSSBadDecl, "css.ViewTransition unknown navigation "+quoteForMsg(string(nav)), nil))
	}
	rendered := EscapeCSS("@view-transition{navigation:" + string(nav) + "}")
	return globalRuleFunc(func() string { return rendered })
}
