package i18n_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestLazyCatalogInitialAndGuards(t *testing.T) {
	ctx, _ := rx.NewRootContext(context.Background())
	lc := i18n.NewLazyCatalog(ctx, "en", map[string]i18n.Catalog{
		"en": {
			Messages: map[string]string{"hello": "Hello, {name}!"},
			Plurals: map[string]i18n.PluralForms{
				"items": {One: "{count} item", Other: "{count} items"},
			},
		},
	})

	if !lc.IsLoaded("en") || !lc.IsLoaded("EN") {
		t.Fatalf("expected initial locale en to be loaded")
	}
	if lc.IsLoaded("fr") {
		t.Fatalf("expected unregistered locale fr not to be loaded")
	}
	if lc.IsLoading(rx.Untracked()) {
		t.Fatalf("expected initial Loading() == false")
	}
	if err := lc.Err(rx.Untracked()); err != nil {
		t.Fatalf("expected initial Error() == nil, got %v", err)
	}
	if got := lc.Locale(rx.Untracked()); got != "en" {
		t.Fatalf("Locale().Peek() = %q, want en", got)
	}

	boundCtx := lc.Context(ctx)
	if got := i18n.T(boundCtx, "hello", i18n.Str("name", "Ada")); got != "Hello, Ada!" {
		t.Fatalf("T(hello) = %q, want %q", got, "Hello, Ada!")
	}
	if got := i18n.Plural(boundCtx, "items", 2); got != "2 items" {
		t.Fatalf("Plural(items, 2) = %q, want %q", got, "2 items")
	}

	// Idempotent initial load and SwitchLocale to initial locale without loader.
	if err := lc.Load(ctx, "en"); err != nil {
		t.Fatalf("Load(en) returned error: %v", err)
	}
	if err := lc.SwitchLocale(ctx, "en"); err != nil {
		t.Fatalf("SwitchLocale(en) returned error: %v", err)
	}

	// Empty / nil guards must not panic.
	var nilLC *i18n.LazyCatalog
	if nilLC.Bundle() != nil || nilLC.IsLoaded("en") || nilLC.IsRouteLoaded("/a", "en") {
		t.Fatalf("nil LazyCatalog accessors returned unexpected truthy value")
	}
	if nilLC.IsLoading(rx.Untracked()) || nilLC.Err(rx.Untracked()) != nil {
		t.Fatalf("nil LazyCatalog reactive getters returned unexpected state")
	}
	if err := nilLC.Load(ctx, "en"); err == nil {
		t.Fatalf("expected error from nil LazyCatalog.Load")
	}
	if err := nilLC.LoadRoute(ctx, "/a", "en"); err == nil {
		t.Fatalf("expected error from nil LazyCatalog.LoadRoute")
	}
	if err := nilLC.SwitchLocale(ctx, "en"); err == nil {
		t.Fatalf("expected error from nil LazyCatalog.SwitchLocale")
	}
	nilLC.RegisterLoader("en", func(context.Context, string) (i18n.Catalog, error) { return i18n.Catalog{}, nil })
	nilLC.RegisterRouteLoader("/a", "en", func(context.Context, string) (i18n.Catalog, error) { return i18n.Catalog{}, nil })

	if err := lc.Load(ctx, ""); err == nil {
		t.Fatalf("expected error for empty locale in Load")
	}
	if err := lc.LoadRoute(ctx, "", "en"); err == nil {
		t.Fatalf("expected error for empty routePrefix in LoadRoute")
	}
	if err := lc.LoadRoute(ctx, "/a", ""); err == nil {
		t.Fatalf("expected error for empty locale in LoadRoute")
	}
	if err := lc.SwitchLocale(ctx, ""); err == nil {
		t.Fatalf("expected error for empty locale in SwitchLocale")
	}
}

func TestLazyCatalogSingleFlightDeduplication(t *testing.T) {
	ctx, _ := rx.NewRootContext(context.Background())
	lc := i18n.NewLazyCatalog(ctx, "en", nil)

	var loadingHistory []bool
	var histMu sync.Mutex
	rx.WatchSync(ctx, func(tr *rx.Track) {
		v := lc.IsLoading(tr)
		histMu.Lock()
		loadingHistory = append(loadingHistory, v)
		histMu.Unlock()
	})

	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	lc.RegisterLoader("fr", func(loaderCtx context.Context, locale string) (i18n.Catalog, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
		case <-loaderCtx.Done():
			return i18n.Catalog{}, loaderCtx.Err()
		}
		return i18n.Catalog{
			Messages: map[string]string{"welcome": "Bienvenue, {name}!"},
		}, nil
	})

	const callers = 8
	errs := make([]error, callers)
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func(idx int) {
			defer wg.Done()
			// Mix tag casing to verify normalized coalescing.
			loc := "fr"
			if idx%2 == 1 {
				loc = "FR"
			}
			errs[idx] = lc.Load(ctx, loc)
		}(i)
	}

	<-started
	if !lc.IsLoading(rx.Untracked()) {
		t.Fatalf("expected Loading() == true while single-flight load is in progress")
	}
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("loader invocations = %d, want 1", got)
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d got unexpected error: %v", i, err)
		}
	}
	if !lc.IsLoaded("fr") {
		t.Fatalf("expected fr to be marked loaded")
	}
	if lc.IsLoading(rx.Untracked()) {
		t.Fatalf("expected Loading() == false after load completes")
	}
	if err := lc.Err(rx.Untracked()); err != nil {
		t.Fatalf("expected Error() == nil after success, got %v", err)
	}

	// Cached subsequent call must not invoke loader again.
	if err := lc.Load(ctx, "fr"); err != nil {
		t.Fatalf("cached Load(fr) failed: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("loader invocations after cached Load = %d, want 1", got)
	}

	histMu.Lock()
	defer histMu.Unlock()
	if !slices.Equal(loadingHistory, []bool{false, true, false}) {
		t.Fatalf("Loading() history = %v, want [false true false]", loadingHistory)
	}
}

func TestLazyCatalogLoadRoute(t *testing.T) {
	ctx, _ := rx.NewRootContext(context.Background())
	lc := i18n.NewLazyCatalog(ctx, "en", map[string]i18n.Catalog{
		"en": {
			Messages: map[string]string{
				"app.title": "GoWebFrameWerks",
			},
		},
	})
	boundCtx := lc.Context(ctx)

	var dashCalls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	lc.RegisterRouteLoader("/dashboard", "en", func(loaderCtx context.Context, locale string) (i18n.Catalog, error) {
		if dashCalls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
		case <-loaderCtx.Done():
			return i18n.Catalog{}, loaderCtx.Err()
		}
		return i18n.Catalog{
			Messages: map[string]string{
				"dashboard.heading": "Overview for {user}",
			},
			Plurals: map[string]i18n.PluralForms{
				"dashboard.alerts": {One: "1 alert", Other: "{count} alerts"},
			},
		}, nil
	})

	// Reactive BindT on active locale updates once route bundle merges.
	headingMemo := rx.NewMemo(boundCtx, lc.BindT(boundCtx, "dashboard.heading", i18n.Str("user", "Sam")))
	if got := headingMemo.Get(rx.Untracked()); got != "dashboard.heading" {
		t.Fatalf("pre-load BindT = %q, want key fallback", got)
	}

	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			path := "/dashboard"
			if idx%2 == 1 {
				// Sub-route matches registered /dashboard prefix.
				path = "/dashboard/metrics"
			}
			errs[idx] = lc.LoadRoute(boundCtx, path, "en")
		}(i)
	}

	<-started
	close(release)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("LoadRoute caller %d failed: %v", i, err)
		}
	}
	if got := dashCalls.Load(); got != 1 {
		t.Fatalf("route loader invocations = %d, want 1", got)
	}
	if !lc.IsRouteLoaded("/dashboard", "en") || !lc.IsRouteLoaded("/dashboard/users", "en") {
		t.Fatalf("expected /dashboard route to be marked loaded")
	}
	// Idempotent subsequent call on same or sub-path.
	if err := lc.LoadRoute(boundCtx, "/dashboard/settings", "en"); err != nil {
		t.Fatalf("idempotent LoadRoute failed: %v", err)
	}
	if got := dashCalls.Load(); got != 1 {
		t.Fatalf("route loader invocations after idempotent call = %d, want 1", got)
	}

	rx.Flush(boundCtx)
	if got := headingMemo.Get(rx.Untracked()); got != "Overview for Sam" {
		t.Fatalf("post-LoadRoute BindT = %q, want %q", got, "Overview for Sam")
	}
	if got := i18n.T(boundCtx, "app.title"); got != "GoWebFrameWerks" {
		t.Fatalf("base key clobbered: got %q, want %q", got, "GoWebFrameWerks")
	}
	if got := i18n.Plural(boundCtx, "dashboard.alerts", 3); got != "3 alerts" {
		t.Fatalf("Plural(dashboard.alerts, 3) = %q, want %q", got, "3 alerts")
	}

	// Unregistered route must error without marking loaded.
	if err := lc.LoadRoute(boundCtx, "/admin", "en"); err == nil {
		t.Fatalf("expected error for unregistered route /admin")
	}
	if lc.IsRouteLoaded("/admin", "en") {
		t.Fatalf("expected /admin not to be marked loaded")
	}
}

func TestLazyCatalogSwitchLocaleAtomicNoFlash(t *testing.T) {
	ctx, _ := rx.NewRootContext(context.Background())
	ctx = i18n.WithLocale(ctx, "en")
	lc := i18n.NewLazyCatalog(ctx, "en", map[string]i18n.Catalog{
		"en": {
			Messages: map[string]string{
				"nav.home": "Home",
				"nav.docs": "Docs",
			},
		},
	})
	ctx = lc.Context(ctx)

	var observed []string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, i18n.BindT(ctx, "nav.home")(tr))
	})
	if !slices.Equal(observed, []string{"Home"}) {
		t.Fatalf("initial observed = %v, want [Home]", observed)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	lc.RegisterLoader("es-MX", func(loaderCtx context.Context, locale string) (i18n.Catalog, error) {
		close(started)
		<-release
		return i18n.Catalog{
			Messages: map[string]string{
				"nav.home": "Inicio",
				"nav.docs": "Documentación",
			},
		}, nil
	})

	done := make(chan error, 1)
	go func() {
		done <- lc.SwitchLocale(ctx, "es-MX")
	}()

	<-started
	// While es-MX is still loading, active locale must remain "en" (no missing-key flash).
	if got := i18n.Locale(ctx)(rx.Untracked()); got != "en" {
		t.Fatalf("locale switched prematurely to %q while loading", got)
	}
	if got := i18n.T(ctx, "nav.home"); got != "Home" {
		t.Fatalf("T(nav.home) while loading = %q, want Home", got)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("SwitchLocale(es-MX) failed: %v", err)
	}
	rx.Flush(ctx)

	if got := i18n.Locale(ctx)(rx.Untracked()); got != "es-MX" {
		t.Fatalf("active locale = %q, want es-MX", got)
	}
	if got := i18n.T(ctx, "nav.docs"); got != "Documentación" {
		t.Fatalf("T(nav.docs) = %q, want Documentación", got)
	}
	// Reactive observer went directly from "Home" -> "Inicio" with zero missing-key intermediate.
	if !slices.Equal(observed, []string{"Home", "Inicio"}) {
		t.Fatalf("observed translations = %v, want [Home Inicio]", observed)
	}
}

func TestLazyCatalogErrorPropagationAndRetry(t *testing.T) {
	ctx, _ := rx.NewRootContext(context.Background())
	lc := i18n.NewLazyCatalog(ctx, "en", map[string]i18n.Catalog{
		"en": {Messages: map[string]string{"greeting": "Hello"}},
	})
	ctx = lc.Context(ctx)

	transientErr := errors.New("network timeout")
	var attempt atomic.Int32
	lc.RegisterLoader("de", func(loaderCtx context.Context, locale string) (i18n.Catalog, error) {
		if attempt.Add(1) == 1 {
			return i18n.Catalog{}, transientErr
		}
		return i18n.Catalog{
			Messages: map[string]string{"greeting": "Hallo"},
		}, nil
	})

	var errHistory []error
	rx.WatchSync(ctx, func(tr *rx.Track) {
		errHistory = append(errHistory, lc.Err(tr))
	})

	// First attempt fails: SwitchLocale must NOT switch locale.
	err := lc.SwitchLocale(ctx, "de")
	if !errors.Is(err, transientErr) {
		t.Fatalf("first SwitchLocale(de) error = %v, want %v", err, transientErr)
	}
	if lc.IsLoaded("de") {
		t.Fatalf("expected de not to be loaded after failure")
	}
	if lc.IsLoading(rx.Untracked()) {
		t.Fatalf("expected Loading() == false after failure")
	}
	if got := i18n.Locale(ctx)(rx.Untracked()); got != "en" {
		t.Fatalf("locale changed to %q on failed SwitchLocale, want en", got)
	}
	if gotErr := lc.Err(rx.Untracked()); !errors.Is(gotErr, transientErr) {
		t.Fatalf("Error() = %v, want %v", gotErr, transientErr)
	}

	// Retry succeeds and clears Error().
	if err := lc.SwitchLocale(ctx, "de"); err != nil {
		t.Fatalf("retry SwitchLocale(de) failed: %v", err)
	}
	if !lc.IsLoaded("de") {
		t.Fatalf("expected de to be loaded after retry")
	}
	if gotErr := lc.Err(rx.Untracked()); gotErr != nil {
		t.Fatalf("Error() after retry = %v, want nil", gotErr)
	}
	if got := i18n.T(ctx, "greeting"); got != "Hallo" {
		t.Fatalf("T(greeting) = %q, want Hallo", got)
	}
	if len(errHistory) < 3 || errHistory[0] != nil || !errors.Is(errHistory[1], transientErr) || errHistory[len(errHistory)-1] != nil {
		t.Fatalf("unexpected Error() history: %v", errHistory)
	}

	// Unregistered locale reports error and clears on subsequent valid load.
	if err := lc.Load(ctx, "jp"); err == nil {
		t.Fatalf("expected error for unregistered locale jp")
	}
	if lc.Err(rx.Untracked()) == nil {
		t.Fatalf("expected Error() to report missing loader error")
	}
}

func TestLazyCatalogCancellationAndPartialCoalescing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, _ := rx.NewRootContext(context.Background())
		lc := i18n.NewLazyCatalog(ctx, "en", nil)

		var attempt atomic.Int32
		loaderStarted := make(chan struct{})
		loaderCancelled := make(chan struct{})
		releaseSecond := make(chan struct{})

		lc.RegisterLoader("it", func(loaderCtx context.Context, locale string) (i18n.Catalog, error) {
			n := attempt.Add(1)
			if n == 1 {
				close(loaderStarted)
				<-loaderCtx.Done()
				close(loaderCancelled)
				return i18n.Catalog{}, loaderCtx.Err()
			}
			<-releaseSecond
			return i18n.Catalog{
				Messages: map[string]string{"hi": "Ciao"},
			}, nil
		})

		// 1. Single caller cancels -> loader context is cancelled and retry works.
		c1, cancel1 := context.WithCancel(ctx)
		errCh := make(chan error, 1)
		go func() {
			errCh <- lc.Load(c1, "it")
		}()
		<-loaderStarted
		cancel1()

		if err := <-errCh; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled Load error = %v, want context.Canceled", err)
		}
		select {
		case <-loaderCancelled:
		case <-time.After(2 * time.Second):
			t.Fatalf("loader context was not cancelled when sole caller cancelled")
		}
		if lc.IsLoaded("it") {
			t.Fatalf("expected cancelled locale not to be marked loaded")
		}
		if lc.IsLoading(rx.Untracked()) {
			t.Fatalf("expected Loading() == false after cancellation")
		}

		// 2. Two coalesced callers: caller A cancels, caller B keeps waiting and succeeds.
		cA, cancelA := context.WithCancel(ctx)
		cB := ctx
		resA := make(chan error, 1)
		resB := make(chan error, 1)

		go func() { resA <- lc.Load(cA, "it") }()
		go func() { resB <- lc.Load(cB, "it") }()

		// Give goroutines a moment to coalesce, then cancel only A.
		time.Sleep(10 * time.Millisecond)
		cancelA()

		if err := <-resA; !errors.Is(err, context.Canceled) {
			t.Fatalf("caller A error = %v, want context.Canceled", err)
		}
		close(releaseSecond)
		if err := <-resB; err != nil {
			t.Fatalf("caller B failed after A cancelled: %v", err)
		}
		if !lc.IsLoaded("it") {
			t.Fatalf("expected it to be loaded for surviving caller B")
		}
		if got := attempt.Load(); got != 2 {
			t.Fatalf("loader attempt count = %d, want 2", got)
		}
	})
}

func TestLazyCatalogConcurrentSafety(t *testing.T) {
	ctx, _ := rx.NewRootContext(context.Background())
	lc := i18n.NewLazyCatalog(ctx, "en", map[string]i18n.Catalog{
		"en": {Messages: map[string]string{"base": "Base"}},
	})
	boundCtx := lc.Context(ctx)

	locales := []string{"fr", "de", "es"}
	for _, loc := range locales {
		l := loc
		lc.RegisterLoader(l, func(loaderCtx context.Context, _ string) (i18n.Catalog, error) {
			return i18n.Catalog{
				Messages: map[string]string{"base": "Base-" + l},
			}, nil
		})
		lc.RegisterRouteLoader("/settings", l, func(loaderCtx context.Context, _ string) (i18n.Catalog, error) {
			return i18n.Catalog{
				Messages: map[string]string{"settings.title": "Settings-" + l},
			}, nil
		})
	}

	var wg sync.WaitGroup
	for g := 0; g < 12; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			loc := locales[id%len(locales)]
			for i := 0; i < 20; i++ {
				_ = lc.Load(boundCtx, loc)
				_ = lc.LoadRoute(boundCtx, "/settings", loc)
				if i%3 == 0 {
					_ = lc.SwitchLocale(boundCtx, loc)
				}
				_ = lc.IsLoaded(loc)
				_ = lc.IsRouteLoaded("/settings", loc)
				_ = lc.IsLoading(rx.Untracked())
				_ = lc.Err(rx.Untracked())
				_ = i18n.T(boundCtx, "base")
				_ = lc.BindT(boundCtx, "settings.title")(rx.Untracked())
			}
		}(g)
	}
	wg.Wait()

	for _, loc := range locales {
		if !lc.IsLoaded(loc) {
			t.Fatalf("expected %s to be loaded", loc)
		}
		if !lc.IsRouteLoaded("/settings", loc) {
			t.Fatalf("expected /settings for %s to be loaded", loc)
		}
	}
	if lc.IsLoading(rx.Untracked()) {
		t.Fatalf("expected Loading() == false after all concurrent loads finish")
	}
}
