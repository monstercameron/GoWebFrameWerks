//go:build !js || !wasm

package device_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

func TestPrintNative(t *testing.T) {
	boom := errors.New("printer on fire")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name    string
		ctx     context.Context
		mock    *device.Mock
		wantErr error
		want    []device.PrintOptions
	}{
		{name: "nil context", wantErr: device.ErrUnavailable},
		{name: "no mock", ctx: context.Background(), wantErr: device.ErrUnavailable},
		{name: "cancelled", ctx: canceled, mock: device.NewMock(), wantErr: context.Canceled},
		{name: "mock error", ctx: context.Background(), mock: &device.Mock{PrintErr: boom}, wantErr: boom},
		{name: "recorded", ctx: context.Background(), mock: device.NewMock(), want: []device.PrintOptions{{}, {Title: "Invoice 7"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := tc.ctx
			if tc.mock != nil {
				ctx = device.WithMock(ctx, tc.mock)
			}
			if err := device.Print(ctx); !errors.Is(err, tc.wantErr) {
				t.Fatalf("Print() = %v, want %v", err, tc.wantErr)
			}
			if err := device.PrintWithOptions(ctx, device.PrintOptions{Title: "Invoice 7"}); !errors.Is(err, tc.wantErr) {
				t.Fatalf("PrintWithOptions() = %v, want %v", err, tc.wantErr)
			}
			if tc.mock != nil && !slices.Equal(tc.mock.Prints, tc.want) {
				t.Fatalf("Prints = %v, want %v", tc.mock.Prints, tc.want)
			}
		})
	}
}

// TestPrintNativeAppliesPendingUpdates checks that a component test sees the
// page as it is printed, including a write that was still queued.
func TestPrintNativeAppliesPendingUpdates(t *testing.T) {
	m := device.NewMock()
	paper := rx.New(false)
	var ctx context.Context
	dom := testkit.Mount(t, func(c context.Context) h.Node {
		ctx = device.WithMock(c, m)
		return h.Div(h.TestID("report"), h.Text(func(tr *rx.Track) string {
			if paper.Get(tr) {
				return "every row"
			}
			return "first page"
		}))
	})
	var printed string
	m.OnPrint = func(device.PrintOptions) { printed = dom.ByTestID("report").Text() }

	rx.BatchMicrotask(ctx, func() { paper.Set(true) })
	if err := device.Print(ctx); err != nil {
		t.Fatal(err)
	}
	if printed != "every row" {
		t.Fatalf("page when it was printed = %q, want %q", printed, "every row")
	}
}
