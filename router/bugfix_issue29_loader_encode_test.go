//go:build !js || !wasm

package router_test

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixIssue29FailingCodec encodes nothing, so every loader result fails to
// serialize for SSR boot data.
type bugfixIssue29FailingCodec struct{}

func (bugfixIssue29FailingCodec) Marshal(any) ([]byte, error) {
	return nil, errors.New("cannot encode")
}

func (bugfixIssue29FailingCodec) Unmarshal([]byte, any) error {
	return errors.New("unused")
}

// TestBugfixIssue29LoaderEncodeFailureFailsRender covers #29 loader-encode drop:
// a loader result that the codec cannot marshal must not be silently left out of
// the boot record. The render fails with FW-ROUTER-LOADER-ENCODE instead.
func TestBugfixIssue29LoaderEncodeFailureFailsRender(t *testing.T) {
	m := router.New()
	m.Handle("/items/{id}", router.LoadedPage(
		func(_ context.Context, rc *router.Context) (string, error) {
			return "item-" + rc.PeekPathValue("id"), nil
		},
		func(_ context.Context, _ *router.Context, data rx.Read[string]) router.Component {
			return &bugfixIssue29Comp{label: data.Peek()}
		},
	))

	ssrRC := router.NewContext(m, router.Location{Path: "/items/42"})
	ssrRC.SetCodec(bugfixIssue29FailingCodec{})
	res, err := m.Resolve(router.WithContext(context.Background(), ssrRC), "/items/42")
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	_, renderErr := res.Render(context.Background())
	if got, ok := errcode.CodeOf(renderErr); !ok || got != errcode.RouterLoaderEncode {
		t.Fatalf("Render error = %v (code %q, ok=%v), want %q", renderErr, got, ok, errcode.RouterLoaderEncode)
	}
	if boot := ssrRC.DrainBootData(); len(boot) != 0 {
		t.Fatalf("boot data recorded despite encode failure: %v", boot)
	}
}

type bugfixIssue29Comp struct{ label string }

func (c *bugfixIssue29Comp) View(context.Context) h.Node { return h.T(c.label) }
