package app

import "testing"

// TestEnhanceLiveSetsOnlyTheLiveFlag checks that EnhanceLive turns on the live
// watch and leaves the viewport and interaction settings alone.
func TestEnhanceLiveSetsOnlyTheLiveFlag(t *testing.T) {
	var cfg enhanceConfig
	EnhanceLive()(&cfg)
	if !cfg.live {
		t.Fatal("EnhanceLive did not set the live flag")
	}
	if cfg.onViewport || cfg.rootMargin != "" || len(cfg.interactionEvents) != 0 {
		t.Fatalf("EnhanceLive changed other settings: %+v", cfg)
	}
}

// TestClientLoadModeNilAppIsEager checks that a nil App reports the eager
// client load mode, the same as an App that was never configured.
func TestClientLoadModeNilAppIsEager(t *testing.T) {
	var a *App
	if got := a.clientLoadMode(); got != LoadEager {
		t.Fatalf("nil App clientLoadMode = %v, want LoadEager", got)
	}
	if got := (&App{}).clientLoadMode(); got != LoadEager {
		t.Fatalf("unconfigured App clientLoadMode = %v, want LoadEager", got)
	}
}
