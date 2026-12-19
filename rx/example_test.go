package rx_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleNew() {
	count := rx.New(1)
	fmt.Println(count.Peek())

	count.Set(2)
	count.Update(func(v int) int { return v * 10 })
	fmt.Println(count.Peek())
	// Output:
	// 1
	// 20
}

func ExampleNewMemo() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	first := rx.New("Ada")
	last := rx.New("Lovelace")

	full := rx.NewMemo(ctx, func(t *rx.Track) string {
		return first.Get(t) + " " + last.Get(t)
	})
	fmt.Println(full.Peek())

	first.Set("Augusta")
	fmt.Println(full.Peek())
	// Output:
	// Ada Lovelace
	// Augusta Lovelace
}

func ExampleBatch() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	a := rx.New(1)
	b := rx.New(2)
	sum := rx.NewMemo(ctx, func(t *rx.Track) int {
		return a.Get(t) + b.Get(t)
	})

	runs := 0
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		runs++
		fmt.Printf("run %d: sum=%d\n", runs, sum.Get(t))
	})
	rx.Flush(ctx)

	rx.Batch(ctx, func() {
		a.Set(10)
		b.Set(20)
	})
	// Output:
	// run 1: sum=3
	// run 2: sum=30
}

func ExampleNewKeyedList() {
	type task struct {
		ID   string
		Done bool
	}

	tasks := rx.NewKeyedList([]task{
		{ID: "a", Done: false},
		{ID: "b", Done: false},
	}, func(t task) string { return t.ID })

	tasks.UpdateKey("a", func(t *task) { t.Done = true })
	tasks.Append(task{ID: "c", Done: false})

	for _, item := range tasks.PeekAll() {
		fmt.Printf("%s:%v\n", item.ID, item.Done)
	}
	// Output:
	// a:true
	// b:false
	// c:false
}

func ExampleNewSelector() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	active := rx.New("home")
	isSelected := rx.NewSelector(ctx, active.Get)

	fmt.Println(isSelected.PeekSelected("home"), isSelected.PeekSelected("settings"))

	active.Set("settings")
	fmt.Println(isSelected.PeekSelected("home"), isSelected.PeekSelected("settings"))
	// Output:
	// true false
	// false true
}

func ExampleProvide() {
	themeKey := rx.NewKey[string]()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	scoped := rx.Provide(ctx, themeKey, "solarized")
	fmt.Println(rx.MustUse(scoped, themeKey))
	// Output:
	// solarized
}
