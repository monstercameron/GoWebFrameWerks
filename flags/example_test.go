package flags_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/flags"
)

func ExampleNewStatic() {
	provider := flags.NewStatic(
		map[string]bool{"dark_mode": true, "beta_search": false},
		map[string]string{"checkout_flow": "v2"},
	)

	ctx := flags.WithProvider(context.Background(), provider)
	fmt.Println(flags.Enabled(ctx, "dark_mode"))
	fmt.Println(flags.Variant(ctx, "checkout_flow"))
	// Output:
	// true
	// v2
}

func ExampleEnabled() {
	provider := flags.NewStatic(map[string]bool{"new_nav": true}, nil)
	ctx := flags.WithProvider(context.Background(), provider)

	fmt.Println(flags.Enabled(ctx, "new_nav"))
	fmt.Println(flags.Enabled(ctx, "unknown_flag"))
	// Output:
	// true
	// false
}
