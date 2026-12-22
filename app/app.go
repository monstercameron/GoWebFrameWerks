// Package app wires together GoWebFrameWerks applications across server-side
// rendering (buffered and streaming), HTTP delivery, strict CSP, crash
// containment, and the pure-Go syscall/js browser DOM + hydration runtime.
package app

import (
	"context"
	"html"
	"runtime"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// RPCProvider is the structural interface satisfied by *rpc.Registry.
// Decoupling app from rpc on js/wasm ensures minimal apps without RPC link
// zero bytes of encoding/json or reflect.
type RPCProvider interface {
	RPCNames() []string
}

// ParallelRunner is the structural interface decoupling app from parallel.
// When parallel is unimported, zero bytes of parallel are linked into app.wasm.
type ParallelRunner interface {
	BindRuntime(ctx context.Context) context.Context
	ServeWorker(ctx context.Context) error
	Close() error
}

// SSRAdmission bounds admitted SSR renders by resolved route pattern. Acquire
// is called once per request, after guards resolve to a rendered route (never
// for redirects, denied routes or 404s) and before loaders run. It waits
// within the request context and returns a release function, which the
// framework calls exactly once when the render ends (success, error, panic or
// disconnect); a nil release is allowed. Any Acquire error rejects the request
// with a 503 and Retry-After header and a fixed body. No data-free shell
// fallback is offered. A small adapter can delegate to
// rpc.ConcurrencyLimiter.Acquire.
type SSRAdmission interface {
	Acquire(context.Context, string) (func(), error)
}

// ssrContextAdmission is an optional extension for admission hooks that need
// to bound the complete render. The returned context is used for loader and
// render work until release. SSRAdmission remains the public base contract.
type ssrContextAdmission interface {
	SSRAdmission
	AcquireContext(context.Context, string) (context.Context, func(), error)
}

func (a *App) acquireSSR(ctx context.Context, pattern string) (context.Context, func(), error) {
	if admission, ok := a.ssrAdmission.(ssrContextAdmission); ok {
		return admission.AcquireContext(ctx, pattern)
	}
	release, err := a.ssrAdmission.Acquire(ctx, pattern)
	return ctx, release, err
}

// Option configures an App created with New.
type Option interface {
	appOption()
}

type optionFunc func(*App)

func (f optionFunc) appOption() {}

// DocumentSlots carries the resolved Pass-1 SSR slots passed to a DocumentFunc.
type DocumentSlots struct {
	Lang        string // Resolved i18n BCP-47 tag (default "en")
	Dir         string // "ltr" | "rtl"
	Head        h.Node // Merged head.* tags + <meta name="fw-build">
	Styles      h.Node // Nonced <style data-fw-css nonce="..."> + css.ImportLayered
	Preloads    h.Node // <link rel="preload" as="fetch" crossorigin> for app.<hash>.wasm
	Body        h.Node // <div id="<rootID>" data-fw-root="<rootID>">...SSR shell...</div>, then any WithPortalSlots targets
	BootScripts h.Node // <script id="__fw_boot"> + external wasm_exec + loader
	Nonce       string // Per-request 128-bit CSP nonce (empty on CSR)
	// HTMLAttrs and BodyAttrs are the attributes bound with h.HTMLAttr,
	// h.BindHTMLAttr, h.BodyAttr and h.BindBodyAttr, resolved for this request
	// and pre-rendered as escaped attribute text with a leading space, such as
	// ` data-theme="dark"`. They are empty when no binding resolved. DefaultDocument
	// renders them. A custom DocumentFunc should render them too, or the SSR
	// document lacks them until the client mounts.
	HTMLAttrs string
	BodyAttrs string
	// attrs is the structured form DefaultDocument renders from. A pointer keeps
	// DocumentSlots comparable, as the exported fields above require.
	attrs *documentAttrs
}

// documentAttrs holds the resolved html and body attributes for one request.
type documentAttrs struct {
	html []head.Attr
	body []head.Attr
}

func (d *documentAttrs) htmlAttrs() []head.Attr {
	if d == nil {
		return nil
	}
	return d.html
}

func (d *documentAttrs) bodyAttrs() []head.Attr {
	if d == nil {
		return nil
	}
	return d.body
}

// attrText pre-renders attrs as escaped attribute text. Names were validated by
// h when the directive was built, so only values need escaping.
func attrText(attrs []head.Attr) string {
	if len(attrs) == 0 {
		return ""
	}
	var b strings.Builder
	for _, a := range attrs {
		b.WriteByte(' ')
		b.WriteString(a.Name)
		b.WriteString(`="`)
		b.WriteString(html.EscapeString(a.Value))
		b.WriteByte('"')
	}
	return b.String()
}

// DocumentFunc renders the outer HTML document shell around resolved SSR slots.
type DocumentFunc func(ctx context.Context, slots DocumentSlots) h.Node

// PanicError wraps a recovered panic value, captured stack trace, and optional
// runtime diagnostics for unified crash containment across render, flush,
// events, and app.Go.
type PanicError struct {
	Value        any
	Stack        []byte
	Route        string
	Component    string
	RequestID    string
	RecentCauses []string
}

// FWCode returns the canonical FW-CONC-PANIC code for cross-package error code inspection.
func (e *PanicError) FWCode() string {
	if e == nil {
		return ""
	}
	return string(errcode.ConcPanic)
}

// Error returns the panic message prefixed with the ConcPanic code.
func (e *PanicError) Error() string {
	if e == nil {
		return ""
	}
	if err, ok := e.Value.(error); ok {
		return "[" + string(errcode.ConcPanic) + "] " + err.Error()
	}
	if s, ok := e.Value.(string); ok {
		return "[" + string(errcode.ConcPanic) + "] " + s
	}
	return "[" + string(errcode.ConcPanic) + "] panic recovered"
}

// Unwrap returns the panic value when it is an error, so errors.Is and errors.As can see it.
func (e *PanicError) Unwrap() error {
	if e == nil {
		return nil
	}
	if err, ok := e.Value.(error); ok {
		return err
	}
	return nil
}

// New constructs a new GoWebFrameWerks App backed by mux.
// If mux is nil, a router provided via WithRouter(mux) is used, or an empty
// default router.Mux is created.
func New(mux *router.Mux, opts ...Option) *App {
	a := &App{
		mux:       mux,
		buildHash: "dev",
	}
	for _, opt := range opts {
		if fn, ok := opt.(optionFunc); ok && fn != nil {
			fn(a)
		}
	}
	if a.bootIndicator {
		a.globalCSS = append(a.globalCSS, bootIndicatorRules()...)
	}
	// An explicit WithBootCodec wins. Otherwise an RPC registry that can decode
	// JSON supplies the codec, so apps with WithRPC need not wire one by hand.
	if p, ok := a.rpcProv.(bootCodecProvider); ok && a.bootCodec == nil {
		a.bootCodec = p.BootCodec()
	}
	if a.mux == nil {
		a.mux = router.New()
	}
	return a
}

// Mux returns the application's router.Mux.
func (a *App) Mux() *router.Mux {
	if a == nil {
		return nil
	}
	return a.mux
}

// BuildHash returns the application's build hash (used for skew detection).
func (a *App) BuildHash() string {
	if a == nil {
		return ""
	}
	return a.buildHash
}

// WithRouter attaches a *router.Mux to the application. Useful with app.Mount
// (e.g. app.Mount("#app", nil, app.WithRouter(mux))) or app.New(nil, app.WithRouter(mux)).
func WithRouter(mux *router.Mux) Option {
	return optionFunc(func(a *App) {
		if mux != nil {
			a.mux = mux
		}
	})
}

// WithOnMount registers a callback invoked synchronously right after initial
// DOM mount or hydration completes, before Mount blocks waiting for shutdown.
func WithOnMount(fn func(ctx context.Context)) Option {
	return optionFunc(func(a *App) {
		a.onMount = fn
	})
}

// WithRPC attaches a shared *rpc.Registry (or RPCProvider) to the application.
func WithRPC(reg RPCProvider) Option {
	return optionFunc(func(a *App) { a.rpcProv = reg })
}

// WithSSRAdmission enables route-pattern keyed admission after guards resolve
// and before route loaders run. Admission implementations may also provide
// AcquireContext to bound loader and render work. WithSSRObserver reports
// queue wait, loader duration and first-byte timing. A nil admission leaves
// the existing behavior.
func WithSSRAdmission(admission SSRAdmission) Option {
	return optionFunc(func(a *App) { a.ssrAdmission = admission })
}

// SSRAdmissionOutcome says how SSR admission ended for one request.
type SSRAdmissionOutcome string

// SSRAdmissionOutcome values.
const (
	// SSRAdmitted means the render was admitted (or needed no admission) and ran.
	SSRAdmitted SSRAdmissionOutcome = "admitted"
	// SSRRejected means admission failed and the request got a 503. A route
	// deadline that expired while waiting is also reported as rejected.
	SSRRejected SSRAdmissionOutcome = "rejected"
	// SSRShell means admission failed (or the route deadline expired while
	// queued) and WithSSRShellFallback answered with the data-free document
	// shell instead of a 503.
	SSRShell SSRAdmissionOutcome = "shell"
	// SSRCancelled means the request context was cancelled while it waited.
	SSRCancelled SSRAdmissionOutcome = "cancelled"
)

// SSRAdmissionEvent describes one SSR route render for WithSSRObserver. It is
// delivered once per rendered route (never for redirects, denied routes or
// 404s), after the render ends and any admission capacity is released.
type SSRAdmissionEvent struct {
	// Pattern is the resolved route pattern.
	Pattern string
	// Outcome is the admission outcome.
	Outcome SSRAdmissionOutcome
	// Streamed reports whether the streamed render path served the request.
	Streamed bool
	// Queue is the time spent waiting inside SSRAdmission.Acquire.
	Queue time.Duration
	// Loader is the time spent running the route loaders and view function.
	Loader time.Duration
	// FirstByte is the time from the start of the render to the moment the
	// response head was ready to commit (streamed) or the buffered document was
	// complete (buffered).
	FirstByte time.Duration
}

// WithSSRDeadline gives every rendered route a deadline of d, counted from the
// start of the SSR render, so time spent waiting in SSRAdmission comes out of
// the budget the loaders see. A request context that already has an earlier
// deadline keeps it. Zero or negative d (the default) adds no deadline.
func WithSSRDeadline(d time.Duration) Option {
	return optionFunc(func(a *App) { a.ssrDeadline = d })
}

// ssrShellFallback is the WithSSRShellFallback configuration.
type ssrShellFallback struct {
	skip map[string]struct{}
}

// WithSSRShellFallback makes an SSR admission rejection (or a route deadline
// that expires while the request is queued) for a GET or HEAD answer 200 with
// the document shell instead of a 503. The shell is the client-render document
// (assets, nonce, head defaults and a boot payload with no route data): the
// framework runs no loader for it, and the client app boots, resolves the
// route and loads its data itself. The response carries Cache-Control: no-store
// so a degraded page is never cached, and WithSSRObserver reports SSRShell.
//
// Admission runs after route guards, so redirects, denied routes and 404s keep
// their outcome. Other methods always get the 503. skipPatterns lists route
// patterns (as given to router.Mux.Handle) that opt out and keep the 503. The
// option is off by default.
func WithSSRShellFallback(skipPatterns ...string) Option {
	return optionFunc(func(a *App) {
		cfg := &ssrShellFallback{skip: make(map[string]struct{}, len(skipPatterns))}
		for _, p := range skipPatterns {
			cfg.skip[p] = struct{}{}
		}
		a.ssrShell = cfg
	})
}

// WithSSRObserver reports queue time, loader duration, first-byte time and the
// admission outcome for every rendered route. fn runs on the request goroutine
// after the render ends, never while the framework holds a lock; it must not
// block. A nil fn leaves observation off.
func WithSSRObserver(fn func(SSRAdmissionEvent)) Option {
	return optionFunc(func(a *App) { a.ssrObserver = fn })
}

// WithParallel attaches a ParallelRunner (e.g. parallel.NewPool(reg)) to the application.
func WithParallel(p ParallelRunner) Option {
	return optionFunc(func(a *App) { a.parallel = p })
}

// WithDocument sets a custom outer HTML DocumentFunc (defaults to DefaultDocument).
func WithDocument(fn DocumentFunc) Option {
	return optionFunc(func(a *App) {
		if fn != nil {
			a.setDocFn(fn)
		}
	})
}

// WithPortalSlots declares portal targets, <div id="ID" data-fw-portal-slot="ID">,
// that SSR appends to DocumentSlots.Body, as siblings after the app root and
// before the boot scripts. DefaultDocument and any DocumentFunc that renders
// slots.Body therefore get them. An h.Portal naming one of
// the IDs mounts there, so an app does not have to replace the whole document
// with WithDocument just to add a dialog or toast slot. Empty IDs are skipped.
// On the client, an h.Portal whose target is missing from the document mounts
// into document.body instead; it does not fail.
func WithPortalSlots(ids ...string) Option {
	kept := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" {
			kept = append(kept, id)
		}
	}
	return optionFunc(func(a *App) { a.portalSlots = kept })
}

// WithGlobalCSS attaches global CSS rules (Reset, RootVars, Theme, FontFace,
// Keyframes, ImportLayered) emitted in both SSR and CSR.
func WithGlobalCSS(rules ...css.GlobalRule) Option {
	return optionFunc(func(a *App) {
		a.globalCSS = append(a.globalCSS, rules...)
	})
}

// WithOnError registers an application-level error observer notified on
// recovered panics, unhandled boundary errors, and worker crashes.
func WithOnError(fn func(ctx context.Context, err error)) Option {
	return optionFunc(func(a *App) { a.onError = fn })
}

// WithI18n enables SSR locale negotiation and reactive locale propagation.
func WithI18n(cfg i18n.Config) Option {
	return optionFunc(func(a *App) {
		a.setI18nConfig(cfg)
		// The configured DefaultLocale is what i18n.Path leaves unprefixed. Binding
		// it in the setup chain covers every SSR and streamed render.
		a.addSetup(func(ctx context.Context) context.Context {
			return i18n.WithDefaultLocale(ctx, cfg.DefaultLocale)
		})
		a.bindI18n = func(ctx context.Context, bootLocale string) context.Context {
			locale := "en"
			if bootLocale != "" {
				locale = bootLocale
			} else if cfg.DefaultLocale != "" {
				locale = cfg.DefaultLocale
			}
			ctx = i18n.WithLocale(ctx, locale)
			ctx = i18n.WithDefaultLocale(ctx, cfg.DefaultLocale)
			if cfg.Bundle != nil {
				ctx = i18n.WithBundle(ctx, cfg.Bundle)
			}
			return ctx
		}
	})
}

// bootCodecProvider is the optional interface an RPC provider implements to
// supply the boot codec. *rpc.Registry does, so app does not import rpc.
type bootCodecProvider interface {
	BootCodec() rx.Codec
}

// WithBootCodec sets the codec the js/wasm client uses to decode route-loader
// results that the server serialised into __fw_boot (the server always writes
// JSON). Without it the client cannot decode them without reflection, so every
// router.Loaded loader re-runs on hydration. When WithRPC is set and this option
// is not, the RPC registry's codec (rpc.JSONCodec) is used, so most apps need
// nothing here. An explicit codec always wins. Supply a codec whose Unmarshal
// accepts JSON otherwise; the framework core stays reflect-free. A payload that
// fails to decode falls back to running the loader. It is a no-op on the server.
func WithBootCodec(codec rx.Codec) Option {
	return optionFunc(func(a *App) { a.bootCodec = codec })
}

// BindI18n returns ctx bound to the locale and message bundle configured with
// WithI18n, exactly as the client does on mount: bootLocale wins, then the
// configured default, then "en". It returns ctx unchanged when WithI18n was
// not used. Harnesses such as testkit use it to hydrate with the real bindings.
func (a *App) BindI18n(ctx context.Context, bootLocale string) context.Context {
	if a == nil || a.bindI18n == nil {
		return ctx
	}
	return a.bindI18n(ctx, bootLocale)
}

// WithFlags attaches a feature-flag provider injected into request & client ctx.
func WithFlags(provider flags.Provider) Option {
	return optionFunc(func(a *App) {
		a.setFlagsProvider(provider)
		a.bindFlags = func(ctx context.Context, bootFlags map[string]bool) context.Context {
			if provider != nil {
				return flags.WithProvider(ctx, provider)
			}
			if len(bootFlags) > 0 {
				return flags.WithProvider(ctx, flags.NewStatic(bootFlags, nil))
			}
			return ctx
		}
	})
}

// WithBuildHash overrides the build identifier embedded in __fw_boot and headers.
func WithBuildHash(hash string) Option {
	return optionFunc(func(a *App) {
		if hash != "" {
			a.buildHash = hash
		}
	})
}

// WithSetup registers a root-scope setup hook invoked in registration order
// immediately after rx.NewRootContext (and after parallel, i18n, flags, and
// SSR RPC bindings) and before route resolution, guards, loaders, layouts,
// page rendering, and WithOnMount on both client (js/wasm) and SSR.
//
// If fn returns a non-nil context, it replaces the root context for all
// subsequent setup hooks, routes, layouts, guards, loaders, and WithOnMount.
// Multiple WithSetup options compose in registration order.
func WithSetup(fn func(context.Context) context.Context) Option {
	return optionFunc(func(a *App) { a.addSetup(fn) })
}

// addSetup chains fn after the setup hooks already registered on a.
func (a *App) addSetup(fn func(context.Context) context.Context) {
	if fn == nil {
		return
	}
	prev := a.setupFn
	if prev == nil {
		a.setupFn = fn
		return
	}
	a.setupFn = func(ctx context.Context) context.Context {
		if next := prev(ctx); next != nil {
			ctx = next
		}
		if next := fn(ctx); next != nil {
			ctx = next
		}
		return ctx
	}
}

// WithProvide registers an app-scoped dependency via rx.Provide using WithSetup,
// making val accessible to all route guards, loaders, layouts, pages, and
// WithOnMount callbacks via rx.Use / rx.MustUse without package-level globals.
func WithProvide[T any](key rx.Key[T], val T) Option {
	return WithSetup(func(ctx context.Context) context.Context {
		return rx.Provide(ctx, key, val)
	})
}

// WithProvideFactory registers an owner-aware app-scoped dependency factory via
// WithSetup. Unlike WithProvide, fn is invoked with the app's root
// rx.Owner-backed context on both client mount (js/wasm) and each SSR request,
// allowing state constructors that require a context or owner (such as
// rx.NewMemo, rx.NewDerivedList, rx.NewCommandHistory, or rx.OnCleanup) to
// provide their value in a single call. If fn is nil, WithProvideFactory is a
// no-op.
func WithProvideFactory[T any](key rx.Key[T], fn func(ctx context.Context) T) Option {
	if fn == nil {
		return optionFunc(nil)
	}
	return WithSetup(func(ctx context.Context) context.Context {
		return rx.Provide(ctx, key, fn(ctx))
	})
}

// ApplySetup executes all registered WithSetup, WithProvide, and
// WithProvideFactory hooks in registration order against ctx and returns the
// resulting context. If a hook returns nil, the previous context is preserved.
func (a *App) ApplySetup(ctx context.Context) context.Context {
	return a.applySetup(ctx)
}

func (a *App) applySetup(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.setupFn == nil {
		return ctx
	}
	if next := a.setupFn(ctx); next != nil {
		return next
	}
	return ctx
}

// DefaultDocument is the canonical Strict-CSP-safe outer HTML document shell.
func DefaultDocument(_ context.Context, s DocumentSlots) h.Node {
	lang := s.Lang
	if lang == "" {
		lang = "en"
	}
	dir := s.Dir
	if dir == "" {
		dir = "ltr"
	}
	var htmlAttrs, bodyAttrs []head.Attr
	if s.attrs != nil {
		htmlAttrs, bodyAttrs = s.attrs.html, s.attrs.body
	}
	htmlItems := make([]h.Item, 0, 2+len(htmlAttrs))
	htmlItems = append(htmlItems, h.Lang(lang), h.Dir(dir))
	for _, a := range htmlAttrs {
		htmlItems = append(htmlItems, h.Attr(a.Name, a.Value))
	}
	bodyItems := make([]h.Item, 0, 2+len(bodyAttrs))
	for _, a := range bodyAttrs {
		bodyItems = append(bodyItems, h.Attr(a.Name, a.Value))
	}
	bodyItems = append(bodyItems, s.Body, s.BootScripts)
	return h.Html(
		append(htmlItems, h.Head(
			h.Meta(h.Charset("utf-8")),
			h.Meta(h.Name("viewport"), h.Content("width=device-width, initial-scale=1")),
			s.Head,
			s.Preloads,
			s.Styles,
		), h.Body(bodyItems...))...,
	)
}

// PortalSlot declares an SSR-capable portal target element inside DocumentFunc.
func PortalSlot(id string) h.Node {
	return &view.PortalSlotNode{ID: id}
}

// captureStack captures the current goroutine stack using runtime.Stack
// directly (avoiding runtime/debug, which pulls fmt and reflect into Wasm).
func captureStack() []byte {
	if devhook.Enabled {
		if s := devhook.TakeTaskPanicStack(); s != nil {
			return s
		}
	}
	buf := make([]byte, 4096)
	n := runtime.Stack(buf, false)
	return buf[:n]
}

// reportError routes err to the nearest rx.Owner error handler and app.onError.
// An error that no handler takes is printed in dev builds (see logUnhandledDev).
func (a *App) reportError(ctx context.Context, err error) {
	if a == nil || err == nil {
		return
	}
	handled := false
	if a.onError != nil {
		a.onError(ctx, err)
		handled = true
	}
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		handled = owner.ReportError(err) || handled
	}
	if !handled {
		logUnhandledDev(err)
	}
}

// logUnhandledDev prints an error that no observer handled. It is compiled out
// of production builds; a blank page is otherwise silent unless WithOnError is set.
func logUnhandledDev(err error) {
	if devhook.Enabled {
		msg := "[fw] unhandled error (register app.WithOnError to handle it): " + err.Error()
		if pe, ok := err.(*PanicError); ok && len(pe.Stack) > 0 {
			// The Go trace has the file and line of the call that failed. The
			// browser's own stack does not: it starts where the panic was
			// recovered. One print keeps it in one console entry.
			print(msg + "\n" + panicTrace(pe.Stack))
			return
		}
		println(msg)
	}
}

// panicTrace returns a recovered panic's stack from the panic call on, without
// the frames of the recovery above it, ending in a newline. A stack without a
// panic frame is returned whole.
func panicTrace(stack []byte) string {
	s := strings.TrimRight(string(stack), "\n") + "\n"
	if i := strings.Index(s, "\npanic("); i >= 0 {
		return s[i+1:]
	}
	return s
}
