package a11y

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestNewStepperAllDisabled(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	tests := []struct {
		name        string
		steps       []StepDef
		initialStep int
		wantActive  int
	}{
		{
			name:        "empty steps",
			steps:       nil,
			initialStep: 0,
			wantActive:  -1,
		},
		{
			name: "all steps disabled default initial",
			steps: []StepDef{
				{ID: "a", Disabled: true},
				{ID: "b", Disabled: true},
			},
			initialStep: 0,
			wantActive:  -1,
		},
		{
			name: "all steps disabled explicit initial",
			steps: []StepDef{
				{ID: "a", Disabled: true},
				{ID: "b", Disabled: true},
			},
			initialStep: 1,
			wantActive:  -1,
		},
		{
			name: "first disabled second enabled",
			steps: []StepDef{
				{ID: "a", Disabled: true},
				{ID: "b", Disabled: false},
			},
			initialStep: 0,
			wantActive:  1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := NewStepper(ctx, StepperOptions{Steps: tc.steps, InitialStep: tc.initialStep})
			if got := st.ActiveIndexSignal().Peek(); got != tc.wantActive {
				t.Errorf("Active() got %d, want %d", got, tc.wantActive)
			}
		})
	}
}
