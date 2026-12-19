//go:build !js || !wasm

package device

import (
	"context"
)

// CurrentPosition returns the current geographic position from the browser
// Geolocation API (or the Mock in ctx).
func CurrentPosition(ctx context.Context) (GeoPosition, error) {
	if err := ctx.Err(); err != nil {
		return GeoPosition{}, err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return GeoPosition{}, ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.PositionErr != nil {
		return GeoPosition{}, m.PositionErr
	}
	return m.Position, nil
}

// WatchPosition watches geographic position updates until stop is called,
// ctx is canceled, or its owning rx.Owner is disposed.
func WatchPosition(ctx context.Context, opts GeoOptions, onPos func(GeoPosition), onErr func(error)) (stop func()) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			if onErr != nil {
				onErr(err)
			}
			return func() {}
		}
	}
	if scopeClosed(ctx) {
		return func() {}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		if onErr != nil {
			onErr(ErrUnavailable)
		}
		return func() {}
	}
	m.mu.Lock()
	if m.geoWatchers == nil {
		m.geoWatchers = make(map[uint64]mockGeoWatcher)
	}
	m.LastGeoOptions = opts
	initErr := m.PositionErr
	m.nextGeoWatchID++
	id := m.nextGeoWatchID
	m.geoWatchers[id] = mockGeoWatcher{onPos: onPos, onErr: onErr}
	m.mu.Unlock()

	if initErr != nil && onErr != nil {
		onErr(initErr)
	}

	return bindCleanup(ctx, func() {
		m.mu.Lock()
		delete(m.geoWatchers, id)
		m.mu.Unlock()
	})
}
