package builder

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// PPROptions configures Partial Pre-Rendering (PPR) shell extraction during `fw export --ppr`.
type PPROptions struct {
	Enabled      bool   `json:"enabled"`
	ManifestName string `json:"manifestName,omitempty"`
}

// PPRHole describes a dynamic streaming hole extracted from pre-rendered HTML.
type PPRHole struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Fallback string `json:"fallback,omitempty"`
}

// PPRRouteEntry records the static shell path, integrity hash, and hole names for a route.
type PPRRouteEntry struct {
	Route     string   `json:"route"`
	ShellPath string   `json:"shellPath"`
	SHA256    string   `json:"sha256"`
	Holes     []string `json:"holes"`
}

// PPRManifest is written to `ppr-manifest.json` by WritePPRExport.
type PPRManifest struct {
	Version int                      `json:"version"`
	Routes  map[string]PPRRouteEntry `json:"routes"`
}

var (
	rePPRHoleStart      = regexp.MustCompile(`<!--\s*fw:ppr:hole\s+name="([^"]+)"\s*-->`)
	rePPRHoleEnd        = regexp.MustCompile(`<!--\s*/fw:ppr:hole\s*-->`)
	reSuspenseHoleStart = regexp.MustCompile(`<!--\s*fw:suspense:start\s+id="([^"]+)"\s*-->`)
	reSuspenseHoleEnd   = regexp.MustCompile(`<!--\s*fw:suspense:end\s*-->`)
	rePPRSlotMarker     = regexp.MustCompile(`<!--\s*fw:ppr:slot\s+name="([^"]+)"\s*-->`)
)

// BuildPPRShell extracts dynamic streaming holes from pre-rendered HTML:
//   - `<!--fw:ppr:hole name="stats"-->...<!--/fw:ppr:hole-->`
//   - `<!--fw:suspense:start id="feed"-->...<!--fw:suspense:end-->`
//
// Each matched hole is replaced with a `<!--fw:ppr:slot name="<name>"-->` marker
// in the returned static shell, and its metadata and stripped fallback content
// are returned in document order.
func BuildPPRShell(html string) (shellHTML string, holes []PPRHole) {
	if html == "" {
		return "", nil
	}

	var out strings.Builder
	rest := html
	for len(rest) > 0 {
		pprLoc := rePPRHoleStart.FindStringSubmatchIndex(rest)
		susLoc := reSuspenseHoleStart.FindStringSubmatchIndex(rest)

		if pprLoc == nil && susLoc == nil {
			out.WriteString(rest)
			break
		}

		usePPR := false
		var startLoc []int
		if pprLoc != nil && (susLoc == nil || pprLoc[0] < susLoc[0]) {
			usePPR = true
			startLoc = pprLoc
		} else {
			startLoc = susLoc
		}

		out.WriteString(rest[:startLoc[0]])
		name := rest[startLoc[2]:startLoc[3]]
		afterOpen := rest[startLoc[1]:]

		var endLoc []int
		kind := "ppr"
		if usePPR {
			endLoc = rePPRHoleEnd.FindStringIndex(afterOpen)
		} else {
			kind = "suspense"
			endLoc = reSuspenseHoleEnd.FindStringIndex(afterOpen)
		}

		if endLoc == nil {
			// Unclosed marker: preserve verbatim and stop scanning this opening tag.
			out.WriteString(rest[startLoc[0]:startLoc[1]])
			rest = afterOpen
			continue
		}

		fallback := afterOpen[:endLoc[0]]
		holes = append(holes, PPRHole{
			Name:     name,
			Kind:     kind,
			Fallback: fallback,
		})
		fmt.Fprintf(&out, `<!--fw:ppr:slot name="%s"-->`, name)
		rest = afterOpen[endLoc[1]:]
	}

	return out.String(), holes
}

// WritePPRExport extracts static PPR shells for each route HTML entry, writes
// each shell under `<outDir>/_fw/ppr/`, and writes `<outDir>/ppr-manifest.json`
// containing each route's static shell path, SHA-256 hash, and hole names.
func WritePPRExport(outDir string, routes map[string]string) (*PPRManifest, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("create PPR outDir: %w", err)
	}
	root, err := os.OpenRoot(outDir)
	if err != nil {
		return nil, fmt.Errorf("open PPR outDir root: %w", err)
	}
	defer root.Close()

	manifest := &PPRManifest{
		Version: 1,
		Routes:  make(map[string]PPRRouteEntry, len(routes)),
	}

	routeKeys := make([]string, 0, len(routes))
	for r := range routes {
		routeKeys = append(routeKeys, r)
	}
	sort.Strings(routeKeys)

	for _, route := range routeKeys {
		shellHTML, holes := BuildPPRShell(routes[route])
		shellRel, err := pprShellRelPath(route)
		if err != nil {
			return nil, fmt.Errorf("invalid PPR route %q: %w", route, err)
		}

		shellBytes := []byte(shellHTML)
		if err := writeRootFile(root, shellRel, shellBytes); err != nil {
			return nil, fmt.Errorf("write PPR shell %q: %w", shellRel, err)
		}

		sum := sha256.Sum256(shellBytes)
		holeNames := make([]string, len(holes))
		for i, h := range holes {
			holeNames[i] = h.Name
		}

		manifest.Routes[route] = PPRRouteEntry{
			Route:     route,
			ShellPath: shellRel,
			SHA256:    hex.EncodeToString(sum[:]),
			Holes:     holeNames,
		}
	}

	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal ppr-manifest.json: %w", err)
	}
	rawManifest = append(rawManifest, '\n')
	if err := writeRootFile(root, "ppr-manifest.json", rawManifest); err != nil {
		return nil, fmt.Errorf("write ppr-manifest.json: %w", err)
	}

	return manifest, nil
}

// StreamPPR writes the static shellHTML to w incrementally, flushing each static
// prefix immediately (0ms TTFB when w implements Flush()), and replaces each
// `<!--fw:ppr:slot name="..."-->` marker with the result of resolveHole(name).
func StreamPPR(w io.Writer, shellHTML string, resolveHole func(name string) string) error {
	if w == nil {
		return fmt.Errorf("StreamPPR: nil writer")
	}
	flusher, hasFlusher := w.(interface{ Flush() })

	rest := shellHTML
	for {
		loc := rePPRSlotMarker.FindStringSubmatchIndex(rest)
		if loc == nil {
			if rest != "" {
				if _, err := io.WriteString(w, rest); err != nil {
					return err
				}
				if hasFlusher {
					flusher.Flush()
				}
			}
			return nil
		}

		// Stream the static prefix before resolving the dynamic hole.
		if loc[0] > 0 {
			if _, err := io.WriteString(w, rest[:loc[0]]); err != nil {
				return err
			}
			if hasFlusher {
				flusher.Flush()
			}
		}

		name := rest[loc[2]:loc[3]]
		if resolveHole != nil {
			if chunk := resolveHole(name); chunk != "" {
				if _, err := io.WriteString(w, chunk); err != nil {
					return err
				}
				if hasFlusher {
					flusher.Flush()
				}
			}
		}

		rest = rest[loc[1]:]
	}
}

func pprShellRelPath(route string) (string, error) {
	if strings.ContainsRune(route, 0) || strings.Contains(route, `\`) {
		return "", fmt.Errorf("illegal path character")
	}
	trimmed := strings.TrimSpace(route)
	trimmed = strings.TrimPrefix(trimmed, "/")
	trimmed = strings.TrimSuffix(trimmed, "/")
	if trimmed == "" || trimmed == "index" || trimmed == "index.html" {
		return "_fw/ppr/index.shell.html", nil
	}
	trimmed = strings.TrimSuffix(trimmed, ".html")
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == "" || strings.HasPrefix(cleaned, "..") || strings.Contains("/"+cleaned+"/", "/../") {
		return "", fmt.Errorf("route escapes export root")
	}
	return "_fw/ppr/" + cleaned + ".shell.html", nil
}

// CollectExportedHTMLRoutes scans outDir for exported `.html` files (excluding
// `_fw/ppr/` and symlinks) and returns a map of normalized route path -> HTML content.
func CollectExportedHTMLRoutes(outDir string) (map[string]string, error) {
	routes := make(map[string]string)
	err := filepath.WalkDir(outDir, func(fullPath string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(outDir, fullPath)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if d.IsDir() {
			if relSlash == "_fw/ppr" || relSlash == "_fw/assets" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".html") {
			return nil
		}
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			return err
		}
		route := htmlRelPathToRoute(relSlash)
		routes[route] = string(raw)
		return nil
	})
	return routes, err
}

func htmlRelPathToRoute(relSlash string) string {
	trimmed := strings.TrimPrefix(relSlash, "/")
	// The file scan matches ".html" case-insensitively, so the route must strip
	// the extension the same way; Page.HTML is the route /Page.
	if len(trimmed) >= len(".html") && strings.EqualFold(trimmed[len(trimmed)-len(".html"):], ".html") {
		trimmed = trimmed[:len(trimmed)-len(".html")]
	}
	switch {
	case strings.EqualFold(trimmed, "index"):
		return "/"
	case len(trimmed) > len("/index") && strings.EqualFold(trimmed[len(trimmed)-len("/index"):], "/index"):
		return "/" + trimmed[:len(trimmed)-len("/index")]
	default:
		return "/" + trimmed
	}
}
