package tw

import (
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestClassCacheBoundedAndLongStringsSkipped(t *testing.T) {
	c := NewCache()

	// Strings longer than maxCachedClassLen must compile normally without being cached.
	longClass := strings.Repeat("flex ", (maxCachedClassLen/5)+5)
	if len(longClass) <= maxCachedClassLen {
		t.Fatalf("test setup: len(longClass)=%d must exceed %d", len(longClass), maxCachedClassLen)
	}
	sheet := c.Class(longClass)
	if sheet.ClassName() == "" {
		t.Fatal("expected compiled sheet for long class list")
	}
	if got := c.classCount.Load(); got != 0 {
		t.Fatalf("long class list incremented classCount to %d, want 0", got)
	}
	if _, ok := c.classes.Load(longClass); ok {
		t.Fatal("long class list must not be stored in the cache")
	}

	// Generate > maxClassCacheEntries distinct valid short class lists concurrently.
	const totalUnique = maxClassCacheEntries + 600
	inputs := make([]string, 0, totalUnique)
	paddings := []string{"p-0", "p-1", "p-2", "p-3", "p-4", "p-5", "p-6", "p-8", "p-10", "p-12"}
	margins := []string{"m-0", "m-1", "m-2", "m-3", "m-4", "m-5", "m-6", "m-8", "m-10", "m-12"}
	widths := []string{"w-1", "w-2", "w-3", "w-4", "w-5", "w-6", "w-8", "w-10", "w-12", "w-16"}
	heights := []string{"h-1", "h-2", "h-3", "h-4", "h-5", "h-6"}
	for _, p := range paddings {
		for _, m := range margins {
			for _, w := range widths {
				for _, h := range heights {
					if len(inputs) >= totalUnique {
						break
					}
					inputs = append(inputs, p+" "+m+" "+w+" "+h)
				}
			}
		}
	}
	if len(inputs) < totalUnique {
		t.Fatalf("generated only %d inputs, want %d", len(inputs), totalUnique)
	}

	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for worker := range workers {
		go func(id int) {
			defer wg.Done()
			for i := id; i < len(inputs); i += workers {
				s := c.Class(inputs[i])
				if s.ClassName() == "" {
					t.Errorf("empty ClassName for input %d (%q)", i, inputs[i])
				}
			}
		}(worker)
	}
	wg.Wait()

	// Duplicate accesses after saturation must still return valid sheets without growing count.
	for i := range 20 {
		s := c.Class("p-" + strconv.Itoa(i%10) + " m-0 w-1 h-1")
		if s.ClassName() == "" {
			t.Fatalf("empty ClassName on saturated lookup %d", i)
		}
	}

	actualEntries := 0
	c.classes.Range(func(_, _ any) bool {
		actualEntries++
		return true
	})
	if count := c.classCount.Load(); count > maxClassCacheEntries {
		t.Fatalf("classCount = %d, exceeds cap %d", count, maxClassCacheEntries)
	}
	if actualEntries > maxClassCacheEntries {
		t.Fatalf("actual cache entries = %d, exceeds cap %d", actualEntries, maxClassCacheEntries)
	}
	if actualEntries != maxClassCacheEntries {
		t.Fatalf("actual cache entries = %d, want cap %d", actualEntries, maxClassCacheEntries)
	}
}

func TestCacheIsScopedPerInstance(t *testing.T) {
	a, b := NewCache(), NewCache()
	const list = "flex p-4"
	sa := a.Class(list)
	if _, ok := b.classes.Load(list); ok {
		t.Fatal("entry compiled in one Cache leaked into another")
	}
	if got := b.Class(list).ClassName(); got != sa.ClassName() {
		t.Fatalf("ClassName in second cache = %q, want %q", got, sa.ClassName())
	}
}

func TestParseLenientWarnOnceAndBounded(t *testing.T) {
	var mu sync.Mutex
	var logged []string
	sink := func(msg string) {
		mu.Lock()
		logged = append(logged, msg)
		mu.Unlock()
	}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(logged)
	}

	c := NewCache()
	c.warn = sink

	// Repeated bad tokens in one call and across calls must log exactly once each,
	// while valid tokens continue compiling.
	rules := c.parseLenient("flex bogus-alpha bogus-alpha p-4 bogus-beta")
	if len(rules) != 2 {
		t.Fatalf("parseLenient returned %d valid rules, want 2", len(rules))
	}
	rules2 := c.parseLenient("bogus-alpha bogus-beta -translate-x-1/2")
	if len(rules2) != 1 {
		t.Fatalf("parseLenient second call returned %d valid rules, want 1", len(rules2))
	}

	mu.Lock()
	gotCopy := append([]string(nil), logged...)
	mu.Unlock()
	if len(gotCopy) != 2 {
		t.Fatalf("expected exactly 2 warnings for 2 unique bad tokens, got %d: %v", len(gotCopy), gotCopy)
	}
	if gotCopy[0] != "fw/tw: dropped unknown utility token: bogus-alpha" ||
		gotCopy[1] != "fw/tw: dropped unknown utility token: bogus-beta" {
		t.Fatalf("unexpected warning messages: %v", gotCopy)
	}

	// In -tags production builds, verify Class() also routes through parseLenient and logs once.
	if isProduction {
		_ = c.Class("flex prod-only-unknown-tok")
		_ = c.Class("p-2 prod-only-unknown-tok")
		if prodCount := count(); prodCount != 3 {
			t.Fatalf("expected 1 additional warning from production Class(), got total %d", prodCount)
		}
	}

	// A fresh Cache saturates its own warning budget under concurrency and never exceeds the cap.
	sat := NewCache()
	sat.warn = sink
	mu.Lock()
	logged = nil
	mu.Unlock()

	const totalUnique = maxDroppedTokenWarnings + 150
	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for worker := range workers {
		go func(id int) {
			defer wg.Done()
			for i := id; i < totalUnique; i += workers {
				tok := "unknown-flood-" + strconv.Itoa(i)
				_ = sat.parseLenient(tok + " " + tok)
			}
		}(worker)
	}
	wg.Wait()

	actualEntries := 0
	sat.dropped.Range(func(_, _ any) bool {
		actualEntries++
		return true
	})
	if c := sat.droppedCount.Load(); c != maxDroppedTokenWarnings {
		t.Fatalf("droppedCount = %d, want cap %d", c, maxDroppedTokenWarnings)
	}
	if actualEntries != maxDroppedTokenWarnings {
		t.Fatalf("actual dropped entries = %d, want cap %d", actualEntries, maxDroppedTokenWarnings)
	}
	if totalLogged := count(); totalLogged != maxDroppedTokenWarnings {
		t.Fatalf("total emitted warnings = %d, want cap %d", totalLogged, maxDroppedTokenWarnings)
	}
}

func TestPackageClassCachesAndWarnsOnce(t *testing.T) {
	if !isProduction {
		t.Skip("dropped-token warnings only occur in production builds")
	}
	var logged []string
	defaultCache = Cache{}
	defaultCache.warn = func(msg string) { logged = append(logged, msg) }
	t.Cleanup(func() { defaultCache = Cache{} })

	for range 5 {
		_ = Class("flex pkg-bogus-token")
		_ = ClassWhen(func(*rx.Track) bool { return true }, "flex pkg-bogus-token")
	}
	if len(logged) != 1 {
		t.Fatalf("warnings = %d (%v), want 1", len(logged), logged)
	}
	if _, ok := defaultCache.classes.Load("flex pkg-bogus-token"); !ok {
		t.Fatal("package Class did not cache its sheet")
	}
}
