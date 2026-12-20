//go:build !js || !wasm

package grpcws

import (
	"context"
	"testing"
)

func TestDescriptorRegistrationAndDuplicatePath(t *testing.T) {
	method, err := NewMethod("/test.Service/Call", UnaryMode, StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer()
	RegisterUnaryMethod(s, method, func(_ context.Context, req string) (string, error) { return req, nil })
	if got := s.handlers[method.FullPath()].info.FullMethod; got != method.FullPath() {
		t.Fatalf("registered path = %q, want %q", got, method.FullPath())
	}
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate descriptor registration did not panic")
		}
	}()
	RegisterUnaryMethod(s, method, func(_ context.Context, req string) (string, error) { return req, nil })
}

func TestDescriptorRegistrationRejectsWrongMode(t *testing.T) {
	method, err := NewMethod("/test.Service/Call", ServerStreamMode, StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("wrong-mode registration did not panic")
		}
	}()
	RegisterUnaryMethod(NewServer(), method, func(_ context.Context, req string) (string, error) { return req, nil })
}
