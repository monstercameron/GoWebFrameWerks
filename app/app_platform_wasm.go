//go:build js && wasm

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
// Server-only fields (DocumentFunc, i18n.Config, flags.Provider, *telemetryConfig)
// are omitted on js/wasm so unused server options and their reflection type
// metadata are dead-code eliminated in minimal client binaries.
type App struct {
	mux           *router.Mux
	rpcMu         sync.Mutex
	rpcProv       RPCProvider
	ssrAdmission  SSRAdmission
	ssrDeadline   time.Duration
	ssrObserver   func(SSRAdmissionEvent)
	ssrShell      *ssrShellFallback
	parallel      ParallelRunner
	portalSlots   []string
	bootIndicator bool
	clientLoad    ClientLoad
	globalCSS     []css.GlobalRule
	cssExt        *cssExternal
	onError       func(ctx context.Context, err error)
	onMount       func(ctx context.Context)
	bindI18n      func(ctx context.Context, bootLocale string) context.Context
	bootCodec     rx.Codec
	bootCodecMsg  sync.Once
	bindFlags     func(ctx context.Context, bootFlags map[string]bool) context.Context
	onClientStart func(ctx context.Context, buildHash string)
	onClientCrash func(err error)
	setupFn       func(context.Context) context.Context
	buildHash     string
}

func (*App) setDocFn(DocumentFunc)               {}
func (*App) setI18nConfig(i18n.Config)           {}
func (*App) setFlagsProvider(flags.Provider)     {}
func (*App) setTelemetryConfig(*telemetryConfig) {}
