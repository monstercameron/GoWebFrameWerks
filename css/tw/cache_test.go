package tw

import (
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestClassCacheBoundedAndLongStringsSkipped(t *testing.T) {
	// Reset cache state for deterministic accounting and restore afterwards.
	classCache = sync.Map{}
	classCacheCount.Store(0)
	t.Cleanup(func() {
		classCache = sync.Map{}
		classCacheCount.Store(0)
	})

	// Strings longer than maxCachedClassLen must compile normally without being cached.
	longClass := strings.Repeat("flex ", (maxCachedClassLen/5)+5)
	if len(longClass) <= maxCachedClassLen {
		t.Fatalf("test setup: len(longClass)=%d must exceed %d", len(longClass), maxCachedClassLen)
	}
	sheet := compileClassSheet(longClass)
	if sheet.ClassName() == "" {
		t.Fatal("expected compiled sheet for long class list")
	}
	if got := classCacheCount.Load(); got != 0 {
		t.Fatalf("long class list incremented classCacheCount to %d, want 0", got)
	}
	if _, ok := classCache.Load(longClass); ok {
		t.Fatal("long class list must not be stored in classCache")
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
				s := compileClassSheet(inputs[i])
				if s.ClassName() == "" {
					t.Errorf("empty ClassName for input %d (%q)", i, inputs[i])
				}
			}
		}(worker)
	}
	wg.Wait()

	// Duplicate accesses after saturation must still return valid sheets without growing count.
	for i := range 20 {
		s := compileClassSheet("p-" + strconv.Itoa(i%10) + " m-0 w-1 h-1")
		if s.ClassName() == "" {
			t.Fatalf("empty ClassName on saturated lookup %d", i)
		}
	}

	actualEntries := 0
	classCache.Range(func(_, _ any) bool {
		actualEntries++
		return true
	})
	if count := classCacheCount.Load(); count > maxClassCacheEntries {
		t.Fatalf("classCacheCount = %d, exceeds cap %d", count, maxClassCacheEntries)
	}
	if actualEntries > maxClassCacheEntries {
		t.Fatalf("actual classCache entries = %d, exceeds cap %d", actualEntries, maxClassCacheEntries)
	}
	if actualEntries != maxClassCacheEntries {
		t.Fatalf("actual classCache entries = %d, want cap %d", actualEntries, maxClassCacheEntries)
	}
}
