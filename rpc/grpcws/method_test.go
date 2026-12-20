package grpcws

import (
	"context"
	"testing"
)

func TestMethodDescriptorValidation(t *testing.T) {
	tests := []struct {
		name string
		path string
		mode MethodMode
		want bool
	}{
		{name: "valid unary", path: "/test.Service/Call", mode: UnaryMode, want: true},
		{name: "bad path", path: "Call", mode: UnaryMode},
		{name: "bad mode", path: "/test.Service/Call", mode: MethodMode(4)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			method, err := NewMethod(tt.path, tt.mode, StringCodec{}, StringCodec{})
			if got := err == nil; got != tt.want {
				t.Fatalf("valid = %v, want %v (method %v)", got, tt.want, method)
			}
		})
	}
}

func TestMethodDescriptorRejectsWrongMode(t *testing.T) {
	method, err := NewMethod("/test.Service/Call", ServerStreamMode, StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = UnaryMethod(context.Background(), nil, method, "request")
	if err == nil {
		t.Fatal("UnaryMethod error = nil, want wrong-mode error")
	}
}
