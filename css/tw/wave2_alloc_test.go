package tw

import (
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
)

func resetWave2ClassCache(t *testing.T) *Cache {
	t.Helper()
	return NewCache()
}

func TestWave2AllocClassCache(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	const sample = "flex items-center gap-2 p-4 bg-blue-600 text-white rounded-md"

	t.Run("cache_hit", func(t *testing.T) {
		c := resetWave2ClassCache(t)
		want := c.Class(sample).ClassName()
		if want == "" {
			t.Fatal("expected non-empty class name")
		}
		var got string
		allocs := testing.AllocsPerRun(200, func() {
			got = c.Class(sample).ClassName()
		})
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		t.Logf("tw.Class(cache hit): %.2f allocs/op", allocs)
		if allocs > 1 {
			t.Errorf("tw.Class(cache hit) allocs = %.2f, want <= 1", allocs)
		}
	})

	t.Run("cache_miss_vs_hit", func(t *testing.T) {
		c := resetWave2ClassCache(t)
		hitWant := c.Class(sample).ClassName()
		hitAllocs := testing.AllocsPerRun(200, func() {
			_ = c.Class(sample)
		})

		i := 0
		keys := make([]string, 102)
		for k := range keys {
			keys[k] = "p-" + strconv.Itoa(k%10) + " m-" + strconv.Itoa((k/10)%10) + " gap-" + strconv.Itoa(k%6) + " text-sm flex"
		}
		missAllocs := testing.AllocsPerRun(50, func() {
			s := c.Class(keys[i%len(keys)])
			i++
			if s.ClassName() == "" {
				t.Fatal("empty class name on miss")
			}
		})
		if c.Class(sample).ClassName() != hitWant {
			t.Fatal("cached entry changed")
		}
		t.Logf("tw.Class hit=%.2f allocs/op vs miss=%.2f allocs/op", hitAllocs, missAllocs)
		if hitAllocs >= missAllocs {
			t.Errorf("cache hit allocs (%.2f) must be strictly less than miss allocs (%.2f)", hitAllocs, missAllocs)
		}
	})

	t.Run("long_uncached_skipped", func(t *testing.T) {
		c := resetWave2ClassCache(t)
		longClass := strings.Repeat("flex ", (maxCachedClassLen/5)+5)
		allocs := testing.AllocsPerRun(20, func() {
			if c.Class(longClass).ClassName() == "" {
				t.Fatal("empty class name")
			}
		})
		if got := c.classCount.Load(); got != 0 {
			t.Fatalf("classCacheCount = %d, want 0", got)
		}
		t.Logf("tw.Class(long uncached): %.2f allocs/op", allocs)
	})
}

func TestWave2AllocParseAndLookup(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	cases := []struct {
		name      string
		fn        func()
		maxAllocs float64
	}{
		{
			name: "LookupColor/exact",
			fn: func() {
				if c, ok := LookupColor("blue-600"); !ok || c != Blue600 {
					t.Fatalf("got (%q, %v), want (%q, true)", c, ok, Blue600)
				}
			},
			maxAllocs: 0,
		},
		{
			name: "LookupColor/opacity",
			fn: func() {
				if _, ok := LookupColor("blue-600/80"); !ok {
					t.Fatal("expected ok=true for blue-600/80")
				}
			},
			maxAllocs: 4,
		},
		{
			name: "Parse/simple_3",
			fn: func() {
				r, err := Parse("flex p-4 text-sm")
				if err != nil || len(r) != 3 {
					t.Fatalf("got (%d, %v), want (3, nil)", len(r), err)
				}
			},
			maxAllocs: 6,
		},
		{
			name: "Parse/variants_stacked",
			fn: func() {
				r, err := Parse("dark:md:hover:bg-blue-600/80")
				if err != nil || len(r) != 1 {
					t.Fatalf("got (%d, %v), want (1, nil)", len(r), err)
				}
			},
			maxAllocs: 14,
		},
		{
			name: "Parse/arbitrary_calc",
			fn: func() {
				r, err := Parse("w-[calc(100%-2rem)]")
				if err != nil || len(r) != 1 {
					t.Fatalf("got (%d, %v), want (1, nil)", len(r), err)
				}
			},
			maxAllocs: 6,
		},
		{
			name: "ValidateClassList/valid",
			fn: func() {
				if bad := ValidateClassList("flex items-center p-4 bg-blue-600"); len(bad) != 0 {
					t.Fatalf("got bad=%v, want nil", bad)
				}
			},
			maxAllocs: 6,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allocs := testing.AllocsPerRun(100, tc.fn)
			t.Logf("%-28s: %.2f allocs/op (ceiling %.2f)", tc.name, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Errorf("%s allocs = %.2f, want <= %.2f", tc.name, allocs, tc.maxAllocs)
			}
		})
	}
}

func BenchmarkWave2TW(b *testing.B) {
	c := NewCache()
	const sample = "flex items-center gap-2 p-4 bg-blue-600 text-white rounded-md"

	b.Run("Class/hit", func(b *testing.B) {
		_ = c.Class(sample)
		b.ReportAllocs()
		for b.Loop() {
			_ = c.Class(sample)
		}
	})
	b.Run("Class/miss", func(b *testing.B) {
		keys := make([]string, 512)
		for i := range keys {
			keys[i] = "p-" + strconv.Itoa(i%10) + " m-" + strconv.Itoa((i/10)%10) + " gap-" + strconv.Itoa(i%6) + " w-" + strconv.Itoa((i/60)%10+1)
		}
		b.ReportAllocs()
		i := 0
		for b.Loop() {
			k := keys[i%len(keys)]
			c.classes.Delete(k)
			c.classCount.Add(-1)
			_ = c.Class(k)
			i++
		}
	})
	b.Run("Class/long_uncached", func(b *testing.B) {
		longClass := strings.Repeat("flex ", (maxCachedClassLen/5)+5)
		b.ReportAllocs()
		for b.Loop() {
			_ = c.Class(longClass)
		}
	})
	b.Run("Parse/simple_3", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = Parse("flex p-4 text-sm")
		}
	})
	b.Run("Parse/variants", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = Parse("dark:md:hover:bg-blue-600/80")
		}
	})
	b.Run("Parse/arbitrary", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = Parse("w-[calc(100%-2rem)]")
		}
	})
	b.Run("ValidateClassList/valid", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = ValidateClassList("flex items-center p-4 bg-blue-600")
		}
	})
	b.Run("LookupColor/exact", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = LookupColor("blue-600")
		}
	})
	b.Run("LookupColor/opacity", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, _ = LookupColor("blue-600/80")
		}
	})
}

func TestWave2AllocPackageClassCached(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not stable under the race detector")
	}
	const sample = "flex items-center gap-2 p-4 bg-blue-600 text-white rounded-md"
	defaultCache = Cache{}
	t.Cleanup(func() { defaultCache = Cache{} })
	want := Class(sample).ClassName()
	var got string
	allocs := testing.AllocsPerRun(200, func() { got = Class(sample).ClassName() })
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if allocs != 0 {
		t.Fatalf("repeated tw.Class allocs/op = %.2f, want 0", allocs)
	}
}
