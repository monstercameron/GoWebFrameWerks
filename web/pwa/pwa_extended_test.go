//go:build !js || !wasm

package pwa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestManifestExtendedInstalledAppHandlers(t *testing.T) {
	cfg := ManifestConfig{
		Name:      "Studio PWA",
		ShortName: "Studio",
		StartURL:  "/app",
		Display:   "standalone",
		ShareTarget: &ShareTargetConfig{
			Action:  "/share-receiver",
			Method:  "POST",
			Enctype: "multipart/form-data",
			Params: ShareTargetParamsConfig{
				Title: "title",
				Text:  "text",
				URL:   "url",
				Files: []ShareTargetFileConfig{
					{Name: "media", Accept: []string{"image/*", ".png"}},
				},
			},
		},
		FileHandlers: []FileHandlerConfig{
			{
				Action:     "/open-file",
				Accept:     map[string][]string{"text/markdown": {".md", ".markdown"}},
				LaunchType: "single-client",
			},
		},
		ProtocolHandlers: []ProtocolHandlerConfig{
			{Protocol: "web+studio", URL: "/open?uri=%s"},
		},
	}

	raw1 := ManifestJSON(cfg)
	raw2 := ManifestJSON(cfg)
	if !bytes.Equal(raw1, raw2) {
		t.Fatal("ManifestJSON is not deterministic")
	}

	var parsed struct {
		Name             string                  `json:"name"`
		ShareTarget      *ShareTargetConfig      `json:"share_target"`
		FileHandlers     []FileHandlerConfig     `json:"file_handlers"`
		ProtocolHandlers []ProtocolHandlerConfig `json:"protocol_handlers"`
	}
	if err := json.Unmarshal(raw1, &parsed); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if parsed.ShareTarget == nil || parsed.ShareTarget.Action != "/share-receiver" || parsed.ShareTarget.Method != "POST" {
		t.Fatalf("unexpected share_target: %+v", parsed.ShareTarget)
	}
	if len(parsed.ShareTarget.Params.Files) != 1 || parsed.ShareTarget.Params.Files[0].Name != "media" {
		t.Fatalf("unexpected share_target files: %+v", parsed.ShareTarget.Params.Files)
	}
	if len(parsed.FileHandlers) != 1 || parsed.FileHandlers[0].Action != "/open-file" {
		t.Fatalf("unexpected file_handlers: %+v", parsed.FileHandlers)
	}
	if exts := parsed.FileHandlers[0].Accept["text/markdown"]; len(exts) != 2 || exts[0] != ".md" {
		t.Fatalf("unexpected file_handlers accept: %+v", parsed.FileHandlers[0].Accept)
	}
	if len(parsed.ProtocolHandlers) != 1 || parsed.ProtocolHandlers[0].Protocol != "web+studio" {
		t.Fatalf("unexpected protocol_handlers: %+v", parsed.ProtocolHandlers)
	}

	// Optional fields must be omitted when unset.
	minimal := ManifestJSON(ServerConfig{Name: "Minimal"})
	var minimalMap map[string]any
	if err := json.Unmarshal(minimal, &minimalMap); err != nil {
		t.Fatalf("unmarshal minimal manifest: %v", err)
	}
	for _, key := range []string{"share_target", "file_handlers", "protocol_handlers"} {
		if _, exists := minimalMap[key]; exists {
			t.Fatalf("minimal manifest unexpectedly included %q", key)
		}
	}
}

func TestServiceWorkerJSPushClickAndSyncHandlers(t *testing.T) {
	cfg := ServerConfig{
		Name:         "Push App",
		BuildHash:    "v2",
		PrecacheURLs: []string{"/_fw/assets/app.wasm"},
	}
	sw1 := ServiceWorkerJS(cfg)
	sw2 := ServiceWorkerJS(cfg)
	if !bytes.Equal(sw1, sw2) {
		t.Fatal("ServiceWorkerJS is not deterministic")
	}

	src := string(sw1)
	if strings.Contains(src, "eval(") || strings.Contains(src, "new Function") {
		t.Fatal("ServiceWorkerJS violates Strict-CSP (found eval or new Function)")
	}

	requiredSnippets := []string{
		`self.addEventListener("push"`,
		`self.registration.showNotification`,
		`self.addEventListener("notificationclick"`,
		`event.notification.close()`,
		`parsed.origin === self.location.origin`,
		`self.clients.matchAll`,
		`self.clients.openWindow`,
		`self.addEventListener("sync"`,
		`type: "fw-bg-sync"`,
		`self.addEventListener("periodicsync"`,
		`type: "fw-periodic-sync"`,
	}
	for _, snippet := range requiredSnippets {
		if !strings.Contains(src, snippet) {
			t.Fatalf("ServiceWorkerJS missing expected snippet %q", snippet)
		}
	}
}

func TestOnLaunchQueueBufferedLiveAndCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, ctrl, _, _ := testPWACtx(t)

		// Buffer a launch before registering a consumer.
		ctrl.TriggerLaunch(LaunchParams{
			TargetURL: "/open-file?id=1",
			FileNames: []string{"notes.md"},
		})

		subCtx, cancel := context.WithCancel(ctx)
		var received []LaunchParams
		OnLaunchQueue(subCtx, func(lp LaunchParams) {
			received = append(received, lp)
		})

		if len(received) != 1 || received[0].TargetURL != "/open-file?id=1" || len(received[0].FileNames) != 1 || received[0].FileNames[0] != "notes.md" {
			t.Fatalf("buffered launch mismatch: %+v", received)
		}

		// Trigger a live launch while subscribed.
		ctrl.TriggerLaunch(LaunchParams{
			TargetURL: "/open-file?id=2",
			FileNames: []string{"a.txt", "b.txt"},
		})
		if len(received) != 2 || received[1].TargetURL != "/open-file?id=2" || len(received[1].FileNames) != 2 {
			t.Fatalf("live launch mismatch: %+v", received)
		}

		// Cancel context and wait for cleanup to detach consumer.
		cancel()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			ctrl.mu.Lock()
			n := len(ctrl.launchListeners)
			ctrl.mu.Unlock()
			if n == 0 {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}

		ctrl.TriggerLaunch(LaunchParams{TargetURL: "/after-cancel"})
		if len(received) != 2 {
			t.Fatalf("consumer invoked after context cancel: got %d launches", len(received))
		}
	})
}

func TestBackgroundAndPeriodicSyncRegistration(t *testing.T) {
	ctx, ctrl, _, _ := testPWACtx(t)

	if err := RegisterBackgroundSync(ctx, ""); !errors.Is(err, ErrInvalidSyncTag) {
		t.Fatalf("empty tag got %v, want ErrInvalidSyncTag", err)
	}
	if err := RegisterPeriodicSync(ctx, "", time.Hour); !errors.Is(err, ErrInvalidSyncTag) {
		t.Fatalf("empty periodic tag got %v, want ErrInvalidSyncTag", err)
	}
	if err := RegisterPeriodicSync(ctx, "refresh", 0); !errors.Is(err, ErrInvalidSyncInterval) {
		t.Fatalf("zero interval got %v, want ErrInvalidSyncInterval", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := RegisterBackgroundSync(canceled, "tag-1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled bg sync got %v, want context.Canceled", err)
	}
	if err := RegisterPeriodicSync(canceled, "tag-1", time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled periodic sync got %v, want context.Canceled", err)
	}

	if err := RegisterBackgroundSync(ctx, "sync-orders"); err != nil {
		t.Fatalf("RegisterBackgroundSync error: %v", err)
	}
	if err := RegisterPeriodicSync(ctx, "refresh-feed", 6*time.Hour); err != nil {
		t.Fatalf("RegisterPeriodicSync error: %v", err)
	}

	tags := ctrl.BackgroundSyncTags()
	if len(tags) != 1 || tags[0] != "sync-orders" {
		t.Fatalf("BackgroundSyncTags got %v, want [sync-orders]", tags)
	}
	periodic := ctrl.PeriodicSyncs()
	if periodic["refresh-feed"] != 6*time.Hour {
		t.Fatalf("PeriodicSyncs got %v, want refresh-feed=6h", periodic)
	}

	ctrl.SetBackgroundSyncSupported(false)
	if err := RegisterBackgroundSync(ctx, "sync-orders"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unsupported bg sync got %v, want ErrUnavailable", err)
	}
	if err := RegisterPeriodicSync(ctx, "refresh-feed", time.Hour); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unsupported periodic sync got %v, want ErrUnavailable", err)
	}
}

func TestMutationQueueBackgroundSyncWiring(t *testing.T) {
	t.Run("enqueue_registers_sync_and_trigger_flushes", func(t *testing.T) {
		ctx, ctrl, _, _ := testPWACtx(t)

		var sent []string
		q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
			Name: "notes",
			Send: func(_ context.Context, m QueuedMutation[string]) MutationSendResult {
				sent = append(sent, m.Item)
				return MutationSendResult{Status: 200}
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		if err := q.Enqueue(ctx, "note-1"); err != nil {
			t.Fatalf("Enqueue error: %v", err)
		}

		tags := ctrl.BackgroundSyncTags()
		if len(tags) != 1 || tags[0] != "fw-mq-notes" {
			t.Fatalf("expected opportunistic bg sync tag [fw-mq-notes], got %v", tags)
		}
		if len(sent) != 0 {
			t.Fatalf("expected no send before sync/flush, got %v", sent)
		}

		// Simulate Service Worker posting {type: "fw-bg-sync", tag: "fw-mq-notes"}.
		ctrl.TriggerBackgroundSync("fw-mq-notes")

		if len(sent) != 1 || sent[0] != "note-1" {
			t.Fatalf("expected bg sync to flush [note-1], got %v", sent)
		}
		if q.PendingCount(rx.Untracked()) != 0 {
			t.Fatalf("PendingCount got %d, want 0", q.PendingCount(rx.Untracked()))
		}
	})

	t.Run("enqueue_best_effort_when_bg_sync_unsupported", func(t *testing.T) {
		ctx, ctrl, _, _ := testPWACtx(t)
		ctrl.SetBackgroundSyncSupported(false)

		q, err := NewMutationQueue(ctx, MutationQueueOpts[string]{
			Name: "offline-safe",
			Send: func(_ context.Context, _ QueuedMutation[string]) MutationSendResult {
				return MutationSendResult{Status: 200}
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		if err := q.Enqueue(ctx, "still-works"); err != nil {
			t.Fatalf("Enqueue must succeed even when bg sync unsupported, got: %v", err)
		}
		if q.PendingCount(rx.Untracked()) != 1 {
			t.Fatalf("PendingCount got %d, want 1", q.PendingCount(rx.Untracked()))
		}
		if tags := ctrl.BackgroundSyncTags(); len(tags) != 0 {
			t.Fatalf("expected no bg sync tags when unsupported, got %v", tags)
		}
	})
}
