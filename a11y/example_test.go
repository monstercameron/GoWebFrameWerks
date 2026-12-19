package a11y_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleNewDialog() {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	dlg := a11y.NewDialog(ctx, a11y.DialogOptions{
		AnnounceTitle: "Confirm delete",
	})
	dlg.Show()
	fmt.Println(dlg.ID(), dlg.TitleID(), dlg.OpenSignal().Peek())

	dlg.HandleKeyDown("Escape")
	fmt.Println(dlg.OpenSignal().Peek(), len(a11y.Announcements(ctx)))
	// Output:
	// dialog-1 dialog-1-title true
	// false 1
}

func ExampleNewTabs() {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	tabs := a11y.NewTabs(ctx, a11y.TabsOptions{
		Items: []a11y.TabItem{
			{Label: "Overview"},
			{Label: "Billing", Disabled: true},
			{Label: "Settings"},
		},
		Orientation: a11y.OrientationHorizontal,
	})
	tabs.HandleKeyDown("ArrowRight")
	fmt.Println(tabs.ActiveIndexSignal().Peek(), tabs.FocusedIndexSignal().Peek())
	// Output:
	// 2 2
}

func ExampleNewCombobox() {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	cb := a11y.NewCombobox(ctx, a11y.ComboboxOptions{
		Options: []a11y.ComboboxOption{
			{Value: "go", Label: "Go"},
			{Value: "rust", Label: "Rust", Disabled: true},
			{Value: "zig", Label: "Zig"},
		},
	})
	cb.QuerySignal().Set("g")
	fmt.Println(cb.Filtered(rx.Untracked()))

	cb.HandleKeyDown("ArrowDown")
	cb.HandleKeyDown("Enter")
	fmt.Println(cb.SelectedSignal().Peek(), cb.OpenSignal().Peek())
	// Output:
	// [0 2]
	// go false
}
