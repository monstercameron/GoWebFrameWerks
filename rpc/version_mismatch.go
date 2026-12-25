package rpc

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/buildskew"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	// HeaderFWBuild carries the client or server build identifier on RPC requests and responses.
	HeaderFWBuild = "X-FW-Build"
	// HeaderFWReloadMax carries the maximum jittered reload window in integer seconds.
	HeaderFWReloadMax = "X-FW-Reload-Max"
	// HeaderFWCorrelationID carries the originating SSR page load request ID on client RPC calls.
	HeaderFWCorrelationID = "X-FW-Correlation-ID"
)

// BuildUpdateInfo describes a detected client/server build version mismatch.
// It is an alias for internal/buildskew.Info so package app can consume the
// identical type on js/wasm without importing package rpc.
type BuildUpdateInfo = buildskew.Info

type clientConfig struct {
	buildVersion  string
	onBuildUpdate func(BuildUpdateInfo)
	interceptors  []ClientInterceptor
	cache         *QueryCache
	batcher       *batchCoalescer
	baseURL       string
	pathPrefix    string
}

// ClientOption configures an rpc.Client.
type ClientOption func(*clientConfig)

// WithClientBuildVersion configures the client build identifier sent on
// outgoing RPC requests in the X-FW-Build header.
func WithClientBuildVersion(build string) ClientOption {
	return func(c *clientConfig) {
		c.buildVersion = strings.TrimSpace(build)
	}
}

// WithOnBuildUpdate registers a callback invoked whenever an RPC response
// reports a build version mismatch, X-FW-Reload-Max header, or HTTP 426.
func WithOnBuildUpdate(fn func(BuildUpdateInfo)) ClientOption {
	return func(c *clientConfig) {
		c.onBuildUpdate = fn
	}
}

// Client holds client-side RPC transport metadata (such as build version and
// build-update callbacks) applied via WithContext or WithClient.
type Client struct {
	mu  sync.RWMutex
	cfg clientConfig
}

// NewClient constructs a Client configured with opts.
func NewClient(opts ...ClientOption) *Client {
	var cfg clientConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return &Client{cfg: cfg}
}

// BuildVersion returns the configured client build version.
func (c *Client) BuildVersion() string {
	if c == nil {
		return ""
	}
	return c.cfg.buildVersion
}

type clientKey struct{}
type clientBuildKey struct{}

// WithClient attaches c to ctx so subsequent RPC calls executed with ctx send
// X-FW-Build (if configured) and invoke c's build-update callback.
func WithClient(ctx context.Context, c *Client) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil {
		return ctx
	}
	return context.WithValue(ctx, clientKey{}, c)
}

// WithContext returns a derived context carrying c's configuration.
func (c *Client) WithContext(ctx context.Context) context.Context {
	return WithClient(ctx, c)
}

// WithBuildVersion attaches an outgoing X-FW-Build header value directly to ctx.
func WithBuildVersion(ctx context.Context, build string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, clientBuildKey{}, strings.TrimSpace(build))
}

func clientFromCtx(ctx context.Context) *Client {
	if ctx == nil {
		return nil
	}
	c, _ := ctx.Value(clientKey{}).(*Client)
	return c
}

func clientBuildFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if b, ok := ctx.Value(clientBuildKey{}).(string); ok && b != "" {
		return b
	}
	if c := clientFromCtx(ctx); c != nil {
		return c.cfg.buildVersion
	}
	return ""
}

// OnBuildUpdate subscribes fn to build version mismatch notifications scoped to
// ctx's buildskew hub (or the package default hub). The subscription is
// automatically removed when ctx is cancelled or its *rx.Owner is disposed.
func OnBuildUpdate(ctx context.Context, fn func(BuildUpdateInfo)) func() {
	if fn == nil {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return func() {}
	}
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil && owner.Disposed() {
		return func() {}
	}

	unsub := buildskew.HubFromContext(ctx).Subscribe(func(info BuildUpdateInfo) {
		if ctx.Err() != nil {
			return
		}
		fn(info)
	})
	var (
		once      sync.Once
		stopMu    sync.Mutex
		stopAfter func() bool
	)
	stop := func() {
		once.Do(func() {
			stopMu.Lock()
			sa := stopAfter
			stopAfter = nil
			stopMu.Unlock()
			if sa != nil {
				sa()
			}
			unsub()
		})
	}

	if ctx.Done() != nil {
		sa := context.AfterFunc(ctx, stop)
		stopMu.Lock()
		stopAfter = sa
		stopMu.Unlock()
		if ctx.Err() != nil {
			stop()
			return stop
		}
	}
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		owner.OnCleanup(stop)
	}
	return stop
}

type transportResponse struct {
	StatusCode int
	Build      string
	ReloadMax  string
	Revalidate string
	Body       []byte
}

func parseBuildUpdateInfo(clientBuild string, tr transportResponse) (BuildUpdateInfo, bool) {
	serverBuild := strings.TrimSpace(tr.Build)
	reloadMaxRaw := strings.TrimSpace(tr.ReloadMax)
	required := tr.StatusCode == 426
	mismatch := serverBuild != "" && clientBuild != "" && serverBuild != clientBuild
	hasReloadMax := reloadMaxRaw != ""

	if !required && !mismatch && !hasReloadMax {
		return BuildUpdateInfo{}, false
	}

	reloadMaxSeconds := 0
	if reloadMaxRaw != "" {
		if n, err := strconv.Atoi(reloadMaxRaw); err == nil && n >= 0 {
			reloadMaxSeconds = n
		}
	}

	return BuildUpdateInfo{
		ClientBuild:      clientBuild,
		ServerBuild:      serverBuild,
		ReloadMaxSeconds: reloadMaxSeconds,
		Required:         required,
		StatusCode:       tr.StatusCode,
	}, true
}

func inspectTransportResponse(ctx context.Context, tr transportResponse) {
	if tr.Revalidate != "" {
		applyRevalidateHeader(ctx, tr.Revalidate)
	}
	clientBuild := clientBuildFromContext(ctx)
	info, ok := parseBuildUpdateInfo(clientBuild, tr)
	if !ok {
		return
	}
	if c := clientFromCtx(ctx); c != nil && c.cfg.onBuildUpdate != nil {
		c.cfg.onBuildUpdate(info)
	}
	buildskew.HubFromContext(ctx).Notify(info)
}
