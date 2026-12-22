//go:build !js || !wasm

package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// session is the browser-side state. The server renders its initial values.
type session struct {
	draft                                             *rx.Signal[string]
	suggestion, reviewed, connection, sequences, live *rx.Signal[string]
}

func newSession(context.Context, string) *session {
	return &session{
		draft: rx.New(""), suggestion: rx.New(""), reviewed: rx.New(""),
		connection: rx.New("offline"), sequences: rx.New(""), live: rx.New(""),
	}
}

func (*session) edit(string) {}
func (*session) suggest()    {}
func (*session) apply()      {}
func (*session) undo()       {}
func (*session) review()     {}
func (*session) publish()    {}
