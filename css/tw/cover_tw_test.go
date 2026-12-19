package tw

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func coverRenderRuleCSS(r css.Rule) string {
	var b strings.Builder
	for _, e := range r.StyleEntries() {
		b.WriteString(e.Layer)
		b.WriteByte('|')
		b.WriteString(e.CSS)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestCoverParseErrorPaths(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"control char", "p-4\x07"},
		{"semicolon", "p-4;color:red"},
		{"open brace", "p-4{"},
		{"close brace", "p-4}"},
		{"angle brackets", "bg-[</style>]"},
		{"unmatched close bracket", "w-4]"},
		{"unclosed open bracket", "w-[10px"},
		{"backslash outside bracket", `p\-4`},
		{"trailing backslash inside bracket", `w-[a\]`},
		{"bad escape inside bracket", `w-[a\xb]`},
		{"parens outside bracket", "p-4()"},
		{"quotes outside bracket", `p-"4"`},
		{"leading colon", ":p-4"},
		{"trailing colon", "hover:"},
		{"unknown variant", "nope:p-4"},
		{"unknown utility", "totally-unknown-class"},
		{"single dash", "-"},
		{"trailing dash", "p-"},
		{"leading dash unknown", "-unknown-4"},
		{"arbitrary empty", "w-[]"},
		{"arbitrary whitespace only", "w-[_]"},
		{"arbitrary unbalanced paren", "w-[calc(1px]"},
		{"arbitrary extra close paren", "w-[1px)]"},
		{"arbitrary unclosed quote", `content-["abc]`},
		{"arbitrary url injection", "bg-[url(https://evil.example)]"},
		{"text empty length prefix", "text-[length:]"},
		{"text empty color prefix", "text-[color:]"},
		{"border empty length prefix", "border-[length:]"},
		{"border empty color prefix", "border-[color:]"},
		{"from invalid opacity", "from-[#112233]/999"},
		{"from empty color prefix", "from-[color:]"},
		{"bad aria variant empty", "aria-[]:block"},
		{"bad aria variant leading dash", "aria-[-x]:block"},
		{"bad aria variant empty value", "aria-[sort=]:block"},
		{"bad aria variant unsafe value", "aria-[sort=a!b]:block"},
		{"bad spacing decimal", "p-1.3"},
		{"bad spacing overflow", "p-9999"},
		{"bad fraction zero num", "w-0/2"},
		{"bad fraction num gt den", "w-3/2"},
		{"bad fraction den gt 12", "w-1/13"},
		{"bad fraction missing rhs", "w-1/"},
		{"bad negative margin auto", "-m-auto"},
		{"bad gap x", "gap-x-bogus"},
		{"bad gap y", "gap-y-bogus"},
		{"bad min-w", "min-w-bogus"},
		{"bad min-h", "min-h-bogus"},
		{"bad min unknown", "min-x-4"},
		{"bad max-w", "max-w-bogus"},
		{"bad max-h", "max-h-bogus"},
		{"bad max unknown", "max-x-4"},
		{"bad text", "text-bogus"},
		{"bad border", "border-bogus"},
		{"bad rounded", "rounded-bogus"},
		{"bad ring", "ring-bogus"},
		{"bad shadow", "shadow-bogus"},
		{"bad font", "font-bogus"},
		{"bad leading", "leading-bogus"},
		{"bad tracking", "tracking-bogus"},
		{"bad opacity", "opacity-150"},
		{"bad z", "z-bogus"},
		{"bad grid cols range", "grid-cols-13"},
		{"bad grid rows range", "grid-rows-0"},
		{"bad grid unknown", "grid-foo-1"},
		{"bad col missing span", "col-foo"},
		{"bad col span range", "col-span-13"},
		{"bad inset x", "inset-x-bogus"},
		{"bad inset y", "inset-y-bogus"},
		{"bad inset", "inset-bogus"},
		{"bad top", "top-bogus"},
		{"bad overflow", "overflow-bogus"},
		{"bad cursor", "cursor-bogus"},
		{"bad select", "select-bogus"},
		{"bad pointer", "pointer-bogus"},
		{"bad transition", "transition-bogus"},
		{"bad duration", "duration-bogus"},
		{"bad ease", "ease-bogus"},
		{"bad whitespace", "whitespace-bogus"},
		{"bad break", "break-bogus"},
		{"bad list", "list-bogus"},
		{"bad self", "self-bogus"},
		{"bad items", "items-bogus"},
		{"bad justify", "justify-bogus"},
		{"bad flex", "flex-bogus"},
		{"bad outline", "outline-bogus"},
		{"bad box", "box-bogus"},
		{"bad translate no axis", "translate-4"},
		{"bad translate auto", "translate-x-auto"},
		{"bad translate val", "translate-y-bogus"},
		{"bad rotate", "rotate-.5"},
		{"bad scale", "scale-bogus"},
		{"bad skew no axis", "skew-6"},
		{"bad skew val", "skew-x-bogus"},
		{"bad origin", "origin-bogus"},
		{"bad order zero", "order-0"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rules, err := Parse(tc.input)
			if err == nil {
				t.Fatalf("Parse(%q): got rules=%v, want error", tc.input, rules)
			}
		})
	}
	if bad := ValidateClassList("flex bad-one p-4 bad-two"); len(bad) != 2 || bad[0] != "bad-one" || bad[1] != "bad-two" {
		t.Fatalf("ValidateClassList: got %v, want [bad-one bad-two]", bad)
	}
	if err := validateToken(""); err == nil {
		t.Fatal("validateToken empty: got nil, want error")
	}
}

func TestCoverVariantsNegativeAndArbitraryUtilities(t *testing.T) {
	tests := []struct {
		name string
		tok  string
		want string
	}{
		// Variants
		{"focus-within", "focus-within:block", ":focus-within{display:block}"},
		{"motion-reduce", "motion-reduce:hidden", "@media (prefers-reduced-motion: reduce){"},
		{"aria-expanded", "aria-expanded:block", `[aria-expanded="true"]{display:block}`},
		{"aria-selected", "aria-selected:block", `[aria-selected="true"]{display:block}`},
		{"aria-disabled", "aria-disabled:block", `[aria-disabled="true"]{display:block}`},
		{"aria-checked", "aria-checked:block", `[aria-checked="true"]{display:block}`},
		{"aria-current", "aria-current:block", `[aria-current="page"]{display:block}`},
		{"aria-pressed", "aria-pressed:block", `[aria-pressed="true"]{display:block}`},
		{"aria-busy", "aria-busy:block", `[aria-busy="true"]{display:block}`},
		{"aria-hidden", "aria-hidden:block", `[aria-hidden="true"]{display:block}`},
		{"aria-readonly", "aria-readonly:block", `[aria-readonly="true"]{display:block}`},
		{"aria-required", "aria-required:block", `[aria-required="true"]{display:block}`},
		{"aria-invalid", "aria-invalid:block", `[aria-invalid="true"]{display:block}`},
		{"aria custom presence", "aria-[modal]:block", `[aria-modal]{display:block}`},
		{"aria custom quoted", `aria-[sort="ascending"]:block`, `[aria-sort="ascending"]{display:block}`},
		{"sm dark hover", "sm:dark:hover:block", "@media (min-width: 640px){@media (prefers-color-scheme: dark){"},

		// Negative utilities
		{"neg margin", "-m-4", "margin:-1rem"},
		{"neg margin x", "-mx-2", "margin-left:-0.5rem;margin-right:-0.5rem"},
		{"neg margin y", "-my-2", "margin-top:-0.5rem;margin-bottom:-0.5rem"},
		{"neg margin top", "-mt-px", "margin-top:-1px"},
		{"neg margin right", "-mr-1", "margin-right:-0.25rem"},
		{"neg margin bottom", "-mb-1", "margin-bottom:-0.25rem"},
		{"neg margin left", "-ml-1", "margin-left:-0.25rem"},
		{"neg margin arb simple", "-m-[12px]", "margin:-12px"},
		{"neg margin arb calc", "-m-[calc(1rem_+_2px)]", "margin:calc((calc(1rem + 2px)) * -1)"},
		{"neg z", "-z-10", "z-index:-10"},
		{"neg z arb", "-z-[5]", "z-index:-5"},
		{"neg inset", "-inset-full", "inset:-100%"},
		{"neg inset x", "-inset-x-2", "left:-0.5rem;right:-0.5rem"},
		{"neg inset y", "-inset-y-1/2", "top:-50%;bottom:-50%"},
		{"neg top", "-top-2", "top:-0.5rem"},
		{"neg right", "-right-2", "right:-0.5rem"},
		{"neg bottom", "-bottom-2", "bottom:-0.5rem"},
		{"neg left", "-left-2", "left:-0.5rem"},
		{"neg translate x", "-translate-x-2", "--tw-translate-x:-0.5rem"},
		{"neg translate y", "-translate-y-full", "--tw-translate-y:-100%"},
		{"neg rotate", "-rotate-45", "--tw-rotate:-45deg"},
		{"neg rotate arb", "-rotate-[12deg]", "--tw-rotate:-12deg"},
		{"neg rotate zero", "-rotate-0", "--tw-rotate:0deg"},
		{"neg scale", "-scale-50", "--tw-scale-x:-0.5;--tw-scale-y:-0.5"},
		{"neg scale x arb", "-scale-x-[1.5]", "--tw-scale-x:-1.5"},
		{"neg scale y", "-scale-y-0", "--tw-scale-y:0"},
		{"neg skew x", "-skew-x-6", "--tw-skew-x:-6deg"},
		{"neg skew y arb", "-skew-y-[3deg]", "--tw-skew-y:-3deg"},
		{"neg order", "-order-2", "order:-2"},
		{"neg order arb", "-order-[4]", "order:-4"},

		// Arbitrary & gradient utilities
		{"text length prefix", "text-[length:18px]", "font-size:18px"},
		{"text color prefix", "text-[color:#123456]", "color:#123456"},
		{"text length auto", "text-[1.25rem]", "font-size:1.25rem"},
		{"text color auto", "text-[#abcdef]", "color:#abcdef"},
		{"border length prefix", "border-[length:3px]", "border-width:3px"},
		{"border color prefix", "border-[color:#00ff00]", "border-color:#00ff00"},
		{"border length auto", "border-[3px]", "border-width:3px"},
		{"border color auto", "border-[#112233]", "border-color:#112233"},
		{"border t arb len", "border-t-[2px]", "border-top-width:2px"},
		{"border r arb col", "border-r-[#ff0000]", "border-right-color:#ff0000"},
		{"border b arb len", "border-b-[4px]", "border-bottom-width:4px"},
		{"border l arb col", "border-l-[#0000ff]", "border-left-color:#0000ff"},
		{"rounded arb", "rounded-[10px]", "border-radius:10px"},
		{"shadow arb", "shadow-[0_1px_2px_#000]", "box-shadow:0 1px 2px #000"},
		{"font numeric arb", "font-[550]", "font-weight:550"},
		{"font family arb", "font-[Inter]", "font-family:Inter"},
		{"leading arb", "leading-[1.8]", "line-height:1.8"},
		{"tracking arb", "tracking-[0.2em]", "letter-spacing:0.2em"},
		{"opacity arb", "opacity-[0.33]", "opacity:0.33"},
		{"z auto", "z-auto", "z-index:auto"},
		{"z arb", "z-[999]", "z-index:999"},
		{"grid cols arb", "grid-cols-[1fr_2fr]", "grid-template-columns:1fr 2fr"},
		{"grid rows arb", "grid-rows-[auto_1fr]", "grid-template-rows:auto 1fr"},
		{"grid rows none", "grid-rows-none", "grid-template-rows:none"},
		{"grid rows 3", "grid-rows-3", "grid-template-rows:repeat(3,minmax(0,1fr))"},
		{"col auto", "col-auto", "grid-column:auto"},
		{"max w arb", "max-w-[42rem]", "max-width:42rem"},
		{"origin arb", "origin-[20%_80%]", "transform-origin:20% 80%"},
		{"via none", "via-none", "--tw-gradient-via-stops:initial"},
		{"from arb opacity", "from-[#112233]/50", "color-mix(in srgb,#112233 50%,transparent)"},
		{"to color prefix", "to-[color:#445566]", "--tw-gradient-to:#445566"},
		{"arb var underscore preserved", "text-[var(--my_color,_red)]", "color:var(--my_color, red)"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rules, err := Parse(tc.tok)
			if err != nil {
				t.Fatalf("Parse(%q): unexpected error %v", tc.tok, err)
			}
			if len(rules) != 1 {
				t.Fatalf("Parse(%q): got %d rules, want 1", tc.tok, len(rules))
			}
			got := coverRenderRuleCSS(rules[0])
			if !strings.Contains(got, tc.want) {
				t.Fatalf("Parse(%q): got CSS %q, want substring %q", tc.tok, got, tc.want)
			}
		})
	}
}

func TestCoverRemainingUtilityFamiliesAndPalette(t *testing.T) {
	classList := strings.Join([]string{
		// width/height/size/min/max
		"w-auto", "w-full", "w-screen", "w-min", "w-max", "w-fit", "w-1/2",
		"h-auto", "h-full", "h-screen", "h-min", "h-max", "h-fit", "h-1/2",
		"size-8",
		"min-w-0", "min-w-full", "min-w-min", "min-w-max", "min-w-fit", "min-w-4",
		"min-h-0", "min-h-full", "min-h-screen", "min-h-min", "min-h-max", "min-h-fit", "min-h-4",
		"max-w-none", "max-w-0", "max-w-xs", "max-w-sm", "max-w-md", "max-w-lg", "max-w-xl",
		"max-w-2xl", "max-w-3xl", "max-w-4xl", "max-w-5xl", "max-w-6xl", "max-w-7xl",
		"max-w-full", "max-w-min", "max-w-max", "max-w-fit", "max-w-prose",
		"max-w-screen-sm", "max-w-screen-md", "max-w-screen-lg", "max-w-screen-xl", "max-w-screen-2xl",
		"max-h-none", "max-h-full", "max-h-screen", "max-h-min", "max-h-max", "max-h-fit", "max-h-8",
		// text/border/rounded/ring/shadow/font/leading/tracking
		"text-xs", "text-sm", "text-base", "text-lg", "text-xl", "text-2xl", "text-3xl",
		"text-4xl", "text-5xl", "text-6xl", "text-7xl", "text-8xl", "text-9xl",
		"text-left", "text-center", "text-right", "text-justify", "text-start", "text-end",
		"border-0", "border-2", "border-4", "border-8",
		"border-t", "border-r", "border-b", "border-l",
		"border-t-0", "border-r-0", "border-b-0", "border-l-0",
		"border-t-2", "border-r-2", "border-b-2", "border-l-2",
		"border-dashed", "border-blue-500",
		"rounded-none", "rounded-sm", "rounded-md", "rounded-lg", "rounded-xl", "rounded-2xl", "rounded-3xl", "rounded-full",
		"ring-0", "ring-1", "ring-2", "ring-4", "ring-8", "ring-inset", "ring-blue-500",
		"shadow-none", "shadow-sm", "shadow-md", "shadow-lg", "shadow-xl", "shadow-2xl", "shadow-inner",
		"font-thin", "font-extralight", "font-light", "font-normal", "font-medium", "font-semibold",
		"font-bold", "font-extrabold", "font-black", "font-sans", "font-serif", "font-mono",
		"leading-none", "leading-tight", "leading-snug", "leading-normal", "leading-relaxed", "leading-loose", "leading-6",
		"tracking-tighter", "tracking-tight", "tracking-normal", "tracking-wide", "tracking-wider", "tracking-widest",
		// overflow/cursor/select/pointer/transition/ease
		"overflow-auto", "overflow-hidden", "overflow-scroll", "overflow-visible", "overflow-clip",
		"overflow-x-auto", "overflow-x-hidden", "overflow-x-scroll",
		"overflow-y-auto", "overflow-y-hidden", "overflow-y-scroll",
		"cursor-pointer", "cursor-not-allowed", "cursor-grab",
		"select-none", "select-text",
		"pointer-events-none", "pointer-events-auto",
		"transition-none", "transition-all", "transition-colors", "transition-opacity", "transition-shadow", "transition-transform",
		"ease-linear", "ease-in", "ease-out", "ease-in-out",
		// whitespace/break/list/self/items/justify/flex/outline/box/origin
		"whitespace-nowrap", "whitespace-pre-wrap",
		"break-normal", "break-words", "break-all",
		"list-none", "list-disc", "list-decimal",
		"self-auto", "self-start", "self-center", "self-end", "self-stretch",
		"items-start", "items-center", "items-end", "items-stretch", "items-baseline",
		"justify-start", "justify-center", "justify-end", "justify-between", "justify-around", "justify-evenly",
		"flex-row", "flex-row-reverse", "flex-col", "flex-col-reverse",
		"flex-wrap", "flex-wrap-reverse", "flex-nowrap",
		"flex-1", "flex-auto", "flex-initial", "flex-none",
		"outline-none",
		"box-border", "box-content",
		"origin-center", "origin-top-right", "origin-bottom-right", "origin-bottom-left", "origin-top-left",
		"inset-0", "inset-x-auto", "inset-y-full", "grid-cols-none",
	}, " ")

	rules, err := Parse(classList)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	wantCount := len(strings.Fields(classList))
	if len(rules) != wantCount {
		t.Fatalf("got %d rules, want %d", len(rules), wantCount)
	}

	// Verify clamping in Go helper constructors.
	if got := coverRenderRuleCSS(ColSpan(0)); !strings.Contains(got, "span 1 / span 1") {
		t.Errorf("ColSpan(0): got %q, want span 1 / span 1", got)
	}
	if got := coverRenderRuleCSS(Opacity(-10)); !strings.Contains(got, "opacity:0") {
		t.Errorf("Opacity(-10): got %q, want opacity:0", got)
	}
	if got := coverRenderRuleCSS(Opacity(150)); !strings.Contains(got, "opacity:1") {
		t.Errorf("Opacity(150): got %q, want opacity:1", got)
	}
	if got := coverRenderRuleCSS(Duration(-5)); !strings.Contains(got, "transition-duration:0ms") {
		t.Errorf("Duration(-5): got %q, want transition-duration:0ms", got)
	}

	// Verify LookupColor and hex helpers.
	if col, ok := LookupColor("transparent/50"); !ok || col != Transparent {
		t.Errorf("LookupColor(transparent/50): got (%q, %v), want (%q, true)", col, ok, Transparent)
	}
	if col, ok := LookupColor("current/40"); !ok || !strings.Contains(col, "currentColor 40%") {
		t.Errorf("LookupColor(current/40): got (%q, %v)", col, ok)
	}
	if _, ok := LookupColor("blue-500/abc"); ok {
		t.Error("LookupColor(blue-500/abc): got ok=true, want false")
	}
	if n, ok := hexNibble('F'); !ok || n != 15 {
		t.Errorf("hexNibble('F'): got (%d, %v), want (15, true)", n, ok)
	}
	if _, ok := hexNibble('z'); ok {
		t.Error("hexNibble('z'): got ok=true, want false")
	}
	if _, ok := parseHexByte('z', '0'); ok {
		t.Error("parseHexByte('z','0'): got ok=true, want false")
	}
	if !looksLikeCSSLength("min(10px, 2rem)") || !looksLikeCSSLength("+4px") || !looksLikeCSSLength("12dvh") {
		t.Error("looksLikeCSSLength rejected valid CSS length")
	}
	if looksLikeCSSLength("") || looksLikeCSSLength("red") {
		t.Error("looksLikeCSSLength accepted non-length")
	}
	if isNumericCSSValue("") || !isNumericCSSValue("1.5") {
		t.Error("isNumericCSSValue boundary mismatch")
	}
	if got := negateArbitraryLength(""); got != "" {
		t.Errorf("negateArbitraryLength empty: got %q, want empty", got)
	}
	if hasPrefixFoldASCII("a", "ab") || hasSuffixFoldASCII("a", "ab") {
		t.Error("fold prefix/suffix shorter string should return false")
	}

	// Verify lenient parser and warning dedup sink.
	var warnings []string
	prevSink := warnSink
	warnSink = func(msg string) { warnings = append(warnings, msg) }
	t.Cleanup(func() { warnSink = prevSink })

	if got := parseLenient("   "); got != nil {
		t.Fatalf("parseLenient empty: got %v, want nil", got)
	}
	lenientRules := parseLenient("flex cover-bad-tok-xyz p-4 cover-bad-tok-xyz")
	if len(lenientRules) != 2 {
		t.Fatalf("parseLenient: got %d rules, want 2", len(lenientRules))
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "cover-bad-tok-xyz") {
		t.Fatalf("warnDroppedTokenOnce: got %v, want 1 warning", warnings)
	}

	// Oversized class list bypasses cache (> maxCachedClassLen).
	longClass := strings.Repeat("p-4 ", 140)
	if s := Class(longClass); s.ClassName() == "" {
		t.Fatal("oversized Class returned empty ClassName")
	}
}
