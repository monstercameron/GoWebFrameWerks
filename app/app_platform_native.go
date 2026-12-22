//go:build !js || !wasm

package app

import (
	"context"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// App is the shared CSR + SSR application instance.
type App struct {
	mux           *router.Mux
	rpcMu         sync.Mutex
	rpcProv       RPCProvider
	ssrAdmission  SSRAdmission
	ssrDeadline   time.Duration
	ssrObserver   func(SSRAdmissionEvent)
	ssrShell      *ssrShellFallback
	parallel      ParallelRunner
	docFn         DocumentFunc
	portalSlots   []string
	bootIndicator bool
	clientLoad    ClientLoad
	globalCSS     []css.GlobalRule
	cssExt        *cssExternal
	onError       func(ctx context.Context, err error)
	onMount       func(ctx context.Context)
	i18nCfg       i18n.Config
	hasI18n       bool
	flagsProv     flags.Provider
	bindI18n      func(ctx context.Context, bootLocale string) context.Context
	bootCodec     rx.Codec
	bindFlags     func(ctx context.Context, bootFlags map[string]bool) context.Context
	onClientStart func(ctx context.Context, buildHash string)
	onClientCrash func(err error)
	setupFn       func(context.Context) context.Context
	buildHash     string
	telemetry     *telemetryConfig
	builds        buildVersions
	// staticPaths holds the WithStaticPaths functions.
	staticPaths []func(context.Context) ([]string, error)
}

func (a *App) setDocFn(fn DocumentFunc) {
	a.docFn = fn
}

func (a *App) setI18nConfig(cfg i18n.Config) {
	a.i18nCfg = cfg
	a.hasI18n = true
}

func (a *App) setFlagsProvider(p flags.Provider) {
	a.flagsProv = p
}

func (a *App) setTelemetryConfig(cfg *telemetryConfig) {
	a.telemetry = cfg
}

// resolveDocumentFunc returns the configured DocumentFunc or DefaultDocument.
func (a *App) resolveDocumentFunc() DocumentFunc {
	if a != nil && a.docFn != nil {
		return a.docFn
	}
	return DefaultDocument
}
