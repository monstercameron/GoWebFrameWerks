//go:build !js || !wasm

package tw_test

import (
	"context"
	"fmt"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleClass() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sink := css.NewSink()
	html := app.RenderNodeSSR(ctx, h.Button(
		tw.Class("inline-flex items-center px-4 py-2 bg-blue-600 text-white rounded-lg dark:md:hover:bg-blue-700/90"),
		h.T("Deploy"),
	), sink, nil, nil)

	renderedCSS := sink.Render()
	fmt.Println(strings.Contains(html, "class=\"fw-"))
	fmt.Println(strings.Contains(renderedCSS, "background-color:#2563eb"))
	fmt.Println(strings.Contains(renderedCSS, "rgb(29 78 216 / 90%)"))
	// Output:
	// true
	// true
	// true
}

func ExampleUse() {
	card := tw.Use(
		tw.Flex,
		tw.FlexCol,
		tw.Gap4,
		tw.P6,
		tw.BgWhite,
		tw.RoundedXL,
		tw.ShadowMD,
		tw.Dark(tw.BgSlate900, tw.TextWhite),
	)

	sheet := card.(css.Sheet)
	cls, entries := css.MergeSheets(sheet)
	fmt.Println(strings.HasPrefix(cls, "fw-"))
	fmt.Println(len(entries))
	fmt.Println(strings.Contains(entries[0].CSS, "padding:1.5rem"))
	// Output:
	// true
	// 2
	// true
}

func ExampleParse() {
	rules, err := tw.Parse("flex items-center gap-2 text-sm text-emerald-600")
	fmt.Println(err == nil)
	fmt.Println(len(rules))

	_, badErr := tw.Parse("bg-red-500;color:blue")
	fmt.Println(badErr != nil)
	// Output:
	// true
	// 5
	// true
}
