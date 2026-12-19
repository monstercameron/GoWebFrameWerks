package router

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestActiveWithoutRouterReportsFalse(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		exact bool
	}{
		{name: "exact", path: "/a", exact: true},
		{name: "prefix", path: "/a", exact: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Active(context.Background(), tc.path, tc.exact)(rx.Untracked())
			if got {
				t.Errorf("got true, want false without a router")
			}
		})
	}
	var rc *Context
	if got := rc.NavTiming(rx.Untracked()); got != (NavTiming{}) {
		t.Errorf("NavTiming on a nil Context: got %+v, want the zero value", got)
	}
}
