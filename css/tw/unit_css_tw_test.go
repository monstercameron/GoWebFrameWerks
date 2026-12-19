package tw_test

import (
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestPaletteMissingFamiliesAndOpacityBoundaries(t *testing.T) {
	shades := []string{"50", "100", "200", "300", "400", "500", "600", "700", "800", "900", "950"}
	for _, fam := range []string{"stone", "lime", "fuchsia"} {
		for _, shade := range shades {
			key := fam + "-" + shade
			got, ok := tw.LookupColor(key)
			if !ok || len(got) != 7 || got[0] != '#' {
				t.Fatalf("LookupColor(%q): got (%q, %v), want 7-char #rrggbb hex", key, got, ok)
			}
		}
	}

	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"current/0", "color-mix(in srgb,currentColor 0%,transparent)", true},
		{"current/100", "color-mix(in srgb,currentColor 100%,transparent)", true},
		{"blue-600/050", "rgb(37 99 235 / 50%)", true},
		{"blue-600/0050", "", false},
		{"blue-600/101", "", false},
		{"blue-600/00", "rgb(37 99 235 / 0%)", true},
		{"blue-600/99", "rgb(37 99 235 / 99%)", true},
		{"white/0", "rgb(255 255 255 / 0%)", true},
		{"black/100", "rgb(0 0 0 / 100%)", true},
		{"stone-500/40", "rgb(120 113 108 / 40%)", true},
		{"lime-500/60", "rgb(132 204 22 / 60%)", true},
		{"fuchsia-500/80", "rgb(217 70 239 / 80%)", true},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, ok := tw.LookupColor(tc.in)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("LookupColor(%q): got (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestParseAllVariantFamiliesAndEdgeCases(t *testing.T) {
	valid := []struct {
		name  string
		input string
		want  string
	}{
		{"sm", "sm:flex", "@media (min-width: 640px)"},
		{"md", "md:flex", "@media (min-width: 768px)"},
		{"lg", "lg:flex", "@media (min-width: 1024px)"},
		{"xl", "xl:flex", "@media (min-width: 1280px)"},
		{"2xl", "2xl:flex", "@media (min-width: 1536px)"},
		{"dark", "dark:flex", "@media (prefers-color-scheme: dark)"},
		{"motionReduce", "motion-reduce:transition-none", "@media (prefers-reduced-motion: reduce)"},
		{"hover", "hover:flex", ":hover{display:flex}"},
		{"focus", "focus:flex", ":focus{display:flex}"},
		{"focusVisible", "focus-visible:flex", ":focus-visible{display:flex}"},
		{"focusWithin", "focus-within:flex", ":focus-within{display:flex}"},
		{"active", "active:flex", ":active{display:flex}"},
		{"disabled", "disabled:flex", "fw-disabled|"},
		{"ariaSingleQuote", "aria-[sort='ascending']:flex", `[aria-sort="ascending"]`},
		{"ariaNumericDot", "aria-[level=1.5]:flex", `[aria-level="1.5"]`},
		{"ariaUnderscore", "aria-[mode=read_only]:flex", `[aria-mode="read_only"]`},
		{"disabledHover", "disabled:hover:bg-blue-600", "fw-disabled|"},
		{"hoverDisabled", "hover:disabled:bg-blue-600", "fw-disabled|"},
		{"deepStack", "dark:motion-reduce:lg:hover:focus-within:aria-expanded:aria-[sort=ascending]:bg-blue-600", `:hover:focus-within[aria-expanded="true"][aria-sort="ascending"]`},
		{"colonInArb", "md:text-[length:14px]", "font-size:14px"},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			rules, err := tw.Parse(tc.input)
			if err != nil {
				t.Fatalf("Parse(%q): got error %v, want nil", tc.input, err)
			}
			_, out, _ := sheetCSS(t, tw.Use(rules...))
			if !strings.Contains(out, tc.want) {
				t.Fatalf("Parse(%q): got %q, want substring %q", tc.input, out, tc.want)
			}
		})
	}

	invalid := []string{
		":flex",
		"::flex",
		"hover:",
		"hover:flex:",
		"md::flex",
		"unknown:flex",
		"aria-[sort='ascending\"]:flex",
		"aria-[SORT=asc]:flex",
		"aria-[sort-]:flex",
		"aria-[-sort]:flex",
		"aria-[123]:flex",
		"aria-[a=]:flex",
		"aria-[=b]:flex",
		"aria-[sort=a b]:flex",
		"aria-[a:b]:flex",
		// !important modifier is not implemented in css/tw (cascade uses @layer).
		"!p-4",
		"hover:!bg-red-500",
		"p-4!",
	}
	for _, bad := range invalid {
		t.Run("invalid/"+bad, func(t *testing.T) {
			rules, err := tw.Parse(bad)
			if err == nil {
				t.Fatalf("Parse(%q): got nil error (rules=%d), want error", bad, len(rules))
			}
			wantBad := strings.Fields(bad)
			errs := tw.ValidateClassList(bad)
			if len(errs) != len(wantBad) {
				t.Fatalf("ValidateClassList(%q): got %v, want %v", bad, errs, wantBad)
			}
			for i := range wantBad {
				if errs[i] != wantBad[i] {
					t.Fatalf("ValidateClassList(%q)[%d]: got %q, want %q", bad, i, errs[i], wantBad[i])
				}
			}
		})
	}
}

func TestParseUncoveredUtilityFamiliesAndBoundaries(t *testing.T) {
	valid := []struct {
		input string
		want  string
	}{
		// Spacing boundaries
		{"p-0", "padding:0"},
		{"p-0.5", "padding:0.125rem"},
		{"p-1000", "padding:250rem"},
		{"p-1000.5", "padding:250.125rem"},
		{"-m-4", "margin:-1rem"},
		{"-mx-2", "margin-left:-0.5rem"},
		{"-my-1", "margin-top:-0.25rem"},
		{"-mt-px", "margin-top:-1px"},
		{"-mr-0", "margin-right:0"},
		{"-mb-0.5", "margin-bottom:-0.125rem"},
		{"-ml-[1rem]", "margin-left:-1rem"},
		{"gap-x-4", "column-gap:1rem"},
		{"gap-y-2", "row-gap:0.5rem"},
		// Width / Height / Size / Min / Max
		{"w-auto", "width:auto"},
		{"w-full", "width:100%"},
		{"w-screen", "width:100vw"},
		{"w-min", "width:min-content"},
		{"w-max", "width:max-content"},
		{"w-fit", "width:fit-content"},
		{"w-1/1", "width:100%"},
		{"w-1/12", "width:8.333333%"},
		{"w-12/12", "width:100%"},
		{"h-auto", "height:auto"},
		{"h-full", "height:100%"},
		{"h-min", "height:min-content"},
		{"h-max", "height:max-content"},
		{"h-fit", "height:fit-content"},
		{"h-1/3", "height:33.333333%"},
		{"size-4", "width:1rem;height:1rem"},
		{"min-w-0", "min-width:0"},
		{"min-w-full", "min-width:100%"},
		{"min-w-min", "min-width:min-content"},
		{"min-w-max", "min-width:max-content"},
		{"min-w-fit", "min-width:fit-content"},
		{"min-w-8", "min-width:2rem"},
		{"min-h-0", "min-height:0"},
		{"min-h-full", "min-height:100%"},
		{"min-h-min", "min-height:min-content"},
		{"min-h-max", "min-height:max-content"},
		{"min-h-fit", "min-height:fit-content"},
		{"min-h-8", "min-height:2rem"},
		{"max-w-none", "max-width:none"},
		{"max-w-0", "max-width:0"},
		{"max-w-xs", "max-width:20rem"},
		{"max-w-sm", "max-width:24rem"},
		{"max-w-md", "max-width:28rem"},
		{"max-w-lg", "max-width:32rem"},
		{"max-w-xl", "max-width:36rem"},
		{"max-w-2xl", "max-width:42rem"},
		{"max-w-3xl", "max-width:48rem"},
		{"max-w-5xl", "max-width:64rem"},
		{"max-w-6xl", "max-width:72rem"},
		{"max-w-7xl", "max-width:80rem"},
		{"max-w-full", "max-width:100%"},
		{"max-w-min", "max-width:min-content"},
		{"max-w-max", "max-width:max-content"},
		{"max-w-fit", "max-width:fit-content"},
		{"max-w-prose", "max-width:65ch"},
		{"max-w-screen-sm", "max-width:640px"},
		{"max-w-screen-md", "max-width:768px"},
		{"max-w-screen-lg", "max-width:1024px"},
		{"max-w-screen-xl", "max-width:1280px"},
		{"max-w-screen-2xl", "max-width:1536px"},
		{"max-h-none", "max-height:none"},
		{"max-h-full", "max-height:100%"},
		{"max-h-screen", "max-height:100vh"},
		{"max-h-min", "max-height:min-content"},
		{"max-h-max", "max-height:max-content"},
		{"max-h-fit", "max-height:fit-content"},
		{"max-h-12", "max-height:3rem"},
		// Text
		{"text-xs", "font-size:0.75rem"},
		{"text-sm", "font-size:0.875rem"},
		{"text-base", "font-size:1rem"},
		{"text-lg", "font-size:1.125rem"},
		{"text-xl", "font-size:1.25rem"},
		{"text-3xl", "font-size:1.875rem"},
		{"text-4xl", "font-size:2.25rem"},
		{"text-5xl", "font-size:3rem"},
		{"text-6xl", "font-size:3.75rem"},
		{"text-7xl", "font-size:4.5rem"},
		{"text-8xl", "font-size:6rem"},
		{"text-9xl", "font-size:8rem"},
		{"text-left", "text-align:left"},
		{"text-right", "text-align:right"},
		{"text-justify", "text-align:justify"},
		{"text-start", "text-align:start"},
		{"text-end", "text-align:end"},
		{"text-[.875rem]", "font-size:.875rem"},
		{"text-[-1px]", "font-size:-1px"},
		{"text-[+2px]", "font-size:+2px"},
		{"text-[min(1rem,2vw)]", "font-size:min(1rem,2vw)"},
		{"text-[max(1rem,2vw)]", "font-size:max(1rem,2vw)"},
		{"text-[color:var(--fg)]", "color:var(--fg)"},
		// Border
		{"border-0", "border-width:0px"},
		{"border-2", "border-width:2px"},
		{"border-4", "border-width:4px"},
		{"border-8", "border-width:8px"},
		{"border-t", "border-top-width:1px"},
		{"border-r", "border-right-width:1px"},
		{"border-b", "border-bottom-width:1px"},
		{"border-l", "border-left-width:1px"},
		{"border-t-0", "border-top-width:0px"},
		{"border-r-0", "border-right-width:0px"},
		{"border-b-0", "border-bottom-width:0px"},
		{"border-l-0", "border-left-width:0px"},
		{"border-t-2", "border-top-width:2px"},
		{"border-r-2", "border-right-width:2px"},
		{"border-b-2", "border-bottom-width:2px"},
		{"border-l-2", "border-left-width:2px"},
		{"border-t-[2px]", "border-top-width:2px"},
		{"border-r-[#f00]", "border-right-color:#f00"},
		{"border-b-[1px]", "border-bottom-width:1px"},
		{"border-l-[blue]", "border-left-color:blue"},
		{"border-[length:3px]", "border-width:3px"},
		{"border-solid", "border-style:solid"},
		{"border-dotted", "border-style:dotted"},
		{"border-double", "border-style:double"},
		{"border-none", "border-style:none"},
		// Rounded / Ring / Shadow
		{"rounded-none", "border-radius:0px"},
		{"rounded-sm", "border-radius:0.125rem"},
		{"rounded-md", "border-radius:0.375rem"},
		{"rounded-lg", "border-radius:0.5rem"},
		{"rounded-xl", "border-radius:0.75rem"},
		{"rounded-3xl", "border-radius:1.5rem"},
		{"rounded-full", "border-radius:9999px"},
		{"ring-0", "0 0 0 0px var(--tw-ring-color,transparent)"},
		{"ring-1", "0 0 0 1px var(--tw-ring-color,rgb(59 130 246 / 50%))"},
		{"ring-4", "0 0 0 4px var(--tw-ring-color,rgb(59 130 246 / 50%))"},
		{"ring-8", "0 0 0 8px var(--tw-ring-color,rgb(59 130 246 / 50%))"},
		{"ring-inset", "inset 0 0 0 3px var(--tw-ring-color,rgb(59 130 246 / 50%))"},
		{"shadow-none", "box-shadow:none"},
		{"shadow-sm", "box-shadow:0 1px 2px 0 rgb(0 0 0 / 5%)"},
		{"shadow-md", "box-shadow:0 4px 6px -1px rgb(0 0 0 / 10%)"},
		{"shadow-lg", "box-shadow:0 10px 15px -3px rgb(0 0 0 / 10%)"},
		{"shadow-2xl", "box-shadow:0 25px 50px -12px rgb(0 0 0 / 25%)"},
		{"shadow-inner", "box-shadow:inset 0 2px 4px 0 rgb(0 0 0 / 5%)"},
		// Font / Leading / Tracking / Z / Grid / Col / Inset
		{"font-thin", "font-weight:100"},
		{"font-extralight", "font-weight:200"},
		{"font-light", "font-weight:300"},
		{"font-normal", "font-weight:400"},
		{"font-medium", "font-weight:500"},
		{"font-semibold", "font-weight:600"},
		{"font-extrabold", "font-weight:800"},
		{"font-black", "font-weight:900"},
		{"font-sans", "font-family:ui-sans-serif"},
		{"font-serif", "font-family:ui-serif"},
		{"leading-none", "line-height:1"},
		{"leading-snug", "line-height:1.375"},
		{"leading-normal", "line-height:1.5"},
		{"leading-relaxed", "line-height:1.625"},
		{"leading-loose", "line-height:2"},
		{"leading-3", "line-height:0.75rem"},
		{"leading-12", "line-height:3rem"},
		{"tracking-tighter", "letter-spacing:-0.05em"},
		{"tracking-tight", "letter-spacing:-0.025em"},
		{"tracking-normal", "letter-spacing:0em"},
		{"tracking-wider", "letter-spacing:0.05em"},
		{"tracking-widest", "letter-spacing:0.1em"},
		{"tracking-[0.2em]", "letter-spacing:0.2em"},
		{"z-auto", "z-index:auto"},
		{"z-100000", "z-index:100000"},
		{"-z-0", "z-index:0"},
		{"-z-[5]", "z-index:-5"},
		{"z-[5]", "z-index:5"},
		{"grid-cols-none", "grid-template-columns:none"},
		{"grid-rows-none", "grid-template-rows:none"},
		{"grid-rows-1", "grid-template-rows:repeat(1,minmax(0,1fr))"},
		{"grid-rows-12", "grid-template-rows:repeat(12,minmax(0,1fr))"},
		{"col-auto", "grid-column:auto"},
		{"inset-x-4", "left:1rem;right:1rem"},
		{"inset-y-2", "top:0.5rem;bottom:0.5rem"},
		{"inset-auto", "inset:auto"},
		{"inset-full", "inset:100%"},
		{"-inset-x-4", "left:-1rem;right:-1rem"},
		{"-inset-y-1/2", "top:-50%;bottom:-50%"},
		{"-inset-full", "inset:-100%"},
		{"-inset-[4px]", "inset:-4px"},
		// Overflow / Cursor / Select / Pointer / Transition / Ease
		{"overflow-auto", "overflow:auto"},
		{"overflow-scroll", "overflow:scroll"},
		{"overflow-visible", "overflow:visible"},
		{"overflow-clip", "overflow:clip"},
		{"overflow-x-hidden", "overflow-x:hidden"},
		{"overflow-x-scroll", "overflow-x:scroll"},
		{"overflow-y-auto", "overflow-y:auto"},
		{"overflow-y-scroll", "overflow-y:scroll"},
		{"cursor-not-allowed", "cursor:not-allowed"},
		{"cursor-auto", "cursor:auto"},
		{"cursor-default", "cursor:default"},
		{"cursor-wait", "cursor:wait"},
		{"cursor-text", "cursor:text"},
		{"cursor-move", "cursor:move"},
		{"cursor-grab", "cursor:grab"},
		{"cursor-grabbing", "cursor:grabbing"},
		{"cursor-help", "cursor:help"},
		{"cursor-crosshair", "cursor:crosshair"},
		{"select-text", "user-select:text"},
		{"select-all", "user-select:all"},
		{"select-auto", "user-select:auto"},
		{"pointer-events-auto", "pointer-events:auto"},
		{"transition-none", "transition:none"},
		{"transition-colors", "transition:color,background-color"},
		{"transition-opacity", "transition:opacity 150ms"},
		{"transition-shadow", "transition:box-shadow 150ms"},
		{"transition-transform", "transition:transform 150ms"},
		{"duration-0", "transition-duration:0ms"},
		{"duration-100000", "transition-duration:100000ms"},
		{"ease-linear", "transition-timing-function:linear"},
		{"ease-in", "transition-timing-function:cubic-bezier(0.4,0,1,1)"},
		{"ease-out", "transition-timing-function:cubic-bezier(0,0,0.2,1)"},
		// WhiteSpace / Break / List / Self / Items / Justify / Flex / Outline / Box / Origin
		{"whitespace-normal", "white-space:normal"},
		{"whitespace-nowrap", "white-space:nowrap"},
		{"whitespace-pre", "white-space:pre"},
		{"whitespace-pre-line", "white-space:pre-line"},
		{"whitespace-pre-wrap", "white-space:pre-wrap"},
		{"whitespace-break-spaces", "white-space:break-spaces"},
		{"break-normal", "overflow-wrap:normal;word-break:normal"},
		{"break-words", "overflow-wrap:break-word"},
		{"break-all", "word-break:break-all"},
		{"list-none", "list-style:none"},
		{"list-disc", "list-style:disc"},
		{"list-decimal", "list-style:decimal"},
		{"self-auto", "align-self:auto"},
		{"self-start", "align-self:flex-start"},
		{"self-center", "align-self:center"},
		{"self-end", "align-self:flex-end"},
		{"self-stretch", "align-self:stretch"},
		{"items-start", "align-items:flex-start"},
		{"items-end", "align-items:flex-end"},
		{"items-stretch", "align-items:stretch"},
		{"items-baseline", "align-items:baseline"},
		{"justify-start", "justify-content:flex-start"},
		{"justify-center", "justify-content:center"},
		{"justify-end", "justify-content:flex-end"},
		{"justify-between", "justify-content:space-between"},
		{"justify-around", "justify-content:space-around"},
		{"flex-row-reverse", "flex-direction:row-reverse"},
		{"flex-col-reverse", "flex-direction:column-reverse"},
		{"flex-wrap-reverse", "flex-wrap:wrap-reverse"},
		{"flex-nowrap", "flex-wrap:nowrap"},
		{"flex-auto", "flex:1 1 auto"},
		{"flex-initial", "flex:0 1 auto"},
		{"flex-none", "flex:none"},
		{"outline-none", "outline:2px solid transparent;outline-offset:2px"},
		{"box-border", "box-sizing:border-box"},
		{"box-content", "box-sizing:content-box"},
		{"origin-top", "transform-origin:top"},
		{"origin-right", "transform-origin:right"},
		{"origin-bottom", "transform-origin:bottom"},
		{"origin-left", "transform-origin:left"},
		{"origin-top-right", "transform-origin:top right"},
		{"origin-bottom-left", "transform-origin:bottom left"},
		// Nested var() inside arbitrary value
		{"bg-[var(--a_b,var(--c_d))]", "background-color:var(--a_b,var(--c_d))"},
		{"bg-[var(--a_b,_#fff)]", "background-color:var(--a_b, #fff)"},
		// Gradient arbitrary opacity boundaries
		{"from-[#008080]/0", "--tw-gradient-from:color-mix(in srgb,#008080 0%,transparent)"},
		{"to-[#008080]/100", "--tw-gradient-to:color-mix(in srgb,#008080 100%,transparent)"},
		// Zero rotate decimal (sign suppressed, decimal preserved)
		{"-rotate-0.0", "--tw-rotate:0.0deg"},
	}

	for _, tc := range valid {
		t.Run("valid/"+tc.input, func(t *testing.T) {
			rules, err := tw.Parse(tc.input)
			if err != nil {
				t.Fatalf("Parse(%q): got err %v, want nil", tc.input, err)
			}
			_, out, _ := sheetCSS(t, tw.Use(rules...))
			if !strings.Contains(out, tc.want) {
				t.Fatalf("Parse(%q): got %q, want substring %q", tc.input, out, tc.want)
			}
		})
	}

	invalid := []string{
		"-",
		"p-",
		"p-1001",
		"p-.5",
		"p-1.",
		"p-1.0",
		"p-0000001",
		"-m-auto",
		"-m-bad",
		"-p-4",
		"-unknown-4",
		"gap-x-bad",
		"gap-y-bad",
		"gap-bad",
		"w-0/4",
		"w-5/4",
		"w-1/13",
		"w-1/0",
		"w-/4",
		"w-1/",
		"w-bad",
		"h-bad",
		"size-bad",
		"min-w-bad",
		"min-h-bad",
		"min-bad",
		"max-w-bad",
		"max-h-bad",
		"max-bad",
		"border-[length:]",
		"border-[color:]",
		"border-x-[2px]",
		"border-bad",
		"rounded-bad",
		"ring-3",
		"ring-bad",
		"shadow-bad",
		"font-bad",
		"leading-2",
		"leading-13",
		"leading-bad",
		"tracking-bad",
		"z-100001",
		"-z-auto",
		"grid-rows-0",
		"grid-rows-13",
		"grid-flow-col",
		"col-bad",
		"-inset-auto",
		"inset-x-bad",
		"inset-y-bad",
		"inset-bad",
		"right-bad",
		"overflow-bad",
		"cursor-bad",
		"select-bad",
		"pointer-bad",
		"transition-bad",
		"duration-100001",
		"ease-bad",
		"whitespace-bad",
		"break-bad",
		"list-bad",
		"self-bad",
		"items-bad",
		"justify-bad",
		"flex-bad",
		"outline-solid",
		"box-bad",
		"from-[]/50",
		"from-[#008080]/",
		"from-[#008080]/abc",
		"rotate-123456789",
		"rotate-1.2.3",
		"bg-[trailing\\]",
		"bg-[bad\\x]",
		"bg-\u2028red",
		"bg-\u2029red",
		"bg-\xff\xfe",
		strings.Repeat("a", 8192),
	}
	for _, bad := range invalid {
		name := bad
		if len(name) > 32 {
			name = "huge_" + strconv.Itoa(len(name))
		}
		t.Run("invalid/"+name, func(t *testing.T) {
			if rules, err := tw.Parse(bad); err == nil {
				t.Fatalf("Parse(%q): got nil error (rules=%d), want error", name, len(rules))
			}
		})
	}
}

func TestTypedHelpersClampingAndClassWhenNil(t *testing.T) {
	_, colOut, _ := sheetCSS(t, tw.Use(tw.ColSpan(0)))
	assertContains(t, colOut, "grid-column:span 1 / span 1")
	_, colNegOut, _ := sheetCSS(t, tw.Use(tw.ColSpan(-3)))
	assertContains(t, colNegOut, "grid-column:span 1 / span 1")

	_, opLowOut, _ := sheetCSS(t, tw.Use(tw.Opacity(-10)))
	assertContains(t, opLowOut, "opacity:0")
	_, opHighOut, _ := sheetCSS(t, tw.Use(tw.Opacity(150)))
	assertContains(t, opHighOut, "opacity:1")

	_, durNegOut, _ := sheetCSS(t, tw.Use(tw.Duration(-50)))
	assertContains(t, durNegOut, "transition-duration:0ms")

	if bad := tw.ValidateClassList("   \t\n  "); bad != nil {
		t.Fatalf("ValidateClassList(whitespace): got %v, want nil", bad)
	}

	nilItem := tw.ClassWhen(nil, "flex bg-blue-600").(view.DynamicStyleItem)
	if nilItem.When(rx.Untracked()) {
		t.Fatal("ClassWhen(nil) evaluated true, want false")
	}

	// Reactive tracking propagates through tw.ClassWhen.
	ctx, owner := rx.NewRootContext(t.Context())
	t.Cleanup(owner.Dispose)
	flag := rx.New(false)
	dyn := tw.ClassWhen(flag.Get, "hidden").(view.DynamicStyleItem)
	var got bool
	var runs int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		runs++
		got = dyn.When(tr)
	})
	if runs != 1 || got {
		t.Fatalf("initial ClassWhen watch: runs=%d got=%v, want (1, false)", runs, got)
	}
	flag.Set(true)
	if runs != 2 || !got {
		t.Fatalf("after flag.Set(true): runs=%d got=%v, want (2, true)", runs, got)
	}
}

func TestConcurrentClassDeterminism(t *testing.T) {
	const workers = 12
	const classList = "flex flex-col gap-2 md:flex-row dark:hover:bg-blue-600/80 disabled:opacity-50"
	ref := tw.Class(classList)

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(id int) {
			defer wg.Done()
			got := tw.Class(classList)
			if got.ClassName() != ref.ClassName() {
				t.Errorf("worker %d: got class %q, want %q", id, got.ClassName(), ref.ClassName())
			}
			gotE := got.StyleEntries()
			refE := ref.StyleEntries()
			if len(gotE) != len(refE) {
				t.Errorf("worker %d: got %d entries, want %d", id, len(gotE), len(refE))
				return
			}
			for j := range refE {
				if gotE[j] != refE[j] {
					t.Errorf("worker %d entry[%d]: got %+v, want %+v", id, j, gotE[j], refE[j])
				}
			}
		}(i)
	}
	wg.Wait()
}
