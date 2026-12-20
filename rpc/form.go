package rpc

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const defaultFormEndpointPrefix = "/_rpc/form/"

type formProcConfig struct {
	endpoint     string
	redirectURL  string
	codec        Codec
	timeout      time.Duration
	maxBodyBytes int64
	maxMemory    int64
}

// FormOption configures a FormProc declared via DefineForm.
type FormOption func(*formProcConfig)

// WithFormEndpoint overrides the default HTML form POST action path
// ("/_rpc/form/<name>").
func WithFormEndpoint(endpoint string) FormOption {
	return func(c *formProcConfig) {
		if s := strings.TrimSpace(endpoint); s != "" {
			c.endpoint = s
		}
	}
}

// WithFormRedirect sets the default safe same-origin redirect path used after a
// non-JSON HTML form POST succeeds.
func WithFormRedirect(path string) FormOption {
	return func(c *formProcConfig) {
		c.redirectURL = strings.TrimSpace(path)
	}
}

// WithFormCodec overrides the default JSON codec used for the typed RPC endpoint.
func WithFormCodec(codec Codec) FormOption {
	return func(c *formProcConfig) {
		if codec != nil {
			c.codec = codec
		}
	}
}

// WithFormTimeout overrides the default 30s server execution timeout for the form.
func WithFormTimeout(d time.Duration) FormOption {
	return func(c *formProcConfig) {
		if d > 0 {
			c.timeout = d
		}
	}
}

// WithFormMaxBodyBytes overrides the default form POST body size limit.
func WithFormMaxBodyBytes(n int64) FormOption {
	return func(c *formProcConfig) {
		if n > 0 {
			c.maxBodyBytes = n
		}
	}
}

// WithFormMaxMemory sets the memory threshold for parsing multipart/form-data
// submissions before spilling to temp files.
func WithFormMaxMemory(n int64) FormOption {
	return func(c *formProcConfig) {
		if n > 0 {
			c.maxMemory = n
		}
	}
}

// FormProc declares a SvelteKit-style progressive remote form contract that
// works via plain HTML POST before Wasm loads and upgrades seamlessly to typed
// JSON RPC after Wasm hydrates.
type FormProc[In, Out any] struct {
	Name         string
	Endpoint     string
	redirectURL  string
	codec        Codec
	timeout      time.Duration
	maxBodyBytes int64
	maxMemory    int64
}

// DefineForm declares a typed progressive remote form with the given RPC name.
// By default its plain HTML form endpoint is "/_rpc/form/<name>".
func DefineForm[In, Out any](name string, opts ...FormOption) FormProc[In, Out] {
	if !isValidProcName(name) {
		panic(errcode.New(errcode.RPCInvalidName, "invalid rpc form name: "+name, nil))
	}
	cfg := formProcConfig{
		endpoint: defaultFormEndpointPrefix + name,
		codec:    defaultCodec,
		timeout:  defaultTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.codec == nil {
		cfg.codec = defaultCodec
	}
	return FormProc[In, Out]{
		Name:         name,
		Endpoint:     cfg.endpoint,
		redirectURL:  cfg.redirectURL,
		codec:        cfg.codec,
		timeout:      cfg.timeout,
		maxBodyBytes: cfg.maxBodyBytes,
		maxMemory:    cfg.maxMemory,
	}
}

func (p FormProc[In, Out]) meta() *procMeta {
	codec := p.codec
	if codec == nil {
		codec = defaultCodec
	}
	timeout := p.timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxBody := p.maxBodyBytes
	if maxBody <= 0 {
		maxBody = defaultMaxBodyBytes
	}
	return &procMeta{
		name:         p.Name,
		kind:         KindAction,
		codec:        codec,
		timeout:      timeout,
		maxBodyBytes: maxBody,
	}
}

// Call invokes the form's typed JSON RPC action endpoint. Calling a form action
// during an SSR GET render is forbidden and returns errcode.RPCActionInSSR.
func (p FormProc[In, Out]) Call(ctx context.Context, in In) (Out, error) {
	var zero Out
	if !isValidProcName(p.Name) {
		return zero, errcode.New(errcode.RPCInvalidName, "invalid rpc form name: "+p.Name, nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if IsSSR(ctx) {
		return zero, errcode.New(errcode.RPCActionInSSR, "rpc.Form called during SSR GET: "+p.Name, nil)
	}
	m := p.meta()
	if fn, ok := transportFromContext(ctx); ok {
		var startMs float64
		if devhook.Enabled {
			startMs = devhook.NowMs()
		}
		var out Out
		err := fn(ctx, m.name, KindAction, m.codec, in, &out)
		if devhook.Enabled {
			devhook.TraceSpan("RPC", "rpc."+m.name, "secondary-light", startMs, "POST")
		}
		if err != nil {
			return zero, err
		}
		return out, nil
	}
	if dispatch, ok := ssrDispatcherFromContext(ctx); ok {
		v, err := dispatch(ctx, m, in)
		if err != nil {
			return zero, err
		}
		if v == nil {
			return zero, nil
		}
		return v.(Out), nil
	}
	rawIn, err := m.codec.Marshal(in)
	if err != nil {
		return zero, errcode.New(errcode.RPCBadRequest, "failed to encode form input", err)
	}
	var out Out
	if err := callTransport(ctx, m, rawIn, &out); err != nil {
		return zero, err
	}
	return out, nil
}

// FormResult captures a reactive snapshot of a progressive form's state.
type FormResult[Out any] struct {
	Pending   bool
	Data      Out
	HasData   bool
	Err       error
	Submitted bool
}

type useFormBaseConfig struct {
	client      *Client
	cache       *QueryCache
	invalidates []string
	onError     func(error)
}

type useFormConfig[In, Out any] struct {
	useFormBaseConfig
	validate  func(in In) error
	onSuccess func(out Out)
}

// UseFormOption configures a FormHandle created by UseForm.
type UseFormOption interface {
	applyFormAny(any)
}

type commonFormOpt func(*useFormBaseConfig)

func (f commonFormOpt) applyFormAny(dst any) {
	if base, ok := dst.(*useFormBaseConfig); ok {
		f(base)
	}
}

type typedFormOpt func(any)

func (f typedFormOpt) applyFormAny(dst any) {
	f(dst)
}

// WithFormClient attaches an RPC Client to requests executed by the FormHandle.
func WithFormClient(client *Client) UseFormOption {
	return commonFormOpt(func(c *useFormBaseConfig) {
		c.client = client
	})
}

// WithFormCache overrides the QueryCache invalidated when the form succeeds.
func WithFormCache(cache *QueryCache) UseFormOption {
	return commonFormOpt(func(c *useFormBaseConfig) {
		c.cache = cache
	})
}

// WithFormInvalidates schedules cache tag invalidation on the active QueryCache
// whenever the form submission succeeds.
func WithFormInvalidates(tags ...string) UseFormOption {
	return commonFormOpt(func(c *useFormBaseConfig) {
		c.invalidates = append(c.invalidates, tags...)
	})
}

// WithFormOnError registers a callback invoked when input building, validation,
// or RPC submission fails.
func WithFormOnError(fn func(error)) UseFormOption {
	return commonFormOpt(func(c *useFormBaseConfig) {
		c.onError = fn
	})
}

// WithFormValidate registers a client-side validation hook executed before the
// typed RPC submission is sent.
func WithFormValidate[In, Out any](fn func(in In) error) UseFormOption {
	return typedFormOpt(func(dst any) {
		if cfg, ok := dst.(*useFormConfig[In, Out]); ok {
			cfg.validate = fn
		}
	})
}

// WithFormOnSuccess registers a callback invoked after the form submission
// succeeds and configured cache tags have been invalidated.
func WithFormOnSuccess[In, Out any](fn func(out Out)) UseFormOption {
	return typedFormOpt(func(dst any) {
		if cfg, ok := dst.(*useFormConfig[In, Out]); ok {
			cfg.onSuccess = fn
		}
	})
}

// FormHandle manages progressive enhancement state for a FormProc. It renders
// real <form method="post" action="/_rpc/form/<name>"> attributes during SSR and
// intercepts submits post-hydration to execute typed RPC calls with validation
// and reactive state updates.
type FormHandle[In, Out any] struct {
	ctx         context.Context
	scopeCtx    context.Context
	owner       *rx.Owner
	proc        FormProc[In, Out]
	buildInput  func() (In, error)
	client      *Client
	cache       *QueryCache
	invalidates []string
	validate    func(in In) error
	onSuccess   func(out Out)
	onError     func(error)

	mu           sync.Mutex
	inFlight     int
	submitting   bool
	pendingSig   *rx.Signal[bool]
	dataSig      *rx.Signal[Out]
	hasDataSig   *rx.Signal[bool]
	errSig       *rx.Signal[error]
	submittedSig *rx.Signal[bool]
}

// UseForm constructs a reactive FormHandle bound to ctx's *rx.Owner.
func UseForm[In, Out any](
	ctx context.Context,
	proc FormProc[In, Out],
	buildInput func() (In, error),
	opts ...UseFormOption,
) *FormHandle[In, Out] {
	if ctx == nil {
		ctx = context.Background()
	}
	var cfg useFormConfig[In, Out]
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if common, ok := opt.(commonFormOpt); ok {
			common.applyFormAny(&cfg.useFormBaseConfig)
		} else {
			opt.applyFormAny(&cfg)
		}
	}

	cache := cfg.cache
	if cache == nil {
		if c, ok := QueryCacheFromContext(ctx); ok {
			cache = c
		}
	}

	scopeCtx := jsutil.WithoutEventDispatch(ctx)
	owner, hasOwner := rx.OwnerFromContext(ctx)
	if hasOwner && owner != nil {
		var cancel context.CancelFunc
		scopeCtx, cancel = context.WithCancel(scopeCtx)
		if owner.Disposed() {
			cancel()
		} else {
			owner.OnCleanup(cancel)
		}
	}

	var zero Out
	return &FormHandle[In, Out]{
		ctx:          ctx,
		scopeCtx:     scopeCtx,
		owner:        owner,
		proc:         proc,
		buildInput:   buildInput,
		client:       cfg.client,
		cache:        cache,
		invalidates:  dedupNonEmptyStrings(cfg.invalidates),
		validate:     cfg.validate,
		onSuccess:    cfg.onSuccess,
		onError:      cfg.onError,
		pendingSig:   rx.New(false),
		dataSig:      rx.NewEqual(zero, func(_, _ Out) bool { return false }),
		hasDataSig:   rx.New(false),
		errSig:       rx.NewEqual[error](nil, func(a, b error) bool { return a == b }),
		submittedSig: rx.New(false),
	}
}

func (fh *FormHandle[In, Out]) batch(fn func()) {
	if fh.ctx != nil {
		if rt, ok := rx.RuntimeFromContext(fh.ctx); ok && rt != nil {
			rt.Batch(fn)
			return
		}
	}
	fn()
}

// Form returns the h.Item attributes to spread onto h.Form(...) so SSR emits
// a real working <form method="post" action="/_rpc/form/<name>"> and hydrated
// Wasm intercepts submit to run the typed RPC procedure.
func (fh *FormHandle[In, Out]) Form() h.Item {
	if fh == nil {
		return nil
	}
	return h.Group(
		h.Attr("method", "post"),
		h.Action(fh.proc.Endpoint),
		h.OnSubmit(func(e h.Event) {
			e.PreventDefault()
			fh.Submit()
		}),
	)
}

// FormActionPath returns the plain HTML POST endpoint for the form.
func (fh *FormHandle[In, Out]) FormActionPath() string {
	if fh == nil {
		return ""
	}
	return fh.proc.Endpoint
}

// FormMethod returns the HTML form HTTP method ("post").
func (fh *FormHandle[In, Out]) FormMethod() string {
	return "post"
}

// HandleSubmit invokes preventDefault (if non-nil) and triggers an async RPC
// form submission.
func (fh *FormHandle[In, Out]) HandleSubmit(preventDefault func()) {
	if preventDefault != nil {
		preventDefault()
	}
	fh.Submit()
}

// Submit launches an owner-scoped asynchronous form submission.
func (fh *FormHandle[In, Out]) Submit() {
	if fh == nil || fh.scopeCtx.Err() != nil || (fh.owner != nil && fh.owner.Disposed()) {
		return
	}
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				var cause error
				if e, ok := rec.(error); ok {
					cause = e
				}
				rerr := errcode.New(errcode.ConcPanic, "panic in rpc.UseForm", cause)
				if fh.owner != nil {
					fh.owner.ReportError(rerr)
				}
			}
		}()
		_, _ = fh.SubmitSync(fh.scopeCtx)
	}()
}

// claimSubmit marks a submission as running and reports false when another one
// already holds the form.
func (fh *FormHandle[In, Out]) claimSubmit() bool {
	fh.mu.Lock()
	defer fh.mu.Unlock()
	if fh.submitting {
		return false
	}
	fh.submitting = true
	return true
}

// releaseSubmit clears the mark set by claimSubmit once a submission returns.
func (fh *FormHandle[In, Out]) releaseSubmit() {
	fh.mu.Lock()
	fh.submitting = false
	fh.mu.Unlock()
}

// SubmitSync builds input, runs any configured client validator, calls the
// form's typed RPC endpoint, updates reactive state, and invalidates any
// configured QueryCache tags on success.
func (fh *FormHandle[In, Out]) SubmitSync(ctx context.Context) (Out, error) {
	var zero Out
	if fh == nil {
		return zero, errcode.New(errcode.RPCUnregistered, "rpc form handle is nil", nil)
	}
	if ctx == nil {
		ctx = fh.scopeCtx
	}

	// One submission at a time: a second call while the first is in flight would
	// send the same form twice, so it is refused before any input is built.
	if !fh.claimSubmit() {
		return zero, errcode.New(errcode.RPCFormBusy, "rpc form submission already in flight", nil)
	}
	defer fh.releaseSubmit()

	var in In
	if fh.buildInput != nil {
		var err error
		in, err = fh.buildInput()
		if err != nil {
			fh.batch(func() {
				fh.errSig.Set(err)
				fh.submittedSig.Set(true)
			})
			if fh.onError != nil {
				fh.onError(err)
			}
			return zero, err
		}
	}
	if fh.validate != nil {
		if err := fh.validate(in); err != nil {
			fh.batch(func() {
				fh.errSig.Set(err)
				fh.submittedSig.Set(true)
			})
			if fh.onError != nil {
				fh.onError(err)
			}
			return zero, err
		}
	}

	callCtx := ctx
	if fh.client != nil {
		callCtx = WithClient(callCtx, fh.client)
	}
	if fh.cache != nil {
		callCtx = ProvideQueryCache(callCtx, fh.cache)
	}

	fh.mu.Lock()
	fh.inFlight++
	fh.batch(func() {
		fh.errSig.Set(nil)
		fh.pendingSig.Set(true)
	})
	fh.mu.Unlock()

	out, err := fh.proc.Call(callCtx, in)

	fh.mu.Lock()
	if fh.inFlight > 0 {
		fh.inFlight--
	}
	pending := fh.inFlight > 0
	fh.batch(func() {
		fh.pendingSig.Set(pending)
		fh.submittedSig.Set(true)
		if err != nil {
			fh.errSig.Set(err)
		} else {
			fh.dataSig.Set(out)
			fh.hasDataSig.Set(true)
			fh.errSig.Set(nil)
		}
	})
	fh.mu.Unlock()

	if err != nil {
		if fh.onError != nil {
			fh.onError(err)
		}
		return zero, err
	}
	if fh.cache != nil && len(fh.invalidates) > 0 {
		fh.cache.InvalidateTags(fh.invalidates...)
	}
	if fh.onSuccess != nil {
		fh.onSuccess(out)
	}
	return out, nil
}

// IsPending reports whether a submission is currently in flight and subscribes t.
func (fh *FormHandle[In, Out]) IsPending(t *rx.Track) bool {
	if fh == nil {
		return false
	}
	return fh.pendingSig.Get(t)
}

// Data returns the most recent successful submission result and whether one
// exists, and subscribes t.
func (fh *FormHandle[In, Out]) Data(t *rx.Track) (Out, bool) {
	if fh == nil || !fh.hasDataSig.Get(t) {
		var zero Out
		return zero, false
	}
	return fh.dataSig.Get(t), true
}

// Err returns the most recent submission or validation error, if any, and
// subscribes t.
func (fh *FormHandle[In, Out]) Err(t *rx.Track) error {
	if fh == nil {
		return nil
	}
	return fh.errSig.Get(t)
}

// IsSubmitted reports whether the form has been submitted at least once since
// creation or the last Reset, and subscribes t.
func (fh *FormHandle[In, Out]) IsSubmitted(t *rx.Track) bool {
	if fh == nil {
		return false
	}
	return fh.submittedSig.Get(t)
}

// Result returns a reactive FormResult snapshot and subscribes t to all fields.
func (fh *FormHandle[In, Out]) Result(t *rx.Track) FormResult[Out] {
	if fh == nil {
		return FormResult[Out]{}
	}
	data, hasData := fh.Data(t)
	return FormResult[Out]{
		Pending:   fh.IsPending(t),
		Data:      data,
		HasData:   hasData,
		Err:       fh.Err(t),
		Submitted: fh.IsSubmitted(t),
	}
}

// Reset clears the form's result, error, and submitted state.
func (fh *FormHandle[In, Out]) Reset() {
	if fh == nil {
		return
	}
	var zero Out
	fh.batch(func() {
		fh.dataSig.Set(zero)
		fh.hasDataSig.Set(false)
		fh.errSig.Set(nil)
		fh.submittedSig.Set(false)
	})
}
