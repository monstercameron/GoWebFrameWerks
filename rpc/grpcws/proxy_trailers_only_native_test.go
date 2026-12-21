//go:build !js || !wasm

package grpcws

import (
	"net/http"
	"testing"
)

func TestExtractUpstreamTrailersTrailersOnly(t *testing.T) {
	tests := []struct {
		name        string
		header      http.Header
		trailer     http.Header
		wantCode    Code
		wantMessage string
		wantTrailer map[string]string
		wantAbsent  []string
	}{
		{
			name: "trailers-only response keeps its metadata",
			header: http.Header{
				"Content-Type": {"application/grpc"}, "Grpc-Status": {"3"}, "Grpc-Message": {"bad%20input"},
				"X-Peer-Trailer": {"unary"}, "Date": {"now"}, "Grpc-Accept-Encoding": {"gzip"},
			},
			wantCode: InvalidArgument, wantMessage: "bad input",
			wantTrailer: map[string]string{"x-peer-trailer": "unary"},
			wantAbsent:  []string{"content-type", "date", "grpc-accept-encoding", "grpc-status", "grpc-message"},
		},
		{
			name:     "regular trailers ignore headers",
			header:   http.Header{"Content-Type": {"application/grpc"}, "X-Header-Only": {"h"}},
			trailer:  http.Header{"Grpc-Status": {"0"}, "X-Trailer": {"t"}},
			wantCode: OK, wantTrailer: map[string]string{"x-trailer": "t"}, wantAbsent: []string{"x-header-only"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tp := extractUpstreamTrailers(&http.Response{StatusCode: http.StatusOK, Header: tc.header, Trailer: tc.trailer})
			if tp.Code != tc.wantCode || tp.Message != tc.wantMessage {
				t.Fatalf("got %v %q, want %v %q", tp.Code, tp.Message, tc.wantCode, tc.wantMessage)
			}
			for k, v := range tc.wantTrailer {
				if got := tp.Trailers.Get(k); len(got) != 1 || got[0] != v {
					t.Fatalf("got trailer %s=%v, want [%s]", k, got, v)
				}
			}
			for _, k := range tc.wantAbsent {
				if got := tp.Trailers.Get(k); len(got) != 0 {
					t.Fatalf("got trailer %s=%v, want absent", k, got)
				}
			}
		})
	}
}
