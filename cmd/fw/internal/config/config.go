// Package config implements the fw.json v1 schema, validation, environment
// variable overrides, and fw-manifest.json emission for cmd/fw.
package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// SchemaVersionV1 is the current supported fw.json schema version.
const SchemaVersionV1 = 1

// Config represents the complete fw.json configuration schema.
type Config struct {
	SchemaVersion int            `json:"schemaVersion"`
	App           AppConfig      `json:"app"`
	Targets       TargetsConfig  `json:"targets"`
	Dev           DevConfig      `json:"dev"`
	Build         BuildConfig    `json:"build"`
	Features      FeaturesConfig `json:"features"`
	Security      SecurityConfig `json:"security"`
	Budgets       BudgetsConfig  `json:"budgets"`
	// Images turns on build-time picture variants (#194). Nil, the default,
	// means fw build touches no picture.
	Images *ImagesConfig `json:"images,omitempty"`
}

// ImagesConfig configures the picture variants `fw build` writes for the
// pictures under app.publicDir. Pictures are never upscaled, and the
// full-size variant of each picture is always built.
type ImagesConfig struct {
	// Dir is the directory under app.publicDir whose pictures are converted.
	// Empty means the whole publicDir.
	Dir string `json:"dir,omitempty"`
	// Widths are the variant widths in CSS pixels. Default [640, 1280].
	Widths []int `json:"widths,omitempty"`
	// Formats lists the modern formats to build: "avif" (needs avifenc on
	// PATH) and "webp" (needs cwebp on PATH). The universal fallback, jpeg or
	// png when the picture has alpha, is always built.
	Formats []string `json:"formats,omitempty"`
	// Quality is the encoder quality (1 to 100) per format: "jpeg", "webp" or
	// "avif". Defaults are 82, 80 and 50. PNG output is lossless.
	Quality map[string]int `json:"quality,omitempty"`
	// MaxPixels rejects a picture whose width times height is larger, before
	// it is decoded. Default 40000000.
	MaxPixels int64 `json:"maxPixels,omitempty"`
	// Manifest, a project-relative path ending in .json, is where fw build
	// also copies fw-images.json, so the app can embed it with go:embed. The
	// copy is written only when its content changes.
	Manifest string `json:"manifest,omitempty"`
}

// AppConfig defines package and directory paths for the application.
type AppConfig struct {
	ServerPkg string `json:"serverPkg"`
	ClientPkg string `json:"clientPkg"`
	PublicDir string `json:"publicDir"`
	OutDir    string `json:"outDir"`
}

// TargetsConfig provides explicit AST edit targets for MCP tools.
type TargetsConfig struct {
	Routes      string `json:"routes"`
	RPC         string `json:"rpc"`
	RPCHandlers string `json:"rpcHandlers"`
	Theme       string `json:"theme"`
}

// DevConfig configures the local development server and live reloader.
type DevConfig struct {
	Addr          string `json:"addr"`
	DebounceMs    int    `json:"debounceMs"`
	HotReload     bool   `json:"hotReload"`
	MCP           bool   `json:"mcp"`
	StateSnapshot bool   `json:"stateSnapshot"`
	// MaxBrowsers caps the headless browsers the dev server owns at once
	// (fw_browser_open); 0 means the default of 4.
	MaxBrowsers int `json:"maxBrowsers,omitempty"`
	// Matrix sets the environments `fw test --lane matrix` runs and the
	// defaults fw_matrix uses. Nil means the AGENTS.md set with the default checks.
	Matrix *MatrixConfig `json:"matrix,omitempty"`
}

// MatrixConfig configures the matrix test lane.
type MatrixConfig struct {
	// Axes maps an fw_matrix axis to its values, for example "width": [375, 1280].
	// Empty means the AGENTS.md set: themes, locales, widths and reduced motion.
	Axes map[string][]json.RawMessage `json:"axes,omitempty"`
	// Checks are the fw_matrix checks. Empty means screenshot, overflow and console.
	Checks []string `json:"checks,omitempty"`
	// URL is the page the lane opens. Empty means the app's dev URL.
	URL string `json:"url,omitempty"`
	// Baseline is the project-relative JSON file of findings the lane accepts.
	// Empty means matrix-baseline.json. A finding not in it fails the lane.
	Baseline string `json:"baseline,omitempty"`
	// TimeoutMs is the time budget of one run. Empty means the fw_matrix default.
	TimeoutMs int `json:"timeoutMs,omitempty"`
}

// BuildConfig configures Wasm compilation, optimization, and precompression.
type BuildConfig struct {
	Compiler     string       `json:"compiler"`
	TinyGo       TinyGoConfig `json:"tinygo"`
	WasmOpt      string       `json:"wasmOpt"`
	Compress     []string     `json:"compress"`
	SIMD         bool         `json:"simd,omitempty"`
	DualSIMD     bool         `json:"dualSimd,omitempty"`
	Experimental bool         `json:"experimental,omitempty"`
	Flags        []string     `json:"flags,omitempty"`
}

// TinyGoConfig holds TinyGo-specific compiler flags.
type TinyGoConfig struct {
	Opt       string `json:"opt"`
	Scheduler string `json:"scheduler"`
	Panic     string `json:"panic"`
}

// FeaturesConfig configures runtime rendering, routing, and worker features.
type FeaturesConfig struct {
	SSRMode           string         `json:"ssrMode"`
	PreWasmStreamSwap bool           `json:"preWasmStreamSwap"`
	PWA               bool           `json:"pwa"`
	ViewTransitions   bool           `json:"viewTransitions"`
	HashMode          bool           `json:"hashMode"`
	Parallel          ParallelConfig `json:"parallel"`
}

// ParallelConfig configures the client same-binary Web Worker pool.
type ParallelConfig struct {
	MaxWorkers  int `json:"maxWorkers"`
	WarmWorkers int `json:"warmWorkers"`
}

// SecurityConfig configures CSP, cross-origin isolation, and RPC limits.
type SecurityConfig struct {
	StrictCSP            bool     `json:"strictCSP"`
	CrossOriginIsolation string   `json:"crossOriginIsolation"`
	TrustedOrigins       []string `json:"trustedOrigins"`
	MaxRPCBodyBytes      int64    `json:"maxRPCBodyBytes"`
}

// BudgetsConfig defines bundle size and startup performance gates.
type BudgetsConfig struct {
	MaxWasmRawBytes    int64            `json:"maxWasmRawBytes"`
	MaxWasmBrotliBytes int64            `json:"maxWasmBrotliBytes"`
	MaxStartupMs       int64            `json:"maxStartupMs"`
	RouteBudgets       map[string]int64 `json:"routeBudgets,omitempty"`
}

// Manifest is the compiled dist/fw-manifest.json consumed by app.Handler and fw export.
type Manifest struct {
	SchemaVersion int    `json:"schemaVersion"`
	BuildHash     string `json:"buildHash"`
	// Profile is the build profile that wrote the bundle: release, dev or tinygo.
	// It is empty in manifests written before the field existed.
	Profile  string            `json:"profile,omitempty"`
	Features FeaturesConfig    `json:"features"`
	Security SecurityConfig    `json:"security"`
	Assets   ManifestAssets    `json:"assets"`
	SRI      map[string]string `json:"sri,omitempty"`
	// Sizes holds the decoded (uncompressed) byte size of each Wasm bundle
	// file, keyed by file name. The loader uses it as the progress total,
	// because Content-Length counts the compressed bytes.
	Sizes map[string]int64 `json:"sizes,omitempty"`
}

// ManifestAssets lists the content-hashed client bundle filenames.
type ManifestAssets struct {
	Wasm              string `json:"wasm"`
	WasmSIMD          string `json:"wasmSimd,omitempty"`
	WasmSIMDIntegrity string `json:"wasmSimdIntegrity,omitempty"`
	WasmExec          string `json:"wasmExec"`
	Loader            string `json:"loader"`
	SymMap            string `json:"symMap,omitempty"`
}

// Default returns a Config populated with canonical v1.0 defaults.
func Default() Config {
	return Config{
		SchemaVersion: SchemaVersionV1,
		App: AppConfig{
			ServerPkg: "./cmd/server",
			ClientPkg: "./cmd/client",
			PublicDir: "./public",
			OutDir:    "./dist",
		},
		Targets: TargetsConfig{
			Routes:      "ui/app.go",
			RPC:         "shared/rpc.go",
			RPCHandlers: "cmd/server/main.go",
			Theme:       "ui/theme.go",
		},
		Dev: DevConfig{
			Addr:          "127.0.0.1:3000",
			DebounceMs:    100,
			HotReload:     true,
			MCP:           true,
			StateSnapshot: true,
		},
		Build: BuildConfig{
			Compiler: "go",
			TinyGo: TinyGoConfig{
				Opt:       "z",
				Scheduler: "asyncify",
				Panic:     "print",
			},
			WasmOpt:  "auto",
			Compress: []string{"br", "gz"},
		},
		Features: FeaturesConfig{
			SSRMode:           "stream",
			PreWasmStreamSwap: false,
			PWA:               false,
			ViewTransitions:   true,
			HashMode:          false,
			Parallel: ParallelConfig{
				MaxWorkers:  0,
				WarmWorkers: 0,
			},
		},
		Security: SecurityConfig{
			StrictCSP:            true,
			CrossOriginIsolation: "off",
			TrustedOrigins:       []string{},
			MaxRPCBodyBytes:      1048576,
		},
		Budgets: BudgetsConfig{
			MaxWasmRawBytes:    3145728,
			MaxWasmBrotliBytes: 768000,
			MaxStartupMs:       500,
		},
	}
}

// Load reads and validates a single fw.json file, overlaying onto Default().
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}
	if err := decodeSingleJSONObject(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %q: %w", path, err)
	}
	if err := Validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// LoadProject loads config following precedence:
// explicitPath / FW_CONFIG_PATH > ./fw.json > ~/.fw/config.json > Default,
// then applies FW_* environment variable overrides and validates.
func LoadProject(projectDir, explicitPath string) (Config, error) {
	return LoadWithEnv(projectDir, explicitPath, os.LookupEnv)
}

// LoadWithEnv is the testable form of LoadProject accepting a custom env lookup.
func LoadWithEnv(projectDir, explicitPath string, lookupEnv func(string) (string, bool)) (Config, error) {
	cfg := Default()

	// 1. User global config (~/.fw/config.json) if present.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		globalPath := filepath.Join(home, ".fw", "config.json")
		if _, statErr := os.Stat(globalPath); statErr == nil {
			if err := mergeJSONFile(globalPath, &cfg); err != nil {
				return Config{}, err
			}
		}
	}

	// 2. Project fw.json or FW_CONFIG_PATH or explicitPath.
	cfgPath := explicitPath
	if cfgPath == "" {
		if envPath, ok := lookupEnv("FW_CONFIG_PATH"); ok && envPath != "" {
			cfgPath = envPath
		}
	}
	if cfgPath == "" && projectDir != "" {
		candidate := filepath.Join(projectDir, "fw.json")
		if _, err := os.Stat(candidate); err == nil {
			cfgPath = candidate
		}
	}
	if cfgPath != "" {
		if err := mergeJSONFile(cfgPath, &cfg); err != nil {
			return Config{}, err
		}
	}

	// 3. Apply FW_* environment variable overrides.
	if err := applyEnvOverrides(&cfg, lookupEnv); err != nil {
		return Config{}, err
	}

	if err := Validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func mergeJSONFile(path string, cfg *Config) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config %q: %w", path, err)
	}
	if err := decodeSingleJSONObject(data, cfg); err != nil {
		return fmt.Errorf("parse config %q: %w", path, err)
	}
	return nil
}

func applyEnvOverrides(cfg *Config, lookupEnv func(string) (string, bool)) error {
	if v, ok := lookupEnv("FW_SERVER_PKG"); ok && v != "" {
		cfg.App.ServerPkg = v
	}
	if v, ok := lookupEnv("FW_CLIENT_PKG"); ok && v != "" {
		cfg.App.ClientPkg = v
	}
	if v, ok := lookupEnv("FW_PUBLIC_DIR"); ok && v != "" {
		cfg.App.PublicDir = v
	}
	if v, ok := lookupEnv("FW_OUT_DIR"); ok && v != "" {
		cfg.App.OutDir = v
	}
	if v, ok := lookupEnv("FW_DEV_ADDR"); ok && v != "" {
		cfg.Dev.Addr = v
	}
	if v, ok := lookupEnv("FW_DEV_DEBOUNCE_MS"); ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid FW_DEV_DEBOUNCE_MS %q: %w", v, err)
		}
		cfg.Dev.DebounceMs = n
	}
	if v, ok := lookupEnv("FW_DEV_HOT_RELOAD"); ok && v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid FW_DEV_HOT_RELOAD %q: %w", v, err)
		}
		cfg.Dev.HotReload = b
	}
	if v, ok := lookupEnv("FW_DEV_MCP"); ok && v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid FW_DEV_MCP %q: %w", v, err)
		}
		cfg.Dev.MCP = b
	}
	if v, ok := lookupEnv("FW_DEV_STATE_SNAPSHOT"); ok && v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid FW_DEV_STATE_SNAPSHOT %q: %w", v, err)
		}
		cfg.Dev.StateSnapshot = b
	}
	if v, ok := lookupEnv("FW_BUILD_COMPILER"); ok && v != "" {
		cfg.Build.Compiler = v
	}
	if v, ok := lookupEnv("FW_BUILD_WASM_OPT"); ok && v != "" {
		cfg.Build.WasmOpt = v
	}
	if v, ok := lookupEnv("FW_BUILD_SIMD"); ok && v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid FW_BUILD_SIMD %q: %w", v, err)
		}
		cfg.Build.SIMD = b
	}
	if v, ok := lookupEnv("FW_BUILD_EXPERIMENTAL"); ok && v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid FW_BUILD_EXPERIMENTAL %q: %w", v, err)
		}
		cfg.Build.Experimental = b
	}
	if v, ok := lookupEnv("FW_BUILD_COMPRESS"); ok && v != "" {
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
		cfg.Build.Compress = out
	}
	if v, ok := lookupEnv("FW_SSR_MODE"); ok && v != "" {
		cfg.Features.SSRMode = v
	}
	if v, ok := lookupEnv("FW_HASH_MODE"); ok && v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid FW_HASH_MODE %q: %w", v, err)
		}
		cfg.Features.HashMode = b
	}
	if v, ok := lookupEnv("FW_VIEW_TRANSITIONS"); ok && v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid FW_VIEW_TRANSITIONS %q: %w", v, err)
		}
		cfg.Features.ViewTransitions = b
	}
	if v, ok := lookupEnv("FW_PWA"); ok && v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid FW_PWA %q: %w", v, err)
		}
		cfg.Features.PWA = b
	}
	if v, ok := lookupEnv("FW_STRICT_CSP"); ok && v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid FW_STRICT_CSP %q: %w", v, err)
		}
		cfg.Security.StrictCSP = b
	}
	if v, ok := lookupEnv("FW_CROSS_ORIGIN_ISOLATION"); ok && v != "" {
		cfg.Security.CrossOriginIsolation = v
	}
	if v, ok := lookupEnv("FW_MAX_RPC_BODY_BYTES"); ok && v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid FW_MAX_RPC_BODY_BYTES %q: %w", v, err)
		}
		cfg.Security.MaxRPCBodyBytes = n
	}
	return nil
}

// Save validates and atomically writes cfg to path.
func Save(path string, cfg Config) error {
	if err := Validate(cfg); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data, 0o644)
}

// Revision returns a deterministic sha256 revision string for cfg.
func Revision(cfg Config) string {
	data, _ := json.Marshal(cfg)
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Validate checks all fw.json invariants, enums, mutual exclusions, and flag safety.
func Validate(cfg Config) error {
	if cfg.SchemaVersion != SchemaVersionV1 {
		return fmt.Errorf("unsupported schemaVersion %d (want %d)", cfg.SchemaVersion, SchemaVersionV1)
	}
	switch cfg.Features.SSRMode {
	case "stream", "buffered", "csr":
	default:
		return fmt.Errorf("invalid features.ssrMode %q (want stream, buffered, or csr)", cfg.Features.SSRMode)
	}
	if cfg.Features.HashMode && cfg.Features.SSRMode != "csr" {
		return errors.New("features.hashMode=true requires features.ssrMode=\"csr\"")
	}
	switch cfg.Security.CrossOriginIsolation {
	case "off", "credentialless", "require-corp":
	default:
		return fmt.Errorf("invalid security.crossOriginIsolation %q (want off, credentialless, or require-corp)", cfg.Security.CrossOriginIsolation)
	}
	switch cfg.Build.Compiler {
	case "go", "tinygo":
	default:
		return fmt.Errorf("invalid build.compiler %q (want go or tinygo)", cfg.Build.Compiler)
	}
	switch cfg.Build.WasmOpt {
	case "auto", "on", "off":
	default:
		return fmt.Errorf("invalid build.wasmOpt %q (want auto, on, or off)", cfg.Build.WasmOpt)
	}
	switch cfg.Build.TinyGo.Opt {
	case "", "z", "s", "0", "1", "2":
	default:
		return fmt.Errorf("invalid build.tinygo.opt %q", cfg.Build.TinyGo.Opt)
	}
	switch cfg.Build.TinyGo.Scheduler {
	case "", "asyncify", "none", "tasks":
	default:
		return fmt.Errorf("invalid build.tinygo.scheduler %q", cfg.Build.TinyGo.Scheduler)
	}
	switch cfg.Build.TinyGo.Panic {
	case "", "print", "trap":
	default:
		return fmt.Errorf("invalid build.tinygo.panic %q", cfg.Build.TinyGo.Panic)
	}
	for _, c := range cfg.Build.Compress {
		switch c {
		case "br", "gz", "zst":
		default:
			return fmt.Errorf("invalid build.compress algorithm %q (want br, gz, or zst)", c)
		}
	}
	if cfg.Dev.DebounceMs < 0 {
		return fmt.Errorf("dev.debounceMs must be >= 0 (got %d)", cfg.Dev.DebounceMs)
	}
	if cfg.Dev.MaxBrowsers < 0 {
		return fmt.Errorf("dev.maxBrowsers must be >= 0 (got %d)", cfg.Dev.MaxBrowsers)
	}
	if cfg.Security.MaxRPCBodyBytes < 0 {
		return fmt.Errorf("security.maxRPCBodyBytes must be >= 0 (got %d)", cfg.Security.MaxRPCBodyBytes)
	}
	if cfg.Features.Parallel.MaxWorkers < 0 || cfg.Features.Parallel.WarmWorkers < 0 {
		return errors.New("features.parallel worker counts must be >= 0")
	}
	if cfg.Budgets.MaxWasmRawBytes < 0 {
		return fmt.Errorf("budgets.maxWasmRawBytes must be >= 0 (got %d)", cfg.Budgets.MaxWasmRawBytes)
	}
	if cfg.Budgets.MaxWasmBrotliBytes < 0 {
		return fmt.Errorf("budgets.maxWasmBrotliBytes must be >= 0 (got %d)", cfg.Budgets.MaxWasmBrotliBytes)
	}
	if cfg.Budgets.MaxStartupMs < 0 {
		return fmt.Errorf("budgets.maxStartupMs must be >= 0 (got %d)", cfg.Budgets.MaxStartupMs)
	}
	for route, limit := range cfg.Budgets.RouteBudgets {
		if err := ValidateRouteBudgetKey(route); err != nil {
			return fmt.Errorf("invalid budgets.routeBudgets key %q: %w", route, err)
		}
		if limit < 0 {
			return fmt.Errorf("budgets.routeBudgets[%q] must be >= 0 (got %d)", route, limit)
		}
	}
	if err := ValidatePackagePath(cfg.App.ServerPkg); err != nil {
		return fmt.Errorf("invalid app.serverPkg: %w", err)
	}
	if err := ValidatePackagePath(cfg.App.ClientPkg); err != nil {
		return fmt.Errorf("invalid app.clientPkg: %w", err)
	}
	if err := ValidateRelativeDir("app.publicDir", cfg.App.PublicDir); err != nil {
		return err
	}
	if err := ValidateRelativeDir("app.outDir", cfg.App.OutDir); err != nil {
		return err
	}
	for _, target := range []struct {
		field string
		val   string
	}{
		{"targets.routes", cfg.Targets.Routes},
		{"targets.rpc", cfg.Targets.RPC},
		{"targets.rpcHandlers", cfg.Targets.RPCHandlers},
		{"targets.theme", cfg.Targets.Theme},
	} {
		if target.val == "" {
			continue
		}
		if err := ValidateRelativeDir(target.field, target.val); err != nil {
			return err
		}
		for _, seg := range strings.Split(strings.ReplaceAll(target.val, "\\", "/"), "/") {
			if seg == ".." {
				return fmt.Errorf("%s %q contains forbidden '..' segment", target.field, target.val)
			}
		}
	}
	if err := ValidateBuildFlags(cfg.Build.Flags); err != nil {
		return err
	}
	if cfg.Images != nil {
		if err := validateImagesConfig(*cfg.Images); err != nil {
			return err
		}
	}
	return nil
}

// validateImagesConfig checks the images section: known formats and quality
// keys, sane widths and limits, and paths that stay inside the project.
func validateImagesConfig(c ImagesConfig) error {
	if c.Dir != "" {
		if err := ValidateRelativeDir("images.dir", c.Dir); err != nil {
			return err
		}
	}
	if len(c.Widths) > 16 {
		return fmt.Errorf("images.widths lists %d widths (max 16)", len(c.Widths))
	}
	for _, w := range c.Widths {
		if w <= 0 || w > 20000 {
			return fmt.Errorf("images.widths entry %d must be between 1 and 20000", w)
		}
	}
	seen := map[string]bool{}
	for _, f := range c.Formats {
		switch f {
		case "avif", "webp":
		default:
			return fmt.Errorf("images.formats entry %q is not supported (want avif or webp; the jpeg or png fallback is always built)", f)
		}
		if seen[f] {
			return fmt.Errorf("images.formats lists %q twice", f)
		}
		seen[f] = true
	}
	for k, q := range c.Quality {
		switch k {
		case "jpeg", "webp", "avif":
		default:
			return fmt.Errorf("images.quality key %q is not supported (want jpeg, webp or avif)", k)
		}
		if q < 1 || q > 100 {
			return fmt.Errorf("images.quality[%q] must be between 1 and 100 (got %d)", k, q)
		}
	}
	if c.MaxPixels < 0 {
		return fmt.Errorf("images.maxPixels must be >= 0 (got %d)", c.MaxPixels)
	}
	if c.Manifest != "" {
		if err := ValidateRelativeDir("images.manifest", c.Manifest); err != nil {
			return err
		}
		if !strings.HasSuffix(c.Manifest, ".json") {
			return fmt.Errorf("images.manifest %q must name a .json file", c.Manifest)
		}
	}
	return nil
}

// ValidatePackagePath rejects empty strings, leading '-' flags (such as -toolexec),
// '..' path segments, NUL/control bytes, and shell/whitespace characters.
func ValidatePackagePath(pkg string) error {
	if pkg == "" {
		return errors.New("package path cannot be empty")
	}
	if strings.HasPrefix(pkg, "-") {
		return fmt.Errorf("package path %q cannot start with '-' (flag injection blocked)", pkg)
	}
	for _, r := range pkg {
		if r == 0 || r < 0x20 || r == 0x7f {
			return fmt.Errorf("package path %q contains forbidden control bytes", pkg)
		}
		if unicode.IsSpace(r) {
			return fmt.Errorf("package path %q contains forbidden whitespace", pkg)
		}
	}
	if strings.ContainsAny(pkg, ";&|`$()<>'\"\\*?!{}[]~#") {
		return fmt.Errorf("package path %q contains forbidden shell characters", pkg)
	}
	for _, seg := range strings.Split(pkg, "/") {
		if seg == ".." {
			return fmt.Errorf("package path %q contains forbidden '..' segment", pkg)
		}
	}
	return nil
}

// ValidateRouteBudgetKey ensures a per-route size budget key is a safe route name
// (e.g. "admin", "/checkout", "settings/profile", or wildcard "*") or relative .wasm path
// without control bytes, flag prefixes, shell metacharacters, or path traversal.
func ValidateRouteBudgetKey(route string) error {
	trimmed := strings.TrimSpace(route)
	if trimmed == "" {
		return errors.New("route budget key cannot be empty")
	}
	if route == "*" {
		return nil
	}
	if strings.HasPrefix(trimmed, "-") {
		return fmt.Errorf("route budget key %q cannot start with '-'", route)
	}
	for _, r := range route {
		if r == 0 || r < 0x20 || r == 0x7f {
			return fmt.Errorf("route budget key %q contains forbidden control bytes", route)
		}
		if unicode.IsSpace(r) {
			return fmt.Errorf("route budget key %q contains forbidden whitespace", route)
		}
	}
	if hasDriveLetter(route) || filepath.VolumeName(route) != "" || strings.ContainsRune(route, '\\') {
		return fmt.Errorf("route budget key %q must not contain drive letters or backslashes", route)
	}
	if strings.ContainsAny(route, ";&|`$()<>'\"?!{}[]~#") {
		return fmt.Errorf("route budget key %q contains forbidden characters", route)
	}
	for _, seg := range strings.Split(route, "/") {
		if seg == ".." {
			return fmt.Errorf("route budget key %q contains forbidden '..' segment", route)
		}
	}
	return nil
}

// ValidateRelativeDir ensures a configured directory stays a relative path inside the project root.
func ValidateRelativeDir(field, dir string) error {
	if dir == "" {
		return fmt.Errorf("%s cannot be empty", field)
	}
	for _, r := range dir {
		if r == 0 || r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s %q contains forbidden control bytes", field, dir)
		}
	}
	if filepath.IsAbs(dir) || filepath.VolumeName(dir) != "" || strings.HasPrefix(dir, "/") || strings.HasPrefix(dir, "\\") {
		return fmt.Errorf("%s %q must be a relative path inside the project root", field, dir)
	}
	cleaned := path.Clean(strings.ReplaceAll(dir, "\\", "/"))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("%s %q escapes project root", field, dir)
	}
	return nil
}

// ValidateBuildFlags enforces a strict allowlist on user/MCP-supplied build flags,
// blocking -toolexec, shell metacharacters, and path traversal.
func ValidateBuildFlags(flags []string) error {
	for _, f := range flags {
		if f == "" {
			return errors.New("empty build flag is not allowed")
		}
		if strings.ContainsAny(f, ";&|`$()<>\n\r") {
			return fmt.Errorf("build flag %q contains forbidden shell metacharacters", f)
		}
		if strings.Contains(f, "..") {
			return fmt.Errorf("build flag %q contains forbidden path traversal", f)
		}
		lower := strings.ToLower(f)
		if strings.HasPrefix(lower, "-toolexec") || strings.HasPrefix(lower, "--toolexec") {
			return fmt.Errorf("build flag %q is forbidden (-toolexec is blocked)", f)
		}
		if !isAllowedFlag(f) {
			return fmt.Errorf("build flag %q is not in the safe allowlist", f)
		}
	}
	return nil
}

func isAllowedFlag(f string) bool {
	allowedExact := map[string]bool{
		"-trimpath": true,
		"-race":     true,
		"-v":        true,
		"-no-debug": true,
		"-a":        true,
	}
	if allowedExact[f] {
		return true
	}
	allowedPrefixes := []string{
		"-tags=",
		"-ldflags=",
		"-opt=",
		"-scheduler=",
		"-panic=",
		"-target=",
		"-gcflags=",
	}
	for _, p := range allowedPrefixes {
		if strings.HasPrefix(f, p) {
			// Ensure -ldflags/-gcflags do not smuggle -extld or arbitrary binaries.
			if p == "-ldflags=" || p == "-gcflags=" {
				val := strings.TrimPrefix(f, p)
				if strings.Contains(val, "-extld") || strings.Contains(val, "-toolexec") {
					return false
				}
			}
			return true
		}
	}
	return false
}

// EmitManifest writes fw-manifest.json into outDir using os.Root confinement.
func EmitManifest(outDir string, m Manifest) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create outDir %q: %w", outDir, err)
	}
	root, err := os.OpenRoot(outDir)
	if err != nil {
		return fmt.Errorf("open root %q: %w", outDir, err)
	}
	defer root.Close()

	if m.SchemaVersion == 0 {
		m.SchemaVersion = SchemaVersionV1
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	data = append(data, '\n')

	f, err := root.OpenFile("fw-manifest.json", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("open fw-manifest.json: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write fw-manifest.json: %w", err)
	}
	return f.Close()
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".fw-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// decodeSingleJSONObject decodes data into v, rejecting unknown fields and any
// non-whitespace content after the first JSON value. json.Decoder.More is not
// used for the trailing check: it reports false for a stray closing bracket.
func decodeSingleJSONObject(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected data after the JSON object")
	}
	return nil
}

// hasDriveLetter reports whether s starts with an ASCII letter and a colon.
// It is OS independent so a config written on Windows fails the same way on
// Linux, where filepath.VolumeName finds no volume.
func hasDriveLetter(s string) bool {
	if len(s) < 2 || s[1] != ':' {
		return false
	}
	c := s[0] | 0x20
	return c >= 'a' && c <= 'z'
}
