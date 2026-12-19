package tools

import (
	"strings"
	"testing"
)

// twDriftValidTokens and twDriftInvalidTokens are one shared corpus for the
// two implementations of the css/tw token grammar: the runtime parser in the
// root module (css/tw, which panics in development builds and drops tokens in
// production) and fw vet's validateTWClassToken. cmd/fw is a separate module
// that does not require the root module, so it cannot import css/tw even in a
// test; the verdicts below were recorded from css/tw's ValidateClassList and
// are asserted against the vet implementation. When css/tw gains or drops a
// utility, regenerate the lists from the runtime verdicts and update
// validateTWUtility; a failure here means the two parsers have drifted.
//
// The valid list is every token written in css/tw's own tests plus fw vet's
// tests that css/tw accepts (all utility families, variants, arbitrary values).
const twDriftValidTokens = `
-bottom-2 -inset-[4px] -inset-full -inset-x-2 -inset-x-4 -inset-y-1/2 -left-2 -left-[8px] -m-4
-m-[12px] -m-[calc(1rem_+_2px)] -mb-0.5 -mb-1 -mb-2 -ml-1 -ml-[1rem] -mr-0 -mr-1 -mt-4 -mt-[2px]
-mt-[4px] -mt-px -mx-2 -my-1 -my-2 -order-2 -order-[4] -order-[5] -right-2 -rotate-0 -rotate-0.0
-rotate-45 -rotate-90 -rotate-[0.5turn] -rotate-[12deg] -scale-50 -scale-[1.25] -scale-x-50
-scale-x-[1.5] -scale-y-0 -scale-y-100 -skew-x-6 -skew-x-[15deg] -skew-y-3 -skew-y-[3deg] -top-2
-translate-x-1/2 -translate-x-2 -translate-x-[2rem] -translate-y-1/2
-translate-y-[calc(100%_-_1rem)] -translate-y-full -z-0 -z-10 -z-[5] 2xl:flex absolute
active:bg-blue-700 active:flex aria-[a=b]:bg-[#fff] aria-[current=step]:underline
aria-[haspopup]:cursor-pointer aria-[level=1.5]:flex aria-[modal]:block aria-[mode=read_only]:flex
aria-[sort='ascending']:flex aria-[sort=ascending]:font-bold aria-[sort=ascending]:text-blue-500
aria-busy:block aria-checked:block aria-current:block aria-current:underline aria-disabled:block
aria-disabled:opacity-50 aria-expanded:block aria-hidden:block aria-invalid:block aria-pressed:block
aria-readonly:block aria-required:block aria-selected:block aria-selected:font-bold
aria-selected:from-indigo-500 bg-[#000080] bg-[#008080]
bg-[linear-gradient(90deg,_#000080,_#1084d0)] bg-[rgba(0,128,128,0.85)] bg-[var(--a_b,_#fff)]
bg-[var(--a_b,var(--c_d))] bg-[var(--win_bg,_#c0c0c0)] bg-blue-600 bg-blue-600/80 bg-emerald-600
bg-gradient-to-b bg-gradient-to-bl bg-gradient-to-br bg-gradient-to-l bg-gradient-to-r
bg-gradient-to-t bg-gradient-to-tl bg-gradient-to-tr bg-indigo-600/80 bg-none bg-red-500 bg-white
block border border-0 border-2 border-4 border-8 border-[#000080] border-[#112233] border-[2px]
border-[3px] border-[color:#00ff00] border-[color:var(--border_hi)] border-[length:3px] border-b
border-b-0 border-b-2 border-b-[1px] border-b-[4px] border-blue-500 border-dashed border-dotted
border-double border-l border-l-0 border-l-2 border-l-[#0000ff] border-l-[blue] border-none border-r
border-r-0 border-r-2 border-r-[#f00] border-r-[#ff0000] border-red-500 border-slate-200
border-solid border-t border-t-0 border-t-2 border-t-[2px] bottom-1/2 bottom-[16px] box-border
box-content break-all break-normal break-words capitalize col-auto col-span-6 col-span-full
cursor-auto cursor-crosshair cursor-default cursor-grab cursor-grabbing cursor-help cursor-move
cursor-not-allowed cursor-pointer cursor-text cursor-wait dark:flex dark:focus-visible:scale-105
dark:hover:bg-blue-600/80 dark:hover:text-[rgb(240,248,255)] dark:md:hover:aria-checked:text-white
dark:md:hover:bg-blue-600/80 dark:md:hover:bg-blue-700/90 dark:to-slate-900
disabled:aria-invalid:border-rose-500 disabled:flex disabled:hover:bg-blue-600 disabled:opacity-50
disabled:opacity-[0.35] duration-0 duration-100000 duration-300 ease-in ease-in-out ease-linear
ease-out fixed flex flex-1 flex-auto flex-col flex-col-reverse flex-initial flex-none flex-nowrap
flex-row flex-row-reverse flex-wrap flex-wrap-reverse focus-visible:border-[2px] focus-visible:flex
focus-visible:ring-2 focus-visible:ring-indigo-500 focus-within:block focus-within:flex focus:flex
font-[550] font-black font-bold font-extrabold font-extralight font-light font-medium font-mono
font-normal font-sans font-semibold font-serif font-thin from-[#008080] from-[#008080]/0
from-[#008080]/50 from-[#0f172a]/50 from-[#112233]/50 from-[color:var(--accent)]
from-[color:var(--brand_start)] from-blue-500 from-blue-500/80 from-blue-600 from-white gap-2 gap-4
gap-[12px] gap-x-2 gap-x-4 gap-x-[6px] gap-y-2 gap-y-6 gap-y-[18px] grid grid-cols-12
grid-cols-[1fr_2fr] grid-cols-[230px_minmax(0,1fr)] grid-cols-none grid-rows-1 grid-rows-12
grid-rows-3 grid-rows-[auto_1fr] grid-rows-[auto_1fr_auto] grid-rows-none grow h-1 h-1/2 h-1/3 h-1/4
h-2 h-3 h-4 h-5 h-6 h-[calc(100vh_-_32px)] h-auto h-fit h-full h-max h-min h-screen hidden
hover:aria-expanded:bg-slate-100 hover:bg-[#000080] hover:bg-[#047857]
hover:bg-[var(--win_bg,_#000080)] hover:bg-emerald-700 hover:bg-none hover:disabled:bg-blue-600
hover:flex hover:from-red-500 inline inline-block inline-flex inset-0 inset-[4px] inset-auto
inset-full inset-x-4 inset-x-auto inset-y-2 inset-y-full items-baseline items-center items-end
items-start items-stretch justify-around justify-between justify-center justify-end justify-evenly
justify-start leading-12 leading-3 leading-6 leading-[1.35] leading-[1.4] leading-[1.8]
leading-loose leading-none leading-normal leading-relaxed leading-snug leading-tight left-1/2
left-[18px] lg:flex lg:px-8 list-decimal list-disc list-none lowercase m-0 m-1 m-10 m-12 m-2 m-3 m-4
m-5 m-6 m-8 m-[4px] m-[8px] max-h-12 max-h-8 max-h-[80vh] max-h-fit max-h-full max-h-max max-h-min
max-h-none max-h-screen max-w-0 max-w-2xl max-w-3xl max-w-4xl max-w-5xl max-w-6xl max-w-7xl
max-w-[42rem] max-w-[960px] max-w-fit max-w-full max-w-lg max-w-max max-w-md max-w-min max-w-none
max-w-prose max-w-screen-2xl max-w-screen-lg max-w-screen-md max-w-screen-sm max-w-screen-xl
max-w-sm max-w-xl max-w-xs mb-[7px] md:aria-selected:font-semibold md:bg-gradient-to-br md:flex
md:flex-row md:grid-cols-[200px_1fr] md:grid-cols-[230px_minmax(0,1fr)] md:hover:-translate-x-1/2
md:text-[length:14px] md:text-[length:var(--lg_text)] min-h-0 min-h-4 min-h-8 min-h-[200px]
min-h-fit min-h-full min-h-max min-h-min min-h-screen min-w-0 min-w-4 min-w-8 min-w-[160px]
min-w-fit min-w-full min-w-max min-w-min ml-[9px] motion-reduce:hidden motion-reduce:transition-none
mr-[6px] mt-[5px] mx-[auto] mx-auto my-2 my-[12px] no-underline opacity-80 opacity-[0.33]
opacity-[0.42] order-1 order-12 order-[42] order-[99] order-first order-last order-none
origin-[20%_80%] origin-[33%_75%] origin-bottom origin-bottom-left origin-bottom-right origin-center
origin-left origin-right origin-top origin-top-left origin-top-right outline outline-none
overflow-auto overflow-clip overflow-hidden overflow-scroll overflow-visible overflow-x-auto
overflow-x-hidden overflow-x-scroll overflow-y-auto overflow-y-hidden overflow-y-scroll p-0 p-0.5
p-1 p-10 p-1000 p-1000.5 p-12 p-2 p-3 p-4 p-5 p-6 p-8 p-[10px] pb-3 pb-[3px] pl-4 pl-[4px]
pointer-events-auto pointer-events-none pr-2 pr-[2px] pt-1 pt-[1px] px-2.5 px-4 px-[12px] px-[14px]
py-2 py-[6px] py-px relative right-0 right-[14px] ring ring-0 ring-1 ring-2 ring-4 ring-8
ring-blue-500 ring-inset rotate-12.5 rotate-45 rounded rounded-2xl rounded-3xl rounded-[10px]
rounded-[3px] rounded-full rounded-lg rounded-md rounded-none rounded-sm rounded-xl scale-100
scale-95 scale-x-50 select-all select-auto select-none select-text self-auto self-center self-end
self-start self-stretch shadow shadow-2xl shadow-[0_1px_2px_#000]
shadow-[inset_-1px_-1px_#0a0a0a,inset_1px_1px_#ffffff] shadow-[inset_-1px_-1px_#0a0a0a] shadow-inner
shadow-lg shadow-md shadow-none shadow-sm shadow-xl shrink-0 size-4 size-8 skew-x-6 skew-x-[15deg]
sm:-rotate-45 sm:dark:hover:block sm:flex sm:grid-cols-3 sr-only static sticky text-2xl text-3xl
text-4xl text-5xl text-6xl text-7xl text-8xl text-9xl text-[#abcdef] text-[#ffffff] text-[+2px]
text-[-1px] text-[.875rem] text-[1.25rem] text-[14px] text-[clamp(0.875rem,1.5vw,1.25rem)]
text-[color:#123456] text-[color:var(--fg)] text-[length:18px] text-[length:var(--body_size)]
text-[length:var(--fs)] text-[max(1rem,2vw)] text-[min(1rem,2vw)] text-[var(--my_color,_red)]
text-[var(--win_fg)] text-base text-center text-emerald-600 text-end text-justify text-left text-lg
text-right text-sm text-start text-white text-xl text-xs to-[#008080]/100 to-[#008080]/50
to-[#1e293b] to-[color:#445566] to-pink-500 to-pink-500/25 to-transparent top-1/2 top-4 top-[12px]
tracking-[0.2em] tracking-normal tracking-tight tracking-tighter tracking-wide tracking-wider
tracking-widest transform transform-gpu transform-none transition transition-all transition-colors
transition-none transition-opacity transition-shadow transition-transform translate-x-0.5
translate-x-4 translate-x-full translate-y-[12px] translate-y-px truncate underline uppercase
via-[rgb(15_23_42)] via-indigo-500 via-none via-purple-500 via-purple-500/50 via-slate-800/80 w-1
w-1/1 w-1/12 w-1/2 w-10 w-12 w-12/12 w-16 w-2 w-2/3 w-3 w-4 w-5 w-6 w-8 w-[230px]
w-[calc(100%-2rem)] w-auto w-fit w-full w-max w-min w-screen whitespace-break-spaces
whitespace-normal whitespace-nowrap whitespace-pre whitespace-pre-line whitespace-pre-wrap xl:flex
z-100000 z-40 z-[5] z-[999] z-auto
`

const twDriftInvalidTokens = `
border-l-4 border-x border-s-4 border-l-red-500 bogus-thing border-x-2 border-y-2 border-e-4
border-r-4-x divide-x flexx p-banana hover:bogus-thing bogus:flex sm: :flex dark:hover:
bg-[red;color:blue] bg-[url(x)] w-[100%} text-[1px]] grid-cols-[1fr bg-red-5000 bg-red- p-- -p m-[
rounded-[ aria-[x:flex xyz:p-4 flex-wrapp
`

func TestValidateTWClassTokenMatchesRuntimeParser(t *testing.T) {
	tests := []struct {
		name   string
		tokens string
		want   bool
	}{
		{name: "css_tw_accepts", tokens: twDriftValidTokens, want: true},
		{name: "css_tw_rejects", tokens: twDriftInvalidTokens, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			toks := strings.Fields(tc.tokens)
			if len(toks) < 25 {
				t.Fatalf("got %d corpus tokens, want a real corpus", len(toks))
			}
			var drift []string
			for _, tok := range toks {
				if _, _, got := validateTWClassToken(tok); got != tc.want {
					drift = append(drift, tok)
				}
			}
			if len(drift) > 0 {
				t.Errorf("got verdict != %v for %d token(s) (css/tw verdict is %v): %s", tc.want, len(drift), tc.want, strings.Join(drift, " "))
			}
		})
	}
}
