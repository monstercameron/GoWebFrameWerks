package parallel_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/parallel"
)

func ExampleDefine() {
	reg := parallel.NewRegistry()
	double := parallel.Define(reg, "math.double", func(_ context.Context, n int) (int, error) {
		return n * 2, nil
	})

	pool := parallel.NewPool(reg, parallel.WithMaxWorkers(2))
	defer pool.Close()

	ctx := pool.BindRuntime(context.Background())
	out, err := double.Run(ctx, 21)
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output:
	// 42
}

func ExampleMap() {
	reg := parallel.NewRegistry()
	square := parallel.Define(reg, "math.square", func(_ context.Context, n int) (int, error) {
		return n * n, nil
	})

	pool := parallel.NewPool(reg, parallel.WithMaxWorkers(2))
	defer pool.Close()

	ctx := pool.BindRuntime(context.Background())
	results, err := parallel.Map(ctx, []int{1, 2, 3, 4}, square)
	if err != nil {
		panic(err)
	}
	fmt.Println(results)
	// Output:
	// [1 4 9 16]
}
