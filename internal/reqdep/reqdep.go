// Package reqdep records when a render reads data from the incoming request
// (a cookie, a header). A response that depended on such data must not be
// stored by a response cache keyed only by the URL, or one visitor's page
// would be served to another. The cache attaches a Recorder to the request
// context; SSR, RPC and storage helpers call NoteRead when they read.
package reqdep

import (
	"context"
	"sync/atomic"
)

type recorderKey struct{}

// Recorder reports whether any request-dependent read happened under the
// context it was attached to. The zero value is ready to use.
type Recorder struct {
	read atomic.Bool
}

// WithRecorder returns a copy of ctx that reports reads to rec.
func WithRecorder(ctx context.Context, rec *Recorder) context.Context {
	return context.WithValue(ctx, recorderKey{}, rec)
}

// NoteRead records that the current render read request-specific data. It is
// a no-op when ctx carries no Recorder.
func NoteRead(ctx context.Context) {
	if ctx == nil {
		return
	}
	if rec, ok := ctx.Value(recorderKey{}).(*Recorder); ok && rec != nil {
		rec.read.Store(true)
	}
}

// Read reports whether NoteRead ran for this recorder.
func (r *Recorder) Read() bool {
	return r != nil && r.read.Load()
}
