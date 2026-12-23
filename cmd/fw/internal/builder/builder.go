// Package builder implements dual-profile Wasm compilation, 2-pass wasm-opt
// optimization with post-opt symbolication, Brotli/Gzip precompression,
// content-hashed CSP-safe loader/manifest emission, and production release.
package builder

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/andybalholm/brotli"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// Profile selects the Wasm build configuration.
type Profile string

const (
	ProfileRelease Profile = "release"
	ProfileDev     Profile = "dev"
	ProfileTinyGo  Profile = "tinygo"
)

// BuildOptions configures a Wasm build invocation.
type BuildOptions struct {
	ProjectDir   string
	Config       config.Config
	Profile      Profile
	FastNoDwarf  bool
	SIMD         bool
	DualSIMD     bool
	Experimental bool
	OutDir       string
}

// BuildResult summarizes the emitted Wasm bundle and diagnostics.
type BuildResult struct {
	BuildHash         string            `json:"buildHash"`
	Profile           Profile           `json:"profile"`
	OutDir            string            `json:"outDir"`
	WasmFile          string            `json:"wasmFile"`
	WasmSIMD          string            `json:"wasmSimd,omitempty"`
	WasmSIMDIntegrity string            `json:"wasmSimdIntegrity,omitempty"`
	WasmExec          string            `json:"wasmExec"`
	Loader            string            `json:"loader"`
	SymMap            string            `json:"symMap,omitempty"`
	Experimental      bool              `json:"experimental,omitempty"`
	RawBytes          int64             `json:"rawBytes"`
	BrotliBytes       int64             `json:"brotliBytes,omitempty"`
	GzipBytes         int64             `json:"gzipBytes,omitempty"`
	SIMDRawBytes      int64             `json:"simdRawBytes,omitempty"`
	SIMDBrotliBytes   int64             `json:"simdBrotliBytes,omitempty"`
	SIMDGzipBytes     int64             `json:"simdGzipBytes,omitempty"`
	Warnings          []string          `json:"warnings,omitempty"`
	Notes             []string          `json:"notes,omitempty"`
	Diagnostics       []diag.Diagnostic `json:"diagnostics,omitempty"`
}

// ReleaseOptions configures `fw release`.
type ReleaseOptions struct {
	ProjectDir   string
	Config       config.Config
	Docker       bool
	Force        bool
	DualSIMD     bool
	Experimental bool
	BinaryOut    string
}

// largeWasmWarningBytes is the release warning limit when fw.json sets no
// budgets.maxWasmRawBytes. With a budget, the warning uses the budget, so
// `fw release` and `fw size` never disagree about the same binary.
const largeWasmWarningBytes int64 = 6 << 20 // 6 MiB

func wasmWarnLimit(budget int64) int64 {
	if budget > 0 {
		return budget
	}
	return largeWasmWarningBytes
}

// ReleaseResult summarizes a production release build.
type ReleaseResult struct {
	Wasm       BuildResult `json:"wasm"`
	ServerBin  string      `json:"serverBin"`
	Dockerfile string      `json:"dockerfile,omitempty"`
}

// BuildWasm compiles the client Wasm binary, optionally optimizes via 2-pass
// wasm-opt -Oz, precompresses assets, and emits fw-manifest.json.
func BuildWasm(ctx context.Context, opts BuildOptions) (BuildResult, error) {
	if opts.Profile == "" {
		if opts.Config.Build.Compiler == "tinygo" {
			opts.Profile = ProfileTinyGo
		} else {
			opts.Profile = ProfileRelease
		}
	}
	if err := config.ValidateBuildFlags(opts.Config.Build.Flags); err != nil {
		return BuildResult{}, err
	}
	clientPkg := opts.Config.App.ClientPkg
	if clientPkg == "" {
		clientPkg = "./cmd/client"
	}
	if err := config.ValidatePackagePath(clientPkg); err != nil {
		return BuildResult{}, fmt.Errorf("invalid clientPkg: %w", err)
	}

	outDir := opts.OutDir
	if outDir == "" {
		outDir = opts.Config.App.OutDir
		if opts.ProjectDir != "" {
			if err := config.ValidateRelativeDir("app.outDir", outDir); err != nil {
				return BuildResult{}, err
			}
			confined, err := resolveInsideProject(opts.ProjectDir, outDir)
			if err != nil {
				return BuildResult{}, err
			}
			outDir = confined
		}
	}
	if !filepath.IsAbs(outDir) && opts.ProjectDir != "" {
		outDir = filepath.Join(opts.ProjectDir, outDir)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return BuildResult{}, fmt.Errorf("create outDir: %w", err)
	}

	var res BuildResult
	res.Profile = opts.Profile
	res.OutDir = outDir
	res.Experimental = opts.Experimental || opts.Config.Build.Experimental

	rawWasmPath := filepath.Join(outDir, "app.raw.wasm")
	defer func() { _ = os.Remove(rawWasmPath) }()

	dualSIMD := opts.DualSIMD || opts.Config.Build.DualSIMD
	primaryOpts := opts
	if dualSIMD {
		primaryOpts.SIMD = false
		primaryOpts.Config.Build.SIMD = false
	}

	// Compile raw scalar (or single-variant) Wasm.
	diags, warns, err := compileClientWasm(ctx, primaryOpts, rawWasmPath)
	res.Diagnostics = append(res.Diagnostics, diags...)
	res.Warnings = append(res.Warnings, warns...)
	if err != nil {
		return res, err
	}

	// Optional 2-pass wasm-opt -Oz pipeline.
	simdEnabled := primaryOpts.SIMD || primaryOpts.Config.Build.SIMD
	opt, err := runWasmOptPipeline(ctx, opts.Config.Build.WasmOpt, simdEnabled, rawWasmPath, outDir)
	res.Warnings = append(res.Warnings, opt.Warnings...)
	res.Notes = append(res.Notes, opt.Notes...)
	if err != nil {
		return res, err
	}
	finalWasmBytes, symJSONBytes := opt.Bytes, opt.Sym

	sum := sha256.Sum256(finalWasmBytes)
	buildHash := hex.EncodeToString(sum[:])[:12]
	res.BuildHash = buildHash
	res.RawBytes = int64(len(finalWasmBytes))

	if limit := wasmWarnLimit(opts.Config.Budgets.MaxWasmRawBytes); opts.Profile == ProfileRelease && res.RawBytes > limit {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"production Wasm binary is %.2f MiB raw (> %.2f MiB, the budgets.maxWasmRawBytes that fw size enforces); consider splitting secondary routes with router.LazyBinary + router.PrefetchBinary and enabling --dual-simd",
			float64(res.RawBytes)/(1024*1024), float64(limit)/(1024*1024),
		))
	}

	wasmName := fmt.Sprintf("app.%s.wasm", buildHash)
	wasmPath := filepath.Join(outDir, wasmName)
	if err := os.WriteFile(wasmPath, finalWasmBytes, 0o644); err != nil {
		return res, fmt.Errorf("write %s: %w", wasmName, err)
	}
	res.WasmFile = wasmName

	if len(symJSONBytes) > 0 {
		symName := fmt.Sprintf("app.%s.sym.json", buildHash)
		if err := os.WriteFile(filepath.Join(outDir, symName), symJSONBytes, 0o644); err != nil {
			return res, fmt.Errorf("write %s: %w", symName, err)
		}
		res.SymMap = symName
	}

	var (
		simdName      string
		simdWasmBytes []byte
		simdSRI       string
	)
	if dualSIMD {
		rawSIMDPath := filepath.Join(outDir, "app.simd.raw.wasm")
		defer func() { _ = os.Remove(rawSIMDPath) }()

		simdOpts := opts
		simdOpts.SIMD = true
		simdOpts.Config.Build.SIMD = true
		simdDiags, simdWarns, err := compileClientWasm(ctx, simdOpts, rawSIMDPath)
		res.Diagnostics = append(res.Diagnostics, simdDiags...)
		res.Warnings = append(res.Warnings, simdWarns...)
		if err != nil {
			return res, err
		}

		simdOpt, err := runWasmOptPipeline(ctx, opts.Config.Build.WasmOpt, true, rawSIMDPath, outDir)
		res.Warnings = append(res.Warnings, simdOpt.Warnings...)
		res.Notes = append(res.Notes, simdOpt.Notes...)
		if err != nil {
			return res, err
		}

		simdWasmBytes = simdOpt.Bytes
		simdName = fmt.Sprintf("app.%s.simd.wasm", buildHash)
		simdPath := filepath.Join(outDir, simdName)
		if err := os.WriteFile(simdPath, simdWasmBytes, 0o644); err != nil {
			return res, fmt.Errorf("write %s: %w", simdName, err)
		}
		simdSRI = sriSHA384(simdWasmBytes)
		res.WasmSIMD = simdName
		res.WasmSIMDIntegrity = simdSRI
		res.SIMDRawBytes = int64(len(simdWasmBytes))
	}

	// Copy toolchain-matched wasm_exec.js.
	wasmExecBytes, err := readWasmExecJS(ctx, opts.Profile)
	if err != nil {
		return res, err
	}
	// Dev builds keep both scripts readable; every other profile ships them
	// minified, and the SRI digests below cover the minified bytes.
	if opts.Profile != ProfileDev {
		if wasmExecBytes, err = minifyScript("wasm_exec.js", wasmExecBytes); err != nil {
			return res, err
		}
	}
	weSum := sha256.Sum256(wasmExecBytes)
	wasmExecName := fmt.Sprintf("wasm_exec.%s.js", hex.EncodeToString(weSum[:])[:12])
	if err := os.WriteFile(filepath.Join(outDir, wasmExecName), wasmExecBytes, 0o644); err != nil {
		return res, fmt.Errorf("write %s: %w", wasmExecName, err)
	}
	res.WasmExec = wasmExecName

	// Generate static strict-CSP loader.<hash>.js.
	loaderBytes := []byte(LoaderJS())
	if opts.Profile != ProfileDev {
		if loaderBytes, err = minifyScript("loader.js", loaderBytes); err != nil {
			return res, err
		}
	}
	ldSum := sha256.Sum256(loaderBytes)
	loaderName := fmt.Sprintf("loader.%s.js", hex.EncodeToString(ldSum[:])[:12])
	if err := os.WriteFile(filepath.Join(outDir, loaderName), loaderBytes, 0o644); err != nil {
		return res, fmt.Errorf("write %s: %w", loaderName, err)
	}
	res.Loader = loaderName

	// Precompress .wasm and .js assets.
	if opts.Profile != ProfileDev {
		targets := []string{wasmName, wasmExecName, loaderName}
		if simdName != "" {
			targets = append(targets, simdName)
		}
		for _, target := range targets {
			p := filepath.Join(outDir, target)
			compInfo, cWarns, err := PrecompressFile(ctx, p, opts.Config.Build.Compress)
			res.Warnings = append(res.Warnings, cWarns...)
			if err != nil {
				return res, err
			}
			if target == wasmName {
				res.BrotliBytes = compInfo.BrotliBytes
				res.GzipBytes = compInfo.GzipBytes
			} else if target == simdName {
				res.SIMDBrotliBytes = compInfo.BrotliBytes
				res.SIMDGzipBytes = compInfo.GzipBytes
			}
		}
	}

	// Picture variants for the images section of fw.json (#194). Nothing runs
	// when the section is absent.
	if opts.Config.Images != nil {
		imgRes, err := runImagesBuild(ctx, opts)
		res.Warnings = append(res.Warnings, imgRes.Warnings...)
		if err != nil {
			var ie *ImageBuildError
			if errors.As(err, &ie) {
				res.Diagnostics = append(res.Diagnostics, ie.diagnostic())
			}
			return res, err
		}
		res.Notes = append(res.Notes, fmt.Sprintf("images: %d pictures, %d variants (%d from cache) in %s", imgRes.Pictures, imgRes.Variants, imgRes.CacheHits, ImagesManifestFile))
	}

	// Emit fw-manifest.json with SHA-384 SRI hashes.
	sriMap := map[string]string{
		wasmName:     sriSHA384(finalWasmBytes),
		wasmExecName: sriSHA384(wasmExecBytes),
		loaderName:   sriSHA384(loaderBytes),
	}
	if simdName != "" {
		sriMap[simdName] = simdSRI
	}
	previous := readPreviousManifest(outDir)
	manifest := config.Manifest{
		SchemaVersion: config.SchemaVersionV1,
		BuildHash:     buildHash,
		Profile:       string(opts.Profile),
		Features:      opts.Config.Features,
		Security:      opts.Config.Security,
		Assets: config.ManifestAssets{
			Wasm:              wasmName,
			WasmSIMD:          simdName,
			WasmSIMDIntegrity: simdSRI,
			WasmExec:          wasmExecName,
			Loader:            loaderName,
			SymMap:            res.SymMap,
		},
		SRI: sriMap,
		Sizes: map[string]int64{
			wasmName: int64(len(finalWasmBytes)),
		},
	}
	if simdName != "" {
		manifest.Sizes[simdName] = int64(len(simdWasmBytes))
	}
	if err := config.EmitManifest(outDir, manifest); err != nil {
		return res, err
	}
	if err := pruneStaleBuilds(outDir, manifest, previous); err != nil {
		return res, err
	}
	return res, nil
}

func compileClientWasm(ctx context.Context, opts BuildOptions, outWasm string) ([]diag.Diagnostic, []string, error) {
	clientPkg := opts.Config.App.ClientPkg
	if clientPkg == "" {
		clientPkg = "./cmd/client"
	}

	if opts.Profile == ProfileTinyGo {
		return compileTinyGoWasm(ctx, opts, clientPkg, outWasm)
	}

	args := clientWasmBuildArgs(opts, outWasm, clientPkg)

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = opts.ProjectDir
	cmd.Env = wasmBuildEnv(os.Environ(), opts)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	combined := append(stdout.Bytes(), stderr.Bytes()...)
	diags := diag.ParseGoBuildJSON(combined, opts.ProjectDir)
	if err != nil {
		// An error outside the source, such as a missing TMPDIR or a full disk,
		// names no file and line. Pass on what the go command said.
		if text := diag.GoBuildText(combined); len(diags) == 0 && text != "" {
			diags = append(diags, diag.Diagnostic{
				Code:     "FW-BUILD-TYPE",
				Severity: "error",
				Message:  text,
			})
		}
		return diags, nil, fmt.Errorf("go build wasm failed: %w", err)
	}
	return diags, nil, nil
}

func clientWasmBuildArgs(opts BuildOptions, outWasm, clientPkg string) []string {
	expEnabled := opts.Experimental || opts.Config.Build.Experimental
	var baseTags []string
	args := []string{"build", "-json"}
	if opts.Profile == ProfileRelease {
		args = append(args, "-trimpath", "-buildvcs=false")
		baseTags = []string{"production"}
	} else {
		baseTags = []string{"fwdev"}
	}
	otherFlags, extraTags := splitTagsFlags(opts.Config.Build.Flags)
	allTags := mergeBuildTags(baseTags, expEnabled, extraTags...)
	if len(allTags) > 0 {
		args = append(args, "-tags="+strings.Join(allTags, ","))
	}
	if opts.Profile == ProfileRelease {
		args = append(args, "-ldflags=-s -w")
	} else if opts.FastNoDwarf {
		// -w turns off linker DWARF output. Go writes no DWARF for js/wasm, so on
		// Go 1.27 this leaves the module's custom sections (name included) as they
		// are; the flag is kept for its name and for future toolchains.
		args = append(args, "-ldflags=-w")
	}
	args = append(args, otherFlags...)
	args = append(args, "-o", outWasm, clientPkg)
	return args
}

func serverReleaseBuildArgs(opts ReleaseOptions, binOut, serverPkg string) []string {
	expEnabled := opts.Experimental || opts.Config.Build.Experimental
	otherFlags, extraTags := splitTagsFlags(opts.Config.Build.Flags)
	allTags := mergeBuildTags([]string{"production"}, expEnabled, extraTags...)
	args := []string{
		"build",
		"-trimpath",
		"-buildvcs=false",
		"-tags=" + strings.Join(allTags, ","),
		"-ldflags=-s -w",
	}
	args = append(args, otherFlags...)
	args = append(args, "-o", binOut, serverPkg)
	return args
}

func splitTagsFlags(flags []string) (other []string, tags []string) {
	for _, f := range flags {
		if strings.HasPrefix(f, "-tags=") {
			raw := strings.TrimPrefix(f, "-tags=")
			for _, tok := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
				if tok != "" {
					tags = append(tags, tok)
				}
			}
			continue
		}
		other = append(other, f)
	}
	return other, tags
}

func mergeBuildTags(base []string, experimental bool, extra ...string) []string {
	var out []string
	seen := make(map[string]bool)
	add := func(tag string) {
		tag = strings.TrimSpace(tag)
		if tag == "" || seen[tag] {
			return
		}
		seen[tag] = true
		out = append(out, tag)
	}
	for _, t := range base {
		add(t)
	}
	if experimental {
		add("fwexp")
	}
	for _, t := range extra {
		add(t)
	}
	return out
}

func wasmBuildEnv(baseEnv []string, opts BuildOptions) []string {
	var existingExp string
	env := make([]string, 0, len(baseEnv)+3)
	for _, entry := range baseEnv {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch strings.ToUpper(k) {
		case "GOOS", "GOARCH":
			continue
		case "GOEXPERIMENT":
			existingExp = v
			continue
		default:
			env = append(env, entry)
		}
	}
	env = append(env, "GOOS=js", "GOARCH=wasm")

	var addExp []string
	if opts.Profile == ProfileRelease {
		addExp = append(addExp, "nojsonv2")
	}
	if opts.SIMD || opts.Config.Build.SIMD {
		addExp = append(addExp, "simd")
	}
	if merged := mergeGoExperiment(existingExp, addExp...); merged != "" {
		env = append(env, "GOEXPERIMENT="+merged)
	}
	return env
}

func mergeGoExperiment(existing string, add ...string) string {
	var out []string
	seen := make(map[string]bool)
	appendTok := func(tok string) {
		tok = strings.TrimSpace(tok)
		if tok == "" || seen[tok] {
			return
		}
		seen[tok] = true
		out = append(out, tok)
	}
	for _, tok := range strings.Split(existing, ",") {
		appendTok(tok)
	}
	for _, tok := range add {
		appendTok(tok)
	}
	return strings.Join(out, ",")
}

func compileTinyGoWasm(ctx context.Context, opts BuildOptions, clientPkg, outWasm string) ([]diag.Diagnostic, []string, error) {
	var warns []string
	tg := opts.Config.Build.TinyGo
	sched := tg.Scheduler
	if sched == "" {
		sched = "asyncify"
	}
	optLevel := tg.Opt
	if optLevel == "" {
		optLevel = "z"
	}
	panicMode := tg.Panic
	if panicMode == "" {
		panicMode = "print"
	}

	if sched == "none" {
		if err := ValidateTinyGoSchedulerNone(ctx, opts.ProjectDir, clientPkg); err != nil {
			d := diag.Diagnostic{
				Code:     "FW-BUILD-TINYGO-SCHEDULER",
				Severity: "error",
				Message:  err.Error(),
				Hint:     "Use build.tinygo.scheduler=\"asyncify\" or remove async/goroutine/RPC/parallel imports.",
				Docs:     "docs/error-codes.md#fw-build-tinygo-scheduler",
			}
			return []diag.Diagnostic{d}, warns, err
		}
	}
	if panicMode == "trap" {
		warns = append(warns, "tinygo -panic=trap prevents h.ErrorBoundary recovery on panics")
	}

	otherFlags, extraTags := splitTagsFlags(opts.Config.Build.Flags)
	allTags := mergeBuildTags([]string{"production"}, opts.Experimental || opts.Config.Build.Experimental, extraTags...)
	args := []string{
		"build",
		"-target=wasm",
		"-opt=" + optLevel,
		"-scheduler=" + sched,
		"-panic=" + panicMode,
		"-no-debug",
		"-tags=" + strings.Join(allTags, ","),
	}
	args = append(args, otherFlags...)
	args = append(args, "-o", outWasm, clientPkg)
	cmd := exec.CommandContext(ctx, "tinygo", args...)
	cmd.Dir = opts.ProjectDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		d := diag.Diagnostic{
			Code:     "FW-BUILD-TYPE",
			Severity: "error",
			Message:  strings.TrimSpace(string(out)),
		}
		return []diag.Diagnostic{d}, warns, fmt.Errorf("tinygo build failed: %w", err)
	}
	return nil, warns, nil
}

// ValidateTinyGoSchedulerNone checks whether clientPkg imports async packages
// (rpc, parallel, net/http) that are incompatible with TinyGo -scheduler=none.
func ValidateTinyGoSchedulerNone(ctx context.Context, projectDir, clientPkg string) error {
	if err := config.ValidatePackagePath(clientPkg); err != nil {
		return fmt.Errorf("FW-BUILD-TINYGO-SCHEDULER: invalid clientPkg: %w", err)
	}
	cmd := exec.CommandContext(ctx, "go", "list", "-deps", clientPkg)
	cmd.Dir = projectDir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("FW-BUILD-TINYGO-SCHEDULER: unable to inspect deps for %s: %w", clientPkg, err)
	}
	bannedForNoSched := []string{
		"github.com/monstercameron/GoWebFrameWerks/rpc",
		"github.com/monstercameron/GoWebFrameWerks/parallel",
		"net/http",
	}
	deps := string(out)
	for _, b := range bannedForNoSched {
		if strings.Contains(deps, b) {
			return fmt.Errorf("FW-BUILD-TINYGO-SCHEDULER: -scheduler=none is incompatible with async package %q", b)
		}
	}
	return nil
}

// runWasmOptPipeline returns the Wasm to ship for rawWasmPath. With wasm-opt it
// runs the -Oz pipeline and keeps the output only when it compresses smaller
// than the raw module (see chooseWasm). Without wasm-opt, or with mode "off",
// it ships the raw module.
func runWasmOptPipeline(ctx context.Context, mode string, simdEnabled bool, rawWasmPath, outDir string) (wasmOptResult, error) {
	if mode == "off" {
		b, err := os.ReadFile(rawWasmPath)
		return wasmOptResult{Bytes: b}, err
	}
	wasmOptBin, err := exec.LookPath("wasm-opt")
	if err != nil {
		if mode == "on" {
			return wasmOptResult{}, errors.New("build.wasmOpt=\"on\" but wasm-opt was not found in PATH")
		}
		b, readErr := os.ReadFile(rawWasmPath)
		return wasmOptResult{
			Bytes:    b,
			Warnings: []string{"wasm-opt not found in PATH; the Wasm is shipped without the optional Binaryen -Oz pass. The pass can shrink the raw module, but it does not always shrink the brotli download, so nothing is lost by skipping it"},
		}, readErr
	}

	optDebugPath := filepath.Join(outDir, "app.opt.debug.wasm")
	symPath := filepath.Join(outDir, "app.opt.sym")
	symJSONPath := filepath.Join(outDir, "app.opt.sym.json")
	optFinalPath := filepath.Join(outDir, "app.opt.final.wasm")
	defer func() {
		_ = os.Remove(optDebugPath)
		_ = os.Remove(symPath)
		_ = os.Remove(symJSONPath)
		_ = os.Remove(optFinalPath)
	}()

	pass1Args, pass2Args := wasmOptArgs(simdEnabled, symPath, rawWasmPath, optDebugPath, optFinalPath)

	// Pass 1: Optimize + emit exact post-opt symbolmap.
	pass1 := exec.CommandContext(ctx, wasmOptBin, pass1Args...)
	if out, err := pass1.CombinedOutput(); err != nil {
		return wasmOptResult{}, fmt.Errorf("wasm-opt pass 1 failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if err := diag.BuildSymbolMapJSON(symPath, symJSONPath); err != nil {
		return wasmOptResult{}, err
	}
	symJSONBytes, err := os.ReadFile(symJSONPath)
	if err != nil {
		return wasmOptResult{}, err
	}

	// Pass 2: Strip debug/producers only (preserves function indices).
	pass2 := exec.CommandContext(ctx, wasmOptBin, pass2Args...)
	if out, err := pass2.CombinedOutput(); err != nil {
		return wasmOptResult{}, fmt.Errorf("wasm-opt pass 2 failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	optimized, err := os.ReadFile(optFinalPath)
	if err != nil {
		return wasmOptResult{}, err
	}
	raw, err := os.ReadFile(rawWasmPath)
	if err != nil {
		return wasmOptResult{}, err
	}
	return chooseWasm(raw, optimized, symJSONBytes)
}

func wasmOptArgs(simdEnabled bool, symPath, rawWasmPath, optDebugPath, optFinalPath string) (pass1Args, pass2Args []string) {
	featureFlags := []string{
		"--enable-bulk-memory",
		"--enable-sign-ext",
		"--enable-mutable-globals",
		"--enable-nontrapping-float-to-int",
	}
	if simdEnabled {
		featureFlags = append(featureFlags, "--enable-simd")
	}

	pass1Args = make([]string, 0, 1+len(featureFlags)+6)
	pass1Args = append(pass1Args, "-Oz")
	pass1Args = append(pass1Args, featureFlags...)
	pass1Args = append(pass1Args,
		"--vacuum",
		"--dce",
		"-g",
		"--symbolmap="+symPath,
		"-o", optDebugPath,
		rawWasmPath,
	)

	pass2Args = make([]string, 0, len(featureFlags)+5)
	pass2Args = append(pass2Args, featureFlags...)
	pass2Args = append(pass2Args,
		"--strip-debug",
		"--strip-producers",
		"-o", optFinalPath,
		optDebugPath,
	)
	return pass1Args, pass2Args
}

// CompressionStats records compressed artifact sizes.
type CompressionStats struct {
	BrotliBytes int64
	GzipBytes   int64
	ZstdBytes   int64
}

// PrecompressFile writes .br (Brotli q11), .gz (Gzip L9), and optional .zst sidecars.
func PrecompressFile(ctx context.Context, path string, algos []string) (CompressionStats, []string, error) {
	var stats CompressionStats
	var warns []string
	raw, err := os.ReadFile(path)
	if err != nil {
		return stats, warns, fmt.Errorf("read %q for precompression: %w", path, err)
	}
	for _, algo := range algos {
		switch algo {
		case "gz":
			var buf bytes.Buffer
			gw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
			if err != nil {
				return stats, warns, err
			}
			if _, err := gw.Write(raw); err != nil {
				_ = gw.Close()
				return stats, warns, err
			}
			if err := gw.Close(); err != nil {
				return stats, warns, err
			}
			if err := os.WriteFile(path+".gz", buf.Bytes(), 0o644); err != nil {
				return stats, warns, err
			}
			stats.GzipBytes = int64(buf.Len())
		case "br":
			var buf bytes.Buffer
			bw := brotli.NewWriterLevel(&buf, brotliLevel)
			if _, err := bw.Write(raw); err != nil {
				_ = bw.Close()
				return stats, warns, err
			}
			if err := bw.Close(); err != nil {
				return stats, warns, err
			}
			if err := os.WriteFile(path+".br", buf.Bytes(), 0o644); err != nil {
				return stats, warns, err
			}
			stats.BrotliBytes = int64(buf.Len())
		case "zst":
			zstdBin, err := exec.LookPath("zstd")
			if err != nil {
				warns = append(warns, "zstd binary not found in PATH; skipping .zst precompression")
				continue
			}
			outPath := path + ".zst"
			cmd := exec.CommandContext(ctx, zstdBin, "-19", "-q", "-f", "-o", outPath, path)
			if out, err := cmd.CombinedOutput(); err != nil {
				return stats, warns, fmt.Errorf("zstd compression failed: %w: %s", err, strings.TrimSpace(string(out)))
			}
			if fi, err := os.Stat(outPath); err == nil {
				stats.ZstdBytes = fi.Size()
			}
		default:
			warns = append(warns, fmt.Sprintf("unknown compression algorithm %q skipped", algo))
		}
	}
	return stats, warns, nil
}

func readWasmExecJS(ctx context.Context, profile Profile) ([]byte, error) {
	if profile == ProfileTinyGo {
		out, err := exec.CommandContext(ctx, "tinygo", "env", "TINYGOROOT").Output()
		if err == nil {
			tgRoot := strings.TrimSpace(string(out))
			p := filepath.Join(tgRoot, "targets", "wasm_exec.js")
			if b, err := os.ReadFile(p); err == nil {
				return b, nil
			}
		}
	}
	out, err := exec.CommandContext(ctx, "go", "env", "GOROOT").Output()
	if err != nil {
		return nil, fmt.Errorf("resolve GOROOT for wasm_exec.js: %w", err)
	}
	goRoot := strings.TrimSpace(string(out))
	candidates := []string{
		filepath.Join(goRoot, "lib", "wasm", "wasm_exec.js"),
		filepath.Join(goRoot, "misc", "wasm", "wasm_exec.js"),
	}
	for _, p := range candidates {
		if b, err := os.ReadFile(p); err == nil {
			return b, nil
		}
	}
	return nil, fmt.Errorf("wasm_exec.js not found under GOROOT %q", goRoot)
}

func sriSHA384(data []byte) string {
	sum := sha512.Sum384(data)
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}

// LoaderJS returns the static ~50-line strict-CSP loader script supporting both
// window boot, same-binary pre-compiled WebAssembly.Module worker boot, and dev client loading.
func LoaderJS() string {
	return `(() => {
  "use strict";
  const isWorker = typeof window === "undefined" || (typeof WorkerGlobalScope !== "undefined" && self instanceof WorkerGlobalScope);
  if (isWorker) {
    self.onmessage = async (ev) => {
      const msg = ev.data;
      if (!msg || msg.type !== "fw-init") return;
      try {
        if (msg.wasmExecURL) importScripts(msg.wasmExecURL);
        const go = new Go();
        const inst = await WebAssembly.instantiate(msg.module, go.importObject);
        go.run(inst);
      } catch (err) {
        self.postMessage({ ready: false, code: "FW-PARALLEL-WORKER-DIED", error: String(err) });
      }
    };
    return;
  }
  function __fwSupportsSIMD(){try{return typeof WebAssembly==="object"&&typeof WebAssembly.validate==="function"&&WebAssembly.validate(new Uint8Array([0,97,115,109,1,0,0,0,1,5,1,96,0,1,123,3,2,1,0,10,10,1,8,0,65,0,253,15,253,98,11]));}catch(_){return false;}}
  const meta = (n) => (document.querySelector('meta[name="' + n + '"]') || {}).content || "";
  const preload = document.querySelector('link[rel="preload"][as="fetch"][href$=".wasm"]');
  const wasmURL = meta("fw-wasm") || (preload ? preload.getAttribute("href") : "");
  const wasmSRI = meta("fw-wasm-sri") || (preload ? preload.getAttribute("integrity") || "" : "");
  const __fwManifest = (window.__FW_MANIFEST__ && typeof window.__FW_MANIFEST__ === "object") ? window.__FW_MANIFEST__ : {};
  const __fwManifestAssets = (__fwManifest.assets && typeof __fwManifest.assets === "object") ? __fwManifest.assets : __fwManifest;
  const __fwOpts = (window.__FW_LOADER_OPTS__ && typeof window.__FW_LOADER_OPTS__ === "object") ? window.__FW_LOADER_OPTS__ : {};
  const simdWasmURL = __fwOpts.wasmSimdUrl || meta("fw-wasm-simd") || __fwManifestAssets.wasmSimd || "";
  const simdWasmSRI = __fwOpts.wasmSimdIntegrity || __fwOpts.wasmSimdSri || meta("fw-wasm-simd-sri") || __fwManifestAssets.wasmSimdIntegrity || ((__fwManifest.sri && simdWasmURL && __fwManifest.sri[simdWasmURL]) || "");
  const __fwUseSIMD = Boolean(simdWasmURL && __fwSupportsSIMD());
  const selectedWasmURL = __fwUseSIMD ? simdWasmURL : wasmURL;
  const selectedWasmSRI = __fwUseSIMD ? simdWasmSRI : wasmSRI;
  const loaderScript = document.currentScript || document.querySelector('script[src*="loader."]');
  const wasmExecScript = document.querySelector('script[src*="wasm_exec"]');
  const loaderURL = loaderScript ? loaderScript.src : "";
  const wasmExecURL = wasmExecScript ? wasmExecScript.src : "";
  if (meta("fw-dev") === "1" && !document.querySelector('script[src="/_fw/dev/client.js"]')) {
    const s = document.createElement("script");
    s.src = "/_fw/dev/client.js";
    s.defer = true;
    document.head.appendChild(s);
  }
  let __fwExitShown = false;
  // __fwCurrentGo is the Go instance most recently run by runAndWatchGo.
  let __fwCurrentGo = null;
  // __fwCurrentRun is the promise runAndWatchGo returned for that instance; it settles when the program exits.
  let __fwCurrentRun = null;
  let __fwExitHook = null;
  const __fwRecentActions = [];
  function __fwDescribeTarget(el) {
    if (!el || !el.tagName) return "";
    let desc = String(el.tagName).toLowerCase();
    if (el.id) {
      desc += "#" + String(el.id).slice(0, 64);
    } else {
      const ga = typeof el.getAttribute === "function" ? (n) => el.getAttribute(n) : () => "";
      const testId = ga("data-testid");
      const ariaLabel = ga("aria-label");
      if (testId) desc += '[data-testid="' + String(testId).slice(0, 64) + '"]';
      else if (ariaLabel) desc += '[aria-label="' + String(ariaLabel).slice(0, 64) + '"]';
    }
    return desc;
  }
  function __fwRecordAction(ev) {
    try {
      if (!ev || !ev.type) return;
      __fwRecentActions.push({
        kind: String(ev.type),
        target: __fwDescribeTarget(ev.target),
        ts: Date.now()
      });
      if (__fwRecentActions.length > 10) __fwRecentActions.shift();
    } catch (_) {}
  }
  // Pre-ready interaction guard: while Wasm is downloading/hydrating and
  // window.__FW_WASM_READY__ is not yet true, prevent native GET/POST reloads
  // on framework-managed forms and queue those submits (plus non-submit
  // [data-fw] button/link clicks inside managed forms) for synchronous replay
  // once Wasm dispatches "fw:ready". Users can still type into inputs freely,
  // and ModeAuto / ModeInteractiveServer / BoostScript / plain native forms
  // remain untouched.
  const __fwPreReadyQueue = [];
  let __fwPreReadyAttached = false;
  let __fwPreReadyTimer = 0;
  function __fwHasAttr(el, name) {
    if (!el) return false;
    if (typeof el.hasAttribute === "function") return el.hasAttribute(name);
    if (typeof el.getAttribute === "function") return el.getAttribute(name) !== null;
    return false;
  }
  function __fwGetAttr(el, name) {
    if (!el || typeof el.getAttribute !== "function") return "";
    const v = el.getAttribute(name);
    return v === null || v === undefined ? "" : String(v);
  }
  function __fwClosest(el, sel) {
    return el && typeof el.closest === "function" ? el.closest(sel) : null;
  }
  function __fwIsManagedForm(form) {
    if (!form || !form.tagName || String(form.tagName).toUpperCase() !== "FORM") return false;
    if (__fwClosest(form, '[data-fw-mode="auto"],[data-fw-mode="server"]')) return false;
    if (__fwHasAttr(form, "data-fw-boost") || __fwClosest(form, "[data-fw-boost]")) return false;
    if (__fwHasAttr(form, "data-fw-action")) return false;
    const boundary = __fwClosest(form, '[data-fw-island],[data-fw-static="1"]');
    if (boundary && __fwGetAttr(boundary, "data-fw-static") === "1" && !__fwHasAttr(boundary, "data-fw-island")) {
      return false;
    }
    if (__fwHasAttr(form, "data-fw")) return true;
    if (!__fwClosest(form, "[data-fw-root],[data-fw-island]")) return false;
    return __fwGetAttr(form, "action").trim() === "";
  }
  function __fwFindFormIndex(form) {
    const root = __fwClosest(form, "[data-fw-root]");
    if (!root || typeof root.querySelectorAll !== "function") return -1;
    const forms = root.querySelectorAll("form");
    if (!forms) return -1;
    for (let i = 0; i < forms.length; i++) {
      if (forms[i] === form) return i;
    }
    return -1;
  }
  function __fwIsSubmitControl(el) {
    if (!el || !el.tagName) return false;
    const tag = String(el.tagName).toUpperCase();
    if (tag === "BUTTON") {
      const ty = __fwGetAttr(el, "type").toLowerCase();
      return ty === "" || ty === "submit";
    }
    if (tag === "INPUT") {
      const ty = __fwGetAttr(el, "type").toLowerCase();
      return ty === "submit" || ty === "image";
    }
    return false;
  }
  function __fwEscapeSel(v) {
    return String(v).replace(/["\\]/g, "\\$&");
  }
  function __fwResolveEl(node, fw, id, testId, formIdx) {
    if (node && node.isConnected !== false) return node;
    if (typeof document === "undefined") return null;
    if (fw && typeof document.querySelector === "function") {
      const hit = document.querySelector('[data-fw="' + __fwEscapeSel(fw) + '"]');
      if (hit) return hit;
    }
    if (id && typeof document.getElementById === "function") {
      const hit = document.getElementById(id);
      if (hit) return hit;
    }
    if (testId && typeof document.querySelector === "function") {
      const hit = document.querySelector('[data-testid="' + __fwEscapeSel(testId) + '"]');
      if (hit) return hit;
    }
    if (formIdx >= 0 && typeof document.querySelector === "function") {
      const root = document.querySelector("[data-fw-root]");
      if (root && typeof root.querySelectorAll === "function") {
        const forms = root.querySelectorAll("form");
        if (forms && formIdx < forms.length) return forms[formIdx];
      }
    }
    return null;
  }
  function __fwReplayQueuedEvent(rec) {
    const target = __fwResolveEl(rec.target, rec.fw, rec.id, rec.testId, rec.formIdx);
    if (!target || typeof target.dispatchEvent !== "function") return;
    try {
      if (rec.type === "submit") {
        let ev = null;
        if (typeof SubmitEvent === "function") {
          const sub = __fwResolveEl(rec.submitter, rec.submitterFw, rec.submitterId, rec.submitterTestId, -1);
          try {
            ev = sub
              ? new SubmitEvent("submit", { bubbles: true, cancelable: true, submitter: sub })
              : new SubmitEvent("submit", { bubbles: true, cancelable: true });
          } catch (_) {
            ev = null;
          }
        }
        if (!ev && typeof Event === "function") {
          ev = new Event("submit", { bubbles: true, cancelable: true });
        }
        if (ev) target.dispatchEvent(ev);
        return;
      }
      if (rec.type === "click") {
        let ev = null;
        if (typeof MouseEvent === "function") {
          ev = new MouseEvent("click", { bubbles: true, cancelable: true });
        } else if (typeof Event === "function") {
          ev = new Event("click", { bubbles: true, cancelable: true });
        }
        if (ev) target.dispatchEvent(ev);
      }
    } catch (_) {}
  }
  function __fwOnPreReadySubmit(ev) {
    if (!ev || ev.defaultPrevented) return;
    if (window.__FW_WASM_READY__) {
      __fwDetachPreReady(false);
      return;
    }
    if (typeof window.__FW_BOOT_DRAIN__ === "function") return;
    const t = ev.target;
    const form = t && t.nodeType === 1 ? t : (t && t.parentElement ? t.parentElement : null);
    if (!__fwIsManagedForm(form)) return;
    if (typeof ev.preventDefault === "function") ev.preventDefault();
    if (__fwPreReadyQueue.length >= 32) return;
    const submitter = ev.submitter && ev.submitter.nodeType === 1 ? ev.submitter : null;
    __fwPreReadyQueue.push({
      type: "submit",
      target: form,
      fw: __fwGetAttr(form, "data-fw"),
      id: form.id ? String(form.id) : "",
      testId: __fwGetAttr(form, "data-testid"),
      formIdx: __fwFindFormIndex(form),
      submitter: submitter,
      submitterFw: submitter ? __fwGetAttr(submitter, "data-fw") : "",
      submitterId: submitter && submitter.id ? String(submitter.id) : "",
      submitterTestId: submitter ? __fwGetAttr(submitter, "data-testid") : ""
    });
  }
  function __fwOnPreReadyClick(ev) {
    if (!ev || ev.defaultPrevented) return;
    if (typeof ev.button === "number" && ev.button !== 0) return;
    if (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
    if (window.__FW_WASM_READY__) {
      __fwDetachPreReady(false);
      return;
    }
    if (typeof window.__FW_BOOT_DRAIN__ === "function") return;
    const t = ev.target;
    const el = t && t.nodeType === 1 ? t : (t && t.parentElement ? t.parentElement : null);
    if (!el) return;
    const form = __fwClosest(el, "form");
    if (!__fwIsManagedForm(form)) return;
    const ctrl = __fwClosest(el, 'button,a,[role="button"],input[type="button"],input[type="submit"],input[type="image"]');
    if (!ctrl || (typeof form.contains === "function" && !form.contains(ctrl))) return;
    if (__fwIsSubmitControl(ctrl)) {
      // Allow native constraint validation and submit dispatch; __fwOnPreReadySubmit
      // prevents the native reload and queues the submission once.
      return;
    }
    if (!__fwHasAttr(ctrl, "data-fw")) return;
    if (typeof ev.preventDefault === "function") ev.preventDefault();
    if (__fwPreReadyQueue.length >= 32) return;
    __fwPreReadyQueue.push({
      type: "click",
      target: ctrl,
      fw: __fwGetAttr(ctrl, "data-fw"),
      id: ctrl.id ? String(ctrl.id) : "",
      testId: __fwGetAttr(ctrl, "data-testid"),
      formIdx: -1
    });
  }
  function __fwOnReadyFlush() {
    __fwDetachPreReady(true);
  }
  function __fwDetachPreReady(replay) {
    if (__fwPreReadyAttached) {
      __fwPreReadyAttached = false;
      if (__fwPreReadyTimer) {
        if (typeof clearTimeout === "function") clearTimeout(__fwPreReadyTimer);
        __fwPreReadyTimer = 0;
      }
      if (typeof document !== "undefined" && typeof document.removeEventListener === "function") {
        document.removeEventListener("submit", __fwOnPreReadySubmit, true);
        document.removeEventListener("click", __fwOnPreReadyClick, true);
      }
      if (typeof window.removeEventListener === "function") {
        window.removeEventListener("fw:ready", __fwOnReadyFlush);
      }
    }
    const items = __fwPreReadyQueue.splice(0, __fwPreReadyQueue.length);
    if (!replay || !items.length) return;
    for (let i = 0; i < items.length; i++) {
      __fwReplayQueuedEvent(items[i]);
    }
  }
  if (!window.__FW_WASM_READY__ && typeof document !== "undefined" && typeof document.addEventListener === "function") {
    __fwPreReadyAttached = true;
    document.addEventListener("submit", __fwOnPreReadySubmit, true);
    document.addEventListener("click", __fwOnPreReadyClick, true);
    if (typeof window.addEventListener === "function") {
      window.addEventListener("fw:ready", __fwOnReadyFlush, { once: true });
    }
    if (typeof setTimeout === "function" && typeof clearTimeout === "function") {
      __fwPreReadyTimer = setTimeout(() => { __fwDetachPreReady(false); }, 15000);
    }
  }
  if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
    const __fwListenerOpts = { capture: true, passive: true };
    document.addEventListener("click", __fwRecordAction, __fwListenerOpts);
    document.addEventListener("keydown", __fwRecordAction, __fwListenerOpts);
    document.addEventListener("submit", __fwRecordAction, __fwListenerOpts);
  }
  function isOOMText(text) {
    if (!text) return false;
    const lower = String(text).toLowerCase();
    return (
      lower.includes("out of memory") ||
      lower.includes("memory access out of bounds") ||
      lower.includes("webassembly.memory") ||
      lower.includes("memory.grow") ||
      lower.includes("cannot allocate memory") ||
      /\boom\b/i.test(lower) ||
      (lower.includes("rangeerror") && (lower.includes("memory") || lower.includes("grow") || lower.includes("alloc")))
    );
  }
  function showExitBanner(info) {
    if (!document || !document.body) return;
    if (document.getElementById("__fw_exit_banner")) return;
    const banner = document.createElement("div");
    banner.id = "__fw_exit_banner";
    banner.setAttribute("role", "alert");
    banner.setAttribute("aria-live", "assertive");
    banner.style.position = "fixed";
    banner.style.inset = "auto 16px 16px 16px";
    banner.style.maxWidth = "460px";
    banner.style.margin = "0 auto";
    banner.style.padding = "14px 16px";
    banner.style.borderRadius = "10px";
    banner.style.backgroundColor = "#111827";
    banner.style.color = "#f9fafb";
    banner.style.boxShadow = "0 10px 30px rgba(0,0,0,0.35)";
    banner.style.fontFamily = "system-ui,-apple-system,sans-serif";
    banner.style.fontSize = "14px";
    banner.style.lineHeight = "1.45";
    banner.style.zIndex = "2147483647";
    banner.style.display = "flex";
    banner.style.alignItems = "center";
    banner.style.justifyContent = "space-between";
    banner.style.gap = "12px";

    const errText = (info && info.error ? String(info.error) : "") + "\n" + (info && info.stack ? String(info.stack) : "");
    const isOOM = !!(info && info.oom) || isOOMText(errText);
    const customTitle = meta("fw-exit-message");
    const textWrap = document.createElement("div");
    const title = document.createElement("strong");
    title.style.display = "block";
    title.textContent = customTitle || (isOOM ? "Out of memory: the application stopped unexpectedly." : "The application stopped unexpectedly.");
    const detail = document.createElement("div");
    detail.style.fontSize = "12px";
    detail.style.opacity = "0.85";
    const fwCode = (info && info.fwCode) ? info.fwCode : "FW-RUNTIME-EXIT";
    if (isOOM) {
      detail.textContent = "[" + fwCode + "] Out of memory: the application ran out of memory (WebAssembly memory exhausted). Reload to recover.";
    } else if (info && typeof info.code === "number" && info.code !== 0) {
      detail.textContent = "[" + fwCode + "] Runtime exited with code " + info.code + ". Reload the page to continue.";
    } else {
      detail.textContent = "[" + fwCode + "] Reload the page to restart the application.";
    }
    textWrap.appendChild(title);
    textWrap.appendChild(detail);

    const btn = document.createElement("button");
    btn.type = "button";
    btn.textContent = "Reload";
    btn.style.flexShrink = "0";
    btn.style.padding = "6px 12px";
    btn.style.borderRadius = "6px";
    btn.style.border = "0";
    btn.style.backgroundColor = "#3b82f6";
    btn.style.color = "#ffffff";
    btn.style.fontWeight = "600";
    btn.style.cursor = "pointer";
    btn.addEventListener("click", () => { window.location.reload(); });

    banner.appendChild(textWrap);
    banner.appendChild(btn);
    document.body.appendChild(banner);
  }
  function handleWasmExit(code, err) {
    __fwDetachPreReady(false);
    if (__fwExitShown || window.__FW_HOTSWAPPING__) return;
    __fwExitShown = true;
    const errStr = err ? String(err) : "";
    const stackStr = err && err.stack ? String(err.stack) : "";
    const info = {
      fwCode: "FW-RUNTIME-EXIT",
      code: typeof code === "number" ? code : (err ? 1 : 0),
      error: errStr,
      stack: stackStr,
      oom: isOOMText(errStr + "\n" + stackStr),
      buildHash: (window.__FW_LOADER__ && window.__FW_LOADER__.buildHash) || "",
      requestId: meta("fw-request-id") || "",
      route: window.location ? (window.location.pathname + (window.location.search || "")) : "",
      recentActions: __fwRecentActions.slice()
    };
    __fwSetBoot("error");
    __fwDispatch("fw:boot-error", { code: info.fwCode, error: info.error });
    try {
      const endpoint = meta("fw-telemetry") || window.__FW_TELEMETRY_ENDPOINT__ || "";
      if (endpoint && typeof navigator !== "undefined" && typeof navigator.sendBeacon === "function") {
        const payload = JSON.stringify({
          type: "crash",
          fwCode: info.fwCode,
          code: info.code,
          error: info.error,
          stack: info.stack,
          oom: info.oom,
          buildHash: info.buildHash,
          requestId: info.requestId,
          route: info.route,
          url: window.location ? window.location.pathname : "",
          recentActions: info.recentActions
        });
        navigator.sendBeacon(endpoint, new Blob([payload], { type: "application/json" }));
      }
    } catch (_) {}
    try {
      if (typeof CustomEvent === "function") {
        const ev = new CustomEvent("fw:exit", { cancelable: true, detail: info });
        if (!window.dispatchEvent(ev)) return;
      }
    } catch (_) {}
    try {
      if (typeof __fwExitHook === "function" && __fwExitHook(info) === false) return;
      if (typeof window.__FW_ON_EXIT__ === "function" && window.__FW_ON_EXIT__(info) === false) return;
    } catch (_) {}
    if (typeof console !== "undefined" && typeof console.error === "function") {
      console.error("[fw] " + info.fwCode + " Go WebAssembly runtime exited:", info.code, info.error || "");
    }
    showExitBanner(info);
  }
  function runAndWatchGo(go, inst) {
    __fwExitShown = false;
    // Dev hot swap reads this to clean up the old instance's timers after it exits.
    if (go) __fwCurrentGo = go;
    let capturedCode = null;
    if (go && typeof go.exit === "function") {
      const origExit = go.exit.bind(go);
      go.exit = (code) => {
        capturedCode = code;
        try {
          origExit(code);
        } finally {
          handleWasmExit(code, null);
        }
      };
    }
    let run;
    try {
      run = Promise.resolve(go.run(inst)).then(
        () => {
          handleWasmExit(capturedCode === null ? 0 : capturedCode, null);
        },
        (err) => {
          handleWasmExit(capturedCode === null ? 1 : capturedCode, err);
        }
      );
    } catch (err) {
      handleWasmExit(capturedCode === null ? 1 : capturedCode, err);
      run = Promise.reject(err);
    }
    // The settled-on-exit promise lets a hot swap wait for this program to exit.
    __fwCurrentRun = run;
    return run;
  }
  // __fwStartWhen runs start according to fw-load, which app.WithClientLoad
  // sets. eager (or no fw-load) starts at once. after-paint starts after the
  // load event and two animation frames, and idle starts when the browser is
  // idle after load. A pointer, key or touch before then starts it at once.
  // start runs exactly once, whichever trigger fires first.
  function __fwStartWhen(start) {
    const mode = meta("fw-load");
    if (mode !== "after-paint" && mode !== "idle") {
      start();
      return;
    }
    let started = false;
    const go = () => {
      if (started) return;
      started = true;
      start();
    };
    if (typeof window.addEventListener === "function") {
      ["pointerdown", "keydown", "touchstart"].forEach((t) => {
        window.addEventListener(t, go, { capture: true, passive: true, once: true });
      });
    }
    const afterLoad = () => {
      if (mode === "idle" && typeof window.requestIdleCallback === "function") {
        window.requestIdleCallback(go, { timeout: 2000 });
      } else if (mode === "idle") {
        setTimeout(go, 200);
      } else if (typeof window.requestAnimationFrame === "function") {
        window.requestAnimationFrame(() => window.requestAnimationFrame(go));
      } else {
        setTimeout(go, 0);
      }
    };
    if (document.readyState === "complete") afterLoad();
    else if (typeof window.addEventListener === "function") window.addEventListener("load", afterLoad, { once: true });
  }
  // Boot state. The loader owns data-fw-boot on <html>: "loading" from its
  // first run until the app dispatches fw:ready, and "error" when boot or the
  // program fails. fw:boot-progress {loaded,total} and fw:boot-error {code,error}
  // are dispatched on window. total is the decoded Wasm size from
  // fw-wasm-size, or 0 when unknown; loaded never exceeds a known total.
  const __fwRoot = document.documentElement;
  function __fwSetBoot(state) {
    if (__fwRoot && typeof __fwRoot.setAttribute === "function") __fwRoot.setAttribute("data-fw-boot", state);
  }
  function __fwDispatch(name, detail) {
    try {
      if (typeof CustomEvent === "function" && typeof window.dispatchEvent === "function") {
        window.dispatchEvent(new CustomEvent(name, { detail: detail }));
      }
    } catch (_) {}
  }
  function __fwBootProgress(loaded, total) {
    const t = total > 0 ? total : 0;
    const l = t > 0 ? Math.min(loaded, t) : loaded;
    __fwDispatch("fw:boot-progress", { loaded: l, total: t });
    const track = typeof document.querySelector === "function" ? document.querySelector("[data-fw-boot-indicator] .fw-boot-track") : null;
    if (!track) return;
    const bar = track.firstElementChild;
    if (t > 0) {
      const pct = Math.round((l / t) * 100);
      track.removeAttribute("data-fw-indeterminate");
      track.setAttribute("aria-valuenow", String(pct));
      if (bar) bar.style.width = pct + "%";
    } else {
      track.setAttribute("data-fw-indeterminate", "");
      track.removeAttribute("aria-valuenow");
      if (bar) bar.style.width = "";
    }
  }
  // __fwReadAll reads a response body in full, reporting progress per chunk.
  // The body is decoded, so its length is compared with the decoded total.
  async function __fwReadAll(resp, total) {
    if (!resp.body || typeof resp.body.getReader !== "function") {
      const buf = await resp.arrayBuffer();
      __fwBootProgress(buf.byteLength, total);
      return buf;
    }
    const reader = resp.body.getReader();
    const chunks = [];
    let loaded = 0;
    for (;;) {
      const r = await reader.read();
      if (r.done) break;
      chunks.push(r.value);
      loaded += r.value.byteLength;
      __fwBootProgress(loaded, total);
    }
    const out = new Uint8Array(loaded);
    let off = 0;
    for (let i = 0; i < chunks.length; i++) {
      out.set(chunks[i], off);
      off += chunks[i].byteLength;
    }
    return out.buffer;
  }
  // __fwProgressResponse re-wraps a fetch response so instantiateStreaming keeps
  // streaming compilation while the bytes still pass through the progress reader.
  function __fwProgressResponse(resp, total) {
    const reader = resp.body.getReader();
    let loaded = 0;
    const body = new ReadableStream({
      async pull(controller) {
        const r = await reader.read();
        if (r.done) {
          controller.close();
          return;
        }
        loaded += r.value.byteLength;
        __fwBootProgress(loaded, total);
        controller.enqueue(r.value);
      },
      cancel(reason) {
        return reader.cancel(reason);
      }
    });
    const type = resp.headers && typeof resp.headers.get === "function" ? resp.headers.get("Content-Type") : "";
    return new Response(body, {
      status: resp.status,
      statusText: resp.statusText,
      headers: type ? { "Content-Type": type } : {}
    });
  }
  // Firefox reuses a preload only when the request's integrity matches the
  // preload's, and Chrome ignores integrity on as="fetch" preloads, so the
  // module is fetched without it and the digest is checked here instead.
  const __fwSRIAlgs = { sha256: "SHA-256", sha384: "SHA-384", sha512: "SHA-512" };
  function __fwB64(bytes) {
    let s = "";
    for (let i = 0; i < bytes.length; i++) s += String.fromCharCode(bytes[i]);
    return btoa(s).replace(/=+$/, "");
  }
  async function __fwVerifySRI(buf, sri) {
    const toks = [];
    String(sri).split(/\s+/).forEach((t) => {
      const m = /^(sha256|sha384|sha512)-([^?\s]+)/.exec(t);
      if (m) toks.push({ alg: m[1], b64: m[2].replace(/-/g, "+").replace(/_/g, "/").replace(/=+$/, "") });
    });
    if (!toks.length) return true;
    let best = toks[0].alg;
    toks.forEach((t) => { if (t.alg > best) best = t.alg; });
    const got = __fwB64(new Uint8Array(await crypto.subtle.digest(__fwSRIAlgs[best], buf)));
    return toks.some((t) => t.alg === best && t.b64 === got);
  }
  // __fwWasmInit is the fetch init for the Wasm module. It must match the
  // preload's credentials mode (crossorigin="anonymous" is same-origin), or
  // the browser downloads the module twice. Under SSR (fw-load present) the
  // fetch is low priority, the same as the preload.
  function __fwWasmInit(extra) {
    const init = { credentials: "same-origin" };
    if (meta("fw-load")) init.priority = "low";
    return extra ? Object.assign(init, extra) : init;
  }
  // __fwFetchWasm fetches the module and fails with the HTTP status when the
  // response is not ok, so an error page is not reported as an SRI failure.
  async function __fwFetchWasm(url, init) {
    const resp = await fetch(url, init);
    if (!resp.ok) throw new Error("Failed to load the Wasm module: HTTP " + resp.status + " for '" + url + "'");
    return resp;
  }
  async function bootWasm(url, sri, total) {
    const go = new Go();
    let mod, inst;
    if (sri && typeof crypto !== "undefined" && crypto.subtle && typeof crypto.subtle.digest === "function") {
      // The digest needs the whole body, so the module is read in full, then
      // compiled. The integrity check runs before compilation.
      const resp = await __fwFetchWasm(url, __fwWasmInit());
      const buf = await __fwReadAll(resp, total);
      if (!(await __fwVerifySRI(buf, sri))) {
        throw new TypeError("Failed to find a valid digest in the 'integrity' attribute for resource '" + url + "' with computed SHA digest");
      }
      mod = await WebAssembly.compile(buf);
      inst = await WebAssembly.instantiate(mod, go.importObject);
    } else if (sri) {
      const resp = await __fwFetchWasm(url, __fwWasmInit({ integrity: sri }));
      mod = await WebAssembly.compile(await __fwReadAll(resp, total));
      inst = await WebAssembly.instantiate(mod, go.importObject);
    } else if (WebAssembly.instantiateStreaming) {
      const resp = await __fwFetchWasm(url, __fwWasmInit());
      const src = resp.body && typeof resp.body.getReader === "function" ? __fwProgressResponse(resp, total) : resp;
      const res = await WebAssembly.instantiateStreaming(src, go.importObject);
      mod = res.module;
      inst = res.instance;
    } else {
      const resp = await __fwFetchWasm(url, __fwWasmInit());
      mod = await WebAssembly.compile(await __fwReadAll(resp, total));
      inst = await WebAssembly.instantiate(mod, go.importObject);
    }
    const buildHashAttr = meta("fw-build") || (preload && preload.getAttribute("data-fw-build")) || (loaderScript && loaderScript.getAttribute("data-fw-build")) || "";
    const hashMatch = /(?:^|\/)app\.([a-zA-Z0-9_-]+)(?:\.simd)?\.wasm(?:[?#]|$)/.exec(url || "");
    const buildHash = buildHashAttr || (hashMatch ? hashMatch[1] : "");
    const resolvedWorkerURL = loaderURL || (typeof Blob === "function" && typeof URL === "function" && typeof URL.createObjectURL === "function"
      ? URL.createObjectURL(new Blob([
          '"use strict";self.onmessage=async function(ev){const m=ev.data;if(!m||m.type!=="fw-init")return;try{if(m.wasmExecURL)importScripts(m.wasmExecURL);const g=new Go();const i=await WebAssembly.instantiate(m.module,g.importObject);g.run(i);}catch(e){self.postMessage({ready:false,code:"FW-PARALLEL-WORKER-DIED",error:String(e)});}};'
        ], { type: "application/javascript" }))
      : "");
    window.__FW_LOADER__ = {
      loaderURL: resolvedWorkerURL || loaderURL,
      workerURL: resolvedWorkerURL || loaderURL,
      wasmURL: url,
      simd: __fwUseSIMD,
      wasmExecURL,
      buildHash,
      module: mod,
      wasmModule: mod,
      onExit(fn) {
        __fwExitHook = typeof fn === "function" ? fn : null;
      },
      flushPreReady() {
        __fwDetachPreReady(true);
      },
      runGo: runAndWatchGo,
      currentRun() {
        return __fwCurrentRun;
      },
      currentGo() {
        return __fwCurrentGo;
      },
      spawnWorker() {
        if (!resolvedWorkerURL) throw new Error("Web Worker loader URL unavailable");
        const worker = new Worker(resolvedWorkerURL);
        worker.postMessage({ type: "fw-init", module: mod, wasmExecURL });
        return worker;
      }
    };
    window.__FW_WASM_MODULE__ = mod;
    return runAndWatchGo(go, inst);
  }
  const __fwBatches = new Map();
  let __fwNextBatchId = 1;
  const __fwTpl = document.createElement("template");
  let __fwHTMLPolicy;
  let __fwHTMLPolicyInit = false;
  function __fwSetTplHTML(tpl, html) {
    if (!__fwHTMLPolicyInit) {
      __fwHTMLPolicyInit = true;
      // Share the page-wide "fw" policy slot so the policy is created at most once.
      __fwHTMLPolicy = window.__FW_TT__;
      try {
        if (!__fwHTMLPolicy && window.trustedTypes && typeof window.trustedTypes.createPolicy === "function") {
          __fwHTMLPolicy = window.__FW_TT__ = window.trustedTypes.createPolicy("fw", {
            createHTML: function(s) { return s; }
          });
        }
      } catch (_) {
        __fwHTMLPolicy = window.__FW_TT__ || undefined;
      }
    }
    tpl.innerHTML = __fwHTMLPolicy ? __fwHTMLPolicy.createHTML(html) : html;
  }
  window.__FW_DOM__ = {
    mountHTML(parent, before, html, needEls, captureChildren) {
      __fwSetTplHTML(__fwTpl, html);
      const frag = __fwTpl.content;
      let id = 0;
      if (needEls || captureChildren) {
        const arr = needEls ? Array.from(frag.querySelectorAll("*")) : Array.from(frag.children);
        id = __fwNextBatchId++;
        __fwBatches.set(id, arr);
      }
      if (parent) {
        if (before) parent.insertBefore(frag, before);
        else parent.appendChild(frag);
      }
      return id;
    },
    getEl(batchId, idx) {
      const arr = __fwBatches.get(batchId);
      return arr ? arr[idx] : undefined;
    },
    clearParent(parent, batchId) {
      parent.textContent = "";
      if (batchId) __fwBatches.delete(batchId);
    },
    freeBatch(batchId) {
      if (batchId) __fwBatches.delete(batchId);
    },
    removeRow(batchId, idx, count) {
      const arr = __fwBatches.get(batchId);
      if (!arr) return;
      const el = arr[idx];
      if (el && el.parentNode) el.parentNode.removeChild(el);
      const end = idx + (count || 1);
      for (let i = idx; i < end && i < arr.length; i++) arr[i] = null;
    },
    swapRows(batchIdA, idxA, batchIdB, idxB) {
      const arrA = __fwBatches.get(batchIdA);
      const arrB = __fwBatches.get(batchIdB);
      if (!arrA || !arrB) return;
      const a = arrA[idxA];
      const b = arrB[idxB];
      if (!a || !b || a === b) return;
      const p = a.parentNode;
      if (!p || b.parentNode !== p) return;
      const move = (node, before) => {
        if (node.isConnected && typeof p.moveBefore === "function") {
          try {
            p.moveBefore(node, before || null);
            return;
          } catch (_) {}
        }
        const doc = p.ownerDocument || (typeof document !== "undefined" ? document : null);
        const active = doc && doc.activeElement;
        const hadFocus = !!(active && node.contains && node.contains(active));
        p.insertBefore(node, before || null);
        if (hadFocus && active.isConnected && doc.activeElement !== active && typeof active.focus === "function") {
          active.focus({ preventScroll: true });
        }
      };
      const aNext = a.nextSibling;
      if (aNext === b) move(b, a);
      else if (b.nextSibling === a) move(a, b);
      else {
        move(a, b.nextSibling);
        move(b, aNext);
      }
    },
    flushOps(opBytes, opCount, strData) {
      if (!opCount) return;
      const ops = new Int32Array(opBytes.buffer, opBytes.byteOffset, opCount * 5);
      for (let i = 0, p = 0; i < opCount; i++, p += 5) {
        const op = ops[p];
        const bid = ops[p + 1];
        if (op === 9) {
          __fwBatches.delete(bid);
          continue;
        }
        const arr = __fwBatches.get(bid);
        if (!arr) continue;
        const el = arr[ops[p + 2]];
        if (!el) continue;
        const off = ops[p + 3];
        const len = ops[p + 4];
        const s = len > 0 ? strData.slice(off, off + len) : "";
        switch (op) {
          case 1: {
            const fc = el.firstChild;
            if (fc && fc.nodeType === 3) fc.nodeValue = s;
            else el.textContent = s;
            break;
          }
          case 2:
            if (typeof el.className === "string") el.className = s;
            else el.setAttribute("class", s);
            break;
          case 3: {
            const sep = s.indexOf("\0");
            if (sep > 0) el.setAttribute(s.slice(0, sep), s.slice(sep + 1));
            break;
          }
          case 4:
            el.removeAttribute(s);
            break;
          case 5:
            el.classList.add(s);
            break;
          case 6:
            el.classList.remove(s);
            break;
          case 7: {
            const sep = s.indexOf("\0");
            if (sep > 0) el.style.setProperty(s.slice(0, sep), s.slice(sep + 1));
            break;
          }
          case 8:
            if (el.parentNode) el.parentNode.removeChild(el);
            arr[ops[p + 2]] = null;
            break;
        }
      }
    }
  };
  if (selectedWasmURL) {
    const wasmSize = Number(meta("fw-wasm-size")) || 0;
    const simdSize = Number(meta("fw-wasm-simd-size")) || 0;
    if (window.__FW_WASM_READY__) {
      __fwSetBoot("ready");
    } else {
      __fwSetBoot("loading");
      if (typeof window.addEventListener === "function") {
        window.addEventListener("fw:ready", () => __fwSetBoot("ready"), { once: true });
      }
    }
    __fwStartWhen(() => {
      bootWasm(selectedWasmURL, selectedWasmSRI, __fwUseSIMD ? simdSize : wasmSize).catch((err) => handleWasmExit(1, err));
    });
  }
})();
`
}

// Release builds the production Wasm bundle, compiles the static CGO_ENABLED=0
// server binary, and optionally writes a 2-stage FROM scratch Dockerfile.
func Release(ctx context.Context, opts ReleaseOptions) (ReleaseResult, error) {
	var res ReleaseResult
	expEnabled := opts.Experimental || opts.Config.Build.Experimental
	dualSIMD := opts.DualSIMD || opts.Config.Build.DualSIMD
	wasmRes, err := BuildWasm(ctx, BuildOptions{
		ProjectDir:   opts.ProjectDir,
		Config:       opts.Config,
		Profile:      ProfileRelease,
		SIMD:         opts.Config.Build.SIMD && !dualSIMD,
		DualSIMD:     dualSIMD,
		Experimental: expEnabled,
	})
	res.Wasm = wasmRes
	if err != nil {
		return res, err
	}

	// SEC-16: Keep private symbol maps outside the public dist/ web root on release.
	if res.Wasm.SymMap != "" && opts.ProjectDir != "" {
		srcSym := filepath.Join(res.Wasm.OutDir, res.Wasm.SymMap)
		if data, readErr := os.ReadFile(srcSym); readErr == nil {
			privDir, dirErr := resolveInsideProject(opts.ProjectDir, filepath.Join(".fw", "symbols"))
			if dirErr == nil {
				if mkErr := os.MkdirAll(privDir, 0o700); mkErr == nil {
					dstSym := filepath.Join(privDir, filepath.Base(res.Wasm.SymMap))
					if wrErr := os.WriteFile(dstSym, data, 0o600); wrErr == nil {
						_ = os.Remove(srcSym)
						relSym := filepath.ToSlash(filepath.Join(".fw", "symbols", filepath.Base(res.Wasm.SymMap)))
						res.Wasm.SymMap = relSym
						res.Wasm.Warnings = append(res.Wasm.Warnings, fmt.Sprintf(
							"private symbol map moved outside public dist/ to %s (use fw symbolicate --sym %s)",
							relSym, relSym,
						))
					}
				}
			}
		}
	}

	serverPkg := opts.Config.App.ServerPkg
	if serverPkg == "" {
		serverPkg = "./cmd/server"
	}
	if err := config.ValidatePackagePath(serverPkg); err != nil {
		return res, fmt.Errorf("invalid serverPkg: %w", err)
	}
	binOut := opts.BinaryOut
	if binOut == "" {
		if opts.ProjectDir != "" {
			binDir, err := resolveInsideProject(opts.ProjectDir, "bin")
			if err != nil {
				return res, err
			}
			binOut = filepath.Join(binDir, "server")
		} else {
			binOut = filepath.Join("bin", "server")
		}
	}
	if !filepath.IsAbs(binOut) && opts.ProjectDir != "" {
		binOut = filepath.Join(opts.ProjectDir, binOut)
	}
	if err := os.MkdirAll(filepath.Dir(binOut), 0o755); err != nil {
		return res, fmt.Errorf("create server binary dir: %w", err)
	}

	cmd := exec.CommandContext(ctx, "go", serverReleaseBuildArgs(opts, binOut, serverPkg)...)
	cmd.Dir = opts.ProjectDir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return res, fmt.Errorf("server release build failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	res.ServerBin = binOut

	if opts.Docker {
		// OPS-6: Verify the compiled Wasm asset exists before emitting the Dockerfile.
		if res.Wasm.WasmFile == "" {
			return res, fmt.Errorf("cannot emit Dockerfile: missing compiled Wasm asset (run fw release or fw build first)")
		}
		wasmFullPath := filepath.Join(res.Wasm.OutDir, res.Wasm.WasmFile)
		if fi, statErr := os.Stat(wasmFullPath); statErr != nil || fi.IsDir() || fi.Size() == 0 {
			return res, fmt.Errorf("cannot emit Dockerfile: compiled Wasm asset %q is missing or empty", wasmFullPath)
		}
		dockerfilePath := filepath.Join(opts.ProjectDir, "Dockerfile")
		if !opts.Force {
			if _, err := os.Stat(dockerfilePath); err == nil {
				return res, fmt.Errorf("Dockerfile already exists at %s (pass --force to overwrite)", dockerfilePath)
			} else if !errors.Is(err, os.ErrNotExist) {
				return res, fmt.Errorf("stat Dockerfile: %w", err)
			}
		}
		if err := os.WriteFile(dockerfilePath, []byte(DockerfileTemplate(serverPkg)), 0o644); err != nil {
			return res, fmt.Errorf("write Dockerfile: %w", err)
		}
		res.Dockerfile = dockerfilePath
	}
	return res, nil
}

func resolveInsideProject(projectDir, relOrSub string) (string, error) {
	baseAbs, err := filepath.Abs(projectDir)
	if err != nil {
		return "", err
	}
	baseReal, err := evalExistingPath(baseAbs)
	if err != nil {
		return "", err
	}
	targetAbs := filepath.Clean(filepath.Join(baseAbs, relOrSub))
	relLex, err := filepath.Rel(baseAbs, targetAbs)
	if err != nil || relLex == ".." || strings.HasPrefix(relLex, ".."+string(filepath.Separator)) || filepath.IsAbs(relLex) {
		return "", fmt.Errorf("path %q escapes project directory", relOrSub)
	}
	targetReal, err := evalExistingPath(filepath.Join(baseReal, relLex))
	if err != nil {
		return "", fmt.Errorf("path %q escapes project directory: %w", relOrSub, err)
	}
	relReal, err := filepath.Rel(baseReal, targetReal)
	if err != nil || relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) || filepath.IsAbs(relReal) {
		return "", fmt.Errorf("path %q escapes project directory via symlink", relOrSub)
	}
	if relReal != "." && relReal != "" {
		root, err := os.OpenRoot(baseReal)
		if err != nil {
			return "", err
		}
		defer root.Close()
		curr := filepath.ToSlash(relReal)
		for curr != "." && curr != "" {
			_, statErr := root.Stat(curr)
			if statErr == nil {
				break
			}
			if !errors.Is(statErr, os.ErrNotExist) {
				return "", fmt.Errorf("path %q escapes project directory: %w", relOrSub, statErr)
			}
			lastSlash := strings.LastIndexByte(curr, '/')
			if lastSlash < 0 {
				break
			}
			curr = curr[:lastSlash]
		}
	}
	return targetReal, nil
}

func evalExistingPath(absPath string) (string, error) {
	curr := absPath
	var tail []string
	for {
		realPath, err := filepath.EvalSymlinks(curr)
		if err == nil {
			if len(tail) == 0 {
				return realPath, nil
			}
			for i, j := 0, len(tail)-1; i < j; i, j = i+1, j-1 {
				tail[i], tail[j] = tail[j], tail[i]
			}
			return filepath.Join(append([]string{realPath}, tail...)...), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if fi, lerr := os.Lstat(curr); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("dangling symlink at %q", curr)
		}
		parent := filepath.Dir(curr)
		if parent == curr {
			return "", err
		}
		tail = append(tail, filepath.Base(curr))
		curr = parent
	}
}

// DockerfileTemplate returns a hardened 2-stage FROM scratch Dockerfile for fw release --docker.
func DockerfileTemplate(serverPkg string) string {
	return fmt.Sprintf(`# syntax=docker/dockerfile:1
# How Wasm assets enter this image (OPS-6):
#   1. Run "fw release" before "docker build -t app ." so dist/ contains the prebuilt
#      client bundle (app.<hash>.wasm, loader.<hash>.js, wasm_exec.<hash>.js, fw-manifest.json).
#   2. Choose an asset delivery option:
#      - Embedded: add "//go:embed dist/*" in your server package to bake assets into /server
#        (you may then omit the COPY /dist line below).
#      - On-disk:  COPY --from=builder /src/dist /dist (default below; or /app/dist if configured)
#        when serving static assets from disk.
#   3. Private symbol maps (*.sym.json, *.wasm.map) are stripped before entering the final image;
#      store them outside public web roots (e.g. .fw/symbols/).
FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false -tags=production -ldflags="-s -w" -o /out/server %s
RUN rm -f /src/dist/*.sym.json /src/dist/*.wasm.map /src/dist/*.sym /src/dist/*.debug.wasm

FROM scratch
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /out/server /server
COPY --from=builder /src/dist /dist
USER 65534:65534
EXPOSE 8080
# Zero-dep healthcheck: FROM scratch has no curl/wget, so /server handles --healthcheck
# by probing http://127.0.0.1:8080/healthz and exiting 0 when healthy.
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 CMD ["/server", "--healthcheck"]
ENTRYPOINT ["/server"]
`, serverPkg)
}
