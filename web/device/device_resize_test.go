package device

import (
	"context"
	"errors"
	"math"
	"testing"
)

type fakeResizer struct {
	img   Image
	err   error
	calls int
	typ   string
	data  []byte
	o     ResizeOptions
}

func (r *fakeResizer) ResizeImage(_ context.Context, mimeType string, data []byte, o ResizeOptions) (Image, error) {
	r.calls++
	r.typ, r.data, r.o = mimeType, data, o
	return r.img, r.err
}

func TestResizeImageProvider(t *testing.T) {
	p := &fakeResizer{img: Image{Data: []byte("small"), Type: "image/webp", Width: 3, Height: 2}}
	ctx := WithImageResizeProvider(nil, p)
	o := ResizeOptions{MaxEdge: 3, Type: "image/webp", Quality: 0.5, Matte: "#eee"}
	got, err := ResizeImage(ctx, "image/png", []byte("large"), o)
	if err != nil || string(got.Data) != "small" || got.Type != "image/webp" || got.Width != 3 || got.Height != 2 {
		t.Errorf("got %+v, error %v, want the provider's picture", got, err)
	}
	if p.typ != "image/png" || string(p.data) != "large" || p.o != o {
		t.Errorf("the provider got %q, %q, %+v, want the arguments of the call", p.typ, p.data, p.o)
	}

	p.err = ErrUnsupportedType
	if _, err := ResizeImage(ctx, "image/heic", nil, o); !errors.Is(err, ErrUnsupportedType) {
		t.Errorf("got error %v, want the provider's", err)
	}

	calls := p.calls
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := ResizeImage(canceled, "image/png", nil, o); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context: got error %v, want context.Canceled", err)
	}
	if _, err := ResizeImage(ctx, "image/png", nil, ResizeOptions{}); !errors.Is(err, errResizeMaxEdge) {
		t.Errorf("zero options: got error %v, want %v", err, errResizeMaxEdge)
	}
	if p.calls != calls {
		t.Errorf("the provider ran %d times for calls that must fail before it", p.calls-calls)
	}
}

func TestResizeImageOptionErrors(t *testing.T) {
	tests := []struct {
		name string
		o    ResizeOptions
		want error
	}{
		{name: "zero options", want: errResizeMaxEdge},
		{name: "negative edge", o: ResizeOptions{MaxEdge: -1}, want: errResizeMaxEdge},
		{name: "percent quality", o: ResizeOptions{MaxEdge: 8, Quality: 85}, want: errResizeQuality},
		{name: "negative quality", o: ResizeOptions{MaxEdge: 8, Quality: -0.1}, want: errResizeQuality},
		{name: "NaN quality", o: ResizeOptions{MaxEdge: 8, Quality: math.NaN()}, want: errResizeQuality},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ResizeImage(context.Background(), "image/png", testPNG(t, 4, 4), tc.o); !errors.Is(err, tc.want) {
				t.Errorf("got error %v, want %v", err, tc.want)
			}
		})
	}
}

// Node has no createImageBitmap and native Go has no browser, so both report
// the same error, which is not the one for a broken picture.
func TestResizeImageUnavailable(t *testing.T) {
	_, err := ResizeImage(nil, "image/png", testPNG(t, 4, 4), ResizeOptions{MaxEdge: 8})
	if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrUnsupportedType) {
		t.Errorf("got error %v, want ErrUnavailable only", err)
	}
}
