//go:build fwdev

package devhook

import (
	"slices"
	"strings"
)

// RecordListCopy records a KeyedList.All(t) full-list copy hotspot into a bounded map.
func RecordListCopy(key string, rows int) {
	if key == "" {
		key = "(unnamed KeyedList)"
	}
	if rows < 0 {
		rows = 0
	}
	scaleMu.Lock()
	st, ok := scaleListCopies[key]
	if !ok {
		if len(scaleListCopies) >= maxScaleListCopyKeys {
			scaleMu.Unlock()
			return
		}
		st = &ListCopyStat{Key: key}
		scaleListCopies[key] = st
	}
	st.Copies++
	st.TotalRows += uint64(rows)
	if rows > st.MaxRows {
		st.MaxRows = rows
	}
	scaleMu.Unlock()
}

// RecordRecompute records a reactive computation execution duration into a bounded map.
func RecordRecompute(name string, durMs float64) {
	if name == "" {
		name = "(unnamed comp)"
	}
	if durMs < 0 {
		durMs = 0
	}
	scaleMu.Lock()
	st, ok := scaleRecomputes[name]
	if !ok {
		if len(scaleRecomputes) >= maxScaleRecomputeKeys {
			scaleMu.Unlock()
			return
		}
		st = &RecomputeStat{Name: name}
		scaleRecomputes[name] = st
	}
	st.Runs++
	st.TotalMs += durMs
	if durMs > st.MaxMs {
		st.MaxMs = durMs
	}
	scaleMu.Unlock()
}

// ScaleProfileSnapshot returns sorted top KeyedList.All(t) copy hotspots and slowest recomputes.
func ScaleProfileSnapshot() ScaleProfile {
	scaleMu.Lock()
	var listCopies []ListCopyStat
	if len(scaleListCopies) > 0 {
		listCopies = make([]ListCopyStat, 0, len(scaleListCopies))
		for _, st := range scaleListCopies {
			listCopies = append(listCopies, *st)
		}
	}
	var recomputes []RecomputeStat
	if len(scaleRecomputes) > 0 {
		recomputes = make([]RecomputeStat, 0, len(scaleRecomputes))
		for _, st := range scaleRecomputes {
			recomputes = append(recomputes, *st)
		}
	}
	scaleMu.Unlock()

	if len(listCopies) > 1 {
		slices.SortFunc(listCopies, func(a, b ListCopyStat) int {
			if a.TotalRows > b.TotalRows {
				return -1
			}
			if a.TotalRows < b.TotalRows {
				return 1
			}
			if a.Copies > b.Copies {
				return -1
			}
			if a.Copies < b.Copies {
				return 1
			}
			if a.MaxRows > b.MaxRows {
				return -1
			}
			if a.MaxRows < b.MaxRows {
				return 1
			}
			return strings.Compare(a.Key, b.Key)
		})
	}
	if len(recomputes) > 1 {
		slices.SortFunc(recomputes, func(a, b RecomputeStat) int {
			if a.MaxMs > b.MaxMs {
				return -1
			}
			if a.MaxMs < b.MaxMs {
				return 1
			}
			if a.TotalMs > b.TotalMs {
				return -1
			}
			if a.TotalMs < b.TotalMs {
				return 1
			}
			if a.Runs > b.Runs {
				return -1
			}
			if a.Runs < b.Runs {
				return 1
			}
			return strings.Compare(a.Name, b.Name)
		})
	}

	return ScaleProfile{
		ListCopies: listCopies,
		Recomputes: recomputes,
	}
}

// ResetScaleProfile clears all accumulated scale profile metrics.
func ResetScaleProfile() {
	scaleMu.Lock()
	clear(scaleListCopies)
	clear(scaleRecomputes)
	scaleMu.Unlock()
}
