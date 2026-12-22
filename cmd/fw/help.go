package main

import (
	"fmt"
	"io"
	"strings"
)

// helpFlag documents one flag of a command. Default is the value used when
// the flag is omitted, or "" when the flag has none.
type helpFlag struct {
	Name    string
	Default string
	Desc    string
}

// commandHelp is the help text for one command. Every command dispatched in
// runWithIO has an entry; help_test.go fails when one is missing.
type commandHelp struct {
	Summary string
	Usage   string
	Flags   []helpFlag
	Example string
}

// helpFor returns the help for cmd, or false when cmd has none.
func helpFor(cmd string) (commandHelp, bool) {
	h, ok := commandHelps[cmd]
	return h, ok
}

// wantsHelp reports whether a command's own arguments ask for help.
func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--help" || a == "-h" {
			return true
		}
	}
	return false
}

// printCommandHelp writes the help for cmd to w.
func printCommandHelp(w io.Writer, cmd string, h commandHelp) {
	fmt.Fprintf(w, "fw %s — %s\n\nUsage:\n  %s\n", cmd, h.Summary, h.Usage)
	if len(h.Flags) > 0 {
		fmt.Fprintln(w, "\nFlags:")
		width := 0
		for _, f := range h.Flags {
			if len(f.Name) > width {
				width = len(f.Name)
			}
		}
		for _, f := range h.Flags {
			def := ""
			if f.Default != "" {
				def = " (default " + f.Default + ")"
			}
			fmt.Fprintf(w, "  %-*s  %s%s\n", width, f.Name, f.Desc, def)
		}
	}
	fmt.Fprintf(w, "\nExample:\n  %s\n", h.Example)
	fmt.Fprintln(w, "\nGlobal flags: --json, --config <path>. Run `fw help` for every command.")
}

// usageHint is appended to flag errors so a user is pointed at the flags.
func usageHint(cmd string) string {
	if strings.TrimSpace(cmd) == "" {
		return "run fw help for the commands"
	}
	return "run `fw " + cmd + " --help` for its flags"
}

var commandHelps = map[string]commandHelp{
	"new": {
		Summary: "Scaffold a new GoWebFrameWerks project",
		Usage:   "fw new <name> [--template default|local-first|crud|feed] [--table <name>] [--dir <dir>] [--name <name>] [--experimental] | fw new crud --table <name>",
		Flags: []helpFlag{
			{"-t, --template", "default", "project template: default, local-first, crud or feed"},
			{"--table", "items", "table name for the crud template"},
			{"--dir", "", "directory name for the project, used in place of <name>"},
			{"--name", "", "project name, used in place of <name> when --dir is not given"},
			{"--experimental", "false", "allow experimental templates"},
		},
		Example: "fw new shop --template=crud --table=products",
	},
	"add": {
		Summary: "Scaffold a proven pattern into an existing project",
		Usage:   "fw add <recipe> [name] [--dir <dir>] [--pkg <name>] [--force]   (recipe: filtered-view | synced-collection | crud-screen | dialog-form)",
		Flags: []helpFlag{
			{"--name", "", "name for the generated files; or give it as the second argument"},
			{"--dir", "", "directory to write into, relative to the project"},
			{"--pkg, --package", "", "Go package name for the generated files"},
			{"-f, --force", "false", "overwrite files that already exist"},
		},
		Example: "fw add crud-screen",
	},
	"build": {
		Summary: "Build the client Wasm bundle",
		Usage:   "fw build [--profile release|dev|tinygo] [flags]",
		Flags: []helpFlag{
			{"--profile", "release", "build profile: release, dev or tinygo"},
			{"--fast-no-dwarf", "false", "skip DWARF for faster dev builds"},
			{"--simd", "false", "build with SIMD enabled"},
			{"--experimental", "false", "enable experimental build options"},
			{"--islands", "false", "build only island roots"},
			{"--element", "", "custom element tag for islands"},
			{"--out", "dist", "output directory; the dev profile writes to .fw/dev"},
		},
		Example: "fw build --profile release",
	},
	"release": {
		Summary: "Build production Wasm and the static server binary",
		Usage:   "fw release [--docker] [--force] [--dual-simd] [--experimental] [--out <path>]",
		Flags: []helpFlag{
			{"--docker", "false", "build a Docker image as well"},
			{"--force", "false", "overwrite an existing release output"},
			{"--dual-simd", "false", "build both SIMD and non-SIMD bundles"},
			{"--experimental", "false", "enable experimental build options"},
			{"--out", "", "path to write the server binary to"},
		},
		Example: "fw release --docker",
	},
	"replay": {
		Summary: "Replay a recorded session as a generated test, or into a managed browser",
		Usage:   "fw replay run <file.fwreplay.json> [--testkit | --session <id>] [--app-factory <go expr>] [--import <path>]... [--stop-at <n>] [--stamp <out.fwreplay.json>] [--with-html]",
		Flags: []helpFlag{
			{"--testkit", "false", "run the recording as a generated testkit test (the default target)"},
			{"--session", "", "replay into the managed browser session with this ID"},
			{"--app-factory", "", "Go expression that builds the app for the testkit target"},
			{"--import", "", "extra Go import path for the testkit target; repeat for more"},
			{"--stop-at", "", "stop after this step number"},
			{"--stamp", "", "write the replay with its results to this file"},
			{"--with-html", "false", "include the page HTML in the stamped replay"},
		},
		Example: "fw replay run recordings/checkout.fwreplay.json --testkit",
	},
	"export": {
		Summary: "Export a static or CDN bundle",
		Usage:   "fw export --out <dir> --target <host> [--ppr] [--base <path>] [--api-origin <url>] [--precompressed-edge] [--allow-csr-fallback] | --out <dir> --target static --ssr",
		Flags: []helpFlag{
			{"--out", "", "output directory (required)"},
			{"--target", "", "hosting target (required)"},
			{"--ssr", "false", "with --target static, prerender the server-rendered pages"},
			{"--ppr", "false", "emit partial prerendering output"},
			{"--base", "", "URL path the export is served under, such as /repo/ (default the domain root)"},
			{"--api-origin", "", "origin of the API the exported app calls"},
			{"--precompressed-edge", "false", "emit precompressed .wasm.br for an edge host such as Cloudflare Pages Functions"},
			{"--allow-csr-fallback", "false", "allow export when features.ssrMode is not csr"},
		},
		Example: "fw export --out ./static --target cloudflare",
	},
	"deploy": {
		Summary: "Deploy to fly, cloudflare, github-pages, k8s or systemd",
		Usage:   "fw deploy --target <host> [--app <name>] [--branch <name>] [--out <dir>] [--allow-csr-fallback] [--dry-run]",
		Flags: []helpFlag{
			{"--target", "", "host: fly, cloudflare, github-pages, k8s or systemd (required)"},
			{"--app", "", "application name on the host"},
			{"--branch", "", "git branch to publish to, for github-pages"},
			{"--out", "", "output directory for the deploy bundle"},
			{"--allow-csr-fallback", "false", "allow deploy when features.ssrMode is not csr"},
			{"--dry-run", "false", "print the plan without changing anything"},
		},
		Example: "fw deploy --target fly --dry-run",
	},
	"generate": {
		Summary: "Write the forms, tables and tool examples fw.gen.json selects",
		Usage:   "fw generate [--force]",
		Flags: []helpFlag{
			{"--force", "false", "overwrite generated files that were edited by hand"},
		},
		Example: "fw generate",
	},
	"audit": {
		Summary: "Run the security scorecard audit",
		Usage:   "fw audit [--json]",
		Example: "fw audit --json",
	},
	"test": {
		Summary: "Run test lanes, a browser script, or a soak run",
		Usage:   "fw test [--lane unit,race,wasm,tinygo,hydration,browser,soak,perf] [--experimental] | --browser [--url <url>] [--script <file.mjs>] [--timeout <dur>] | --soak <dur> --url <url> [--seed <n>]",
		Flags: []helpFlag{
			{"--lane", "unit", "comma-separated lanes to run"},
			{"--experimental", "false", "include experimental lanes"},
			{"--browser", "false", "run a browser script"},
			{"--url", "", "app URL for browser and soak runs"},
			{"--script", "", "browser script (.mjs) to run"},
			{"--timeout", "60s", "browser run timeout"},
			{"--soak", "", "soak duration, for example 5m"},
			{"--seed", "1", "soak random seed"},
		},
		Example: "fw test --lane unit,race",
	},
	"soak": {
		Summary: "Run a headless Chromium randomized UI soak test",
		Usage:   "fw soak --url <url> [--duration 30s] [--actions 0] [--seed 1] [--interval-ms 25]",
		Flags: []helpFlag{
			{"--url", "", "app URL to exercise (required)"},
			{"--duration", "30s", "how long to run"},
			{"--actions", "0", "stop after this many actions; 0 means no limit"},
			{"--seed", "1", "random seed"},
			{"--interval-ms", "25", "delay between actions in milliseconds"},
		},
		Example: "fw soak --url http://127.0.0.1:3000 --duration 2m",
	},
	"vet": {
		Summary: "Run GoWebFrameWerks static AST checks",
		Usage:   "fw vet [dir | ./...] [--perf]",
		Flags: []helpFlag{
			{"--perf", "false", "also run the scaling-trap audit"},
		},
		Example: "fw vet ./...",
	},
	"fix": {
		Summary: "Run automated AST codemods",
		Usage:   "fw fix [--dry-run | --write] [dir]",
		Flags: []helpFlag{
			{"--dry-run", "true", "print the changes without writing"},
			{"--write", "false", "apply the changes"},
		},
		Example: "fw fix --write",
	},
	"workbench": {
		Summary: "Start the isolated component story workbench",
		Usage:   "fw workbench [--addr <addr>] | --list",
		Flags: []helpFlag{
			{"--addr", "127.0.0.1:3030", "address to serve the workbench on"},
			{"--list", "false", "list the stories and exit"},
		},
		Example: "fw workbench --addr :3030",
	},
	"doclint": {
		Summary: "Run the five-pillar documentation linter",
		Usage:   "fw doclint [paths...]",
		Example: "fw doclint docs/",
	},
	"size": {
		Summary: "Analyze Wasm size, heavy imports and per-route budgets",
		Usage:   "fw size [--wasm <path>] [--page <dist dir|html file|url>] [--routes-dir <dir>] [--route-budget <route>=<bytes>]...",
		Flags: []helpFlag{
			{"--wasm", "", "Wasm file to analyze"},
			{"--page", "", "page whose CSS is measured: a dist directory, an HTML file or a URL"},
			{"--routes-dir", "", "directory of the lazy-split route Wasm files"},
			{"--route-budget", "", "per-route size budget, repeatable"},
		},
		Example: "fw size --wasm dist/app.wasm --route-budget /=300000",
	},
	"symbolicate": {
		Summary: "Symbolicate a Wasm stack trace",
		Usage:   "fw symbolicate --wasm <path> --stack <trace|file>",
		Flags: []helpFlag{
			{"--wasm", "", "Wasm file with the name section (default: the project's dist output)"},
			{"--sym", "", "alias of --wasm"},
			{"--stack", "", "stack trace text or a file containing it; read from stdin when omitted"},
		},
		Example: "fw symbolicate --wasm dist/app.wasm --stack crash.txt",
	},
	"buildreport": {
		Summary: "Analyze compiler action graph timings",
		Usage:   "fw buildreport",
		Example: "fw buildreport",
	},
	"reprobuild": {
		Summary: "Verify reproducible SHA-256 Wasm builds",
		Usage:   "fw reprobuild",
		Example: "fw reprobuild",
	},
	"doctor": {
		Summary: "Verify toolchain dependencies",
		Usage:   "fw doctor [--fix]",
		Flags: []helpFlag{
			{"--fix", "false", "repair what can be repaired automatically"},
		},
		Example: "fw doctor --fix",
	},
	"import": {
		Summary: "Convert static HTML5 or JSX into Go h.* and css.Style",
		Usage:   "fw import <file.html|file.jsx>",
		Example: "fw import landing.html",
	},
	"extract-i18n": {
		Summary: "Extract i18n translation keys",
		Usage:   "fw extract-i18n [--format xliff|json] [--out <path>] [--locale en]",
		Flags: []helpFlag{
			{"--format", "xliff", "output format: xliff or json"},
			{"--out", "", "output file path"},
			{"--locale", "en", "source locale"},
		},
		Example: "fw extract-i18n --format xliff --out messages.xlf",
	},
	"gen-routes": {
		Summary: "Generate compile-time type-checked route constructors",
		Usage:   "fw gen-routes [--out routes_gen.go] [--package routes]",
		Flags: []helpFlag{
			{"--out", "routes_gen.go", "file to write, relative to the project"},
			{"--package", "routes", "Go package name for the output"},
		},
		Example: "fw gen-routes --out internal/routes/routes_gen.go --package routes",
	},
	"update": {
		Summary: "Upgrade go.mod to a version and run AST migrations",
		Usage:   "fw update [--to <version>] [--dry-run] [--tags <tag,...>]",
		Flags: []helpFlag{
			{"--to", "the version this fw pins", "framework version to upgrade to"},
			{"--dry-run", "false", "show the migrations without applying them"},
			{"--tags", "", "build tags the project builds with, such as fwexp; comma or space separated"},
		},
		Example: "fw update --to v1.19.0 --dry-run",
	},
	"version": {
		Summary: "Print the fw CLI version and the framework version the project requires",
		Usage:   "fw version   (also fw --version)",
		Example: "fw version --json",
	},
	"check": {
		Summary: "Run the aggregate CI gate",
		Usage:   "fw check [--experimental] [--wasm <file>] [--wire <file>]",
		Flags: []helpFlag{
			{"--experimental", "false", "include experimental checks"},
			{"--wasm", "", "Wasm file to measure in the size check"},
			{"--wire", "", "Wire settings file to validate"},
		},
		Example: "fw check --wire wire.json",
	},
	"serve": {
		Summary: "Validate Wire settings and start an app",
		Usage:   "fw serve --wire <file> --app <absolute executable>",
		Flags: []helpFlag{
			{"--wire", "", "Wire settings file (required)"},
			{"--app", "", "absolute path to the app executable (required)"},
		},
		Example: "fw serve --wire wire.json --app /srv/app/bin/app",
	},
	"status": {
		Summary: "Read protected Wire status",
		Usage:   "fw status --url <https-url> --app <application-id>",
		Flags: []helpFlag{
			{"--url", "", "HTTPS URL of the Wire endpoint (required)"},
			{"--app", "", "application identifier (required)"},
		},
		Example: "fw status --url https://wire.example.com --app shop",
	},
	"migrate": {
		Summary: "Plan or apply a reviewed Wire SQL history",
		Usage:   "fw migrate plan|apply <file>",
		Example: "fw migrate plan history.sql",
	},
	"dev": {
		Summary: "Start the in-process dev server",
		Usage:   "fw dev [--prod-parity] [--preview <addr>] [--browser]",
		Flags: []helpFlag{
			{"--prod-parity", "false", "build and serve like production"},
			{"--preview", "", "LAN address for an opt-in preview of app pages, for example 0.0.0.0:3001"},
			{"--browser", "false", "open one managed headless browser on the app"},
		},
		Example: "fw dev --browser",
	},
	"browser": {
		Summary: "Open, close or list the dev server's managed headless browsers",
		Usage:   "fw browser open [--url <path>] [--viewport <W>x<H>] [--locale <tag>] [--color-scheme light|dark] [--reduced-motion] [--timeout <dur>] | fw browser close <sessionId> | fw browser list",
		Flags: []helpFlag{
			{"--url", "/", "path to open, or an absolute URL on the dev server origin"},
			{"--viewport", "", "viewport size, for example 390x844"},
			{"--locale", "", "locale for the page, such as en-US"},
			{"--color-scheme", "", "light or dark"},
			{"--reduced-motion", "false", "emulate prefers-reduced-motion"},
			{"--timeout", "30s", "time to wait for the page to connect to the agent hub"},
		},
		Example: "fw browser open --url /shop --viewport 390x844",
	},
	"debug": {
		Summary: "Step through a Go test or a .fwreplay.json recording in Delve",
		Usage:   "fw debug test <pkg> [-run <re>] [--break <file:line>] [--vscode] [--dry-run] | fw debug replay <file> --app-factory <expr> [--import <path>] [--pkg <dir>] [--break <file:line>] [--vscode] [--dry-run]",
		Flags: []helpFlag{
			{"-run, --run", "", "test name pattern, passed to go test -run"},
			{"--break", "", "file:line breakpoint, with an optional \" if <cond>\" tail"},
			{"--vscode", "false", "print a VS Code launch configuration"},
			{"--dry-run", "false", "print the Delve command without running it"},
			{"--app-factory", "", "expression that builds the app (replay only)"},
			{"--import", "", "extra Go import path for the app expression (replay only); repeat for more"},
			{"--pkg", "", "existing package directory to put the generated replay test in (replay only)"},
		},
		Example: "fw debug test ./app -run TestHome --break app/home.go:42",
	},
	"mcp": {
		Summary: "Start the stdio MCP server",
		Usage:   "fw mcp",
		Example: "fw mcp",
	},
	"help": {
		Summary: "Print the command list, or one command's help",
		Usage:   "fw help [command]",
		Example: "fw help dev",
	},
}
