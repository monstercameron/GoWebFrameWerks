package builder

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ColocatedAsset describes a JS or CSS string literal extracted from a Go const
// annotated with //fw:js or //fw:css.
type ColocatedAsset struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"` // "js" or "css"
	Content    string `json:"-"`
	SourceFile string `json:"sourceFile"`
	Line       int    `json:"line"`
	Hash       string `json:"hash,omitempty"`
	OutFile    string `json:"outFile,omitempty"`
	SRI        string `json:"sri,omitempty"`
}

// ColocatedAssetManifest is written to _fw/colocated/manifest.json.
type ColocatedAssetManifest struct {
	Version int              `json:"version"`
	Assets  []ColocatedAsset `json:"assets"`
}

// ScanColocatedAssets walks rootDir and finds Go const string literals annotated
// with //fw:js or //fw:css (with optional name=<name>).
func ScanColocatedAssets(rootDir string) ([]ColocatedAsset, error) {
	if strings.TrimSpace(rootDir) == "" {
		return nil, fmt.Errorf("colocated scan: rootDir must not be empty")
	}
	fset := token.NewFileSet()
	var assets []ColocatedAsset

	err := walkGoFiles(rootDir, func(filePath string, src []byte) error {
		file, err := parser.ParseFile(fset, filePath, src, parser.ParseComments)
		if err != nil {
			return fmt.Errorf("colocated scan: parse %s: %w", filePath, err)
		}
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			genKind, genName := parseColocatedDirective(gd.Doc)
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				kind, name := parseColocatedDirective(vs.Doc)
				if kind == "" && genKind != "" && len(gd.Specs) == 1 {
					kind = genKind
					name = genName
				}
				if kind == "" {
					continue
				}
				for i, ident := range vs.Names {
					if i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					content, err := strconv.Unquote(lit.Value)
					if err != nil {
						return fmt.Errorf("colocated scan: unquote %s:%d: %w", filePath, fset.Position(lit.Pos()).Line, err)
					}
					assetName := name
					if assetName == "" {
						assetName = toKebabCase(ident.Name)
					}
					if len(vs.Names) > 1 && name != "" {
						assetName = name + "-" + toKebabCase(ident.Name)
					}
					if !isValidFWName(assetName) {
						return fmt.Errorf("colocated scan: invalid asset name %q in %s:%d", assetName, filePath, fset.Position(ident.Pos()).Line)
					}
					assets = append(assets, ColocatedAsset{
						Name:       assetName,
						Kind:       kind,
						Content:    content,
						SourceFile: filePath,
						Line:       fset.Position(ident.Pos()).Line,
					})
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(assets, func(i, j int) bool {
		if assets[i].Name != assets[j].Name {
			return assets[i].Name < assets[j].Name
		}
		if assets[i].Kind != assets[j].Kind {
			return assets[i].Kind < assets[j].Kind
		}
		if assets[i].SourceFile != assets[j].SourceFile {
			return assets[i].SourceFile < assets[j].SourceFile
		}
		return assets[i].Line < assets[j].Line
	})

	return assets, nil
}

func parseColocatedDirective(doc *ast.CommentGroup) (kind, name string) {
	if doc == nil {
		return "", ""
	}
	if ok, kv := parseFWDirective(doc, "js"); ok {
		return "js", kv["name"]
	}
	if ok, kv := parseFWDirective(doc, "css"); ok {
		return "css", kv["name"]
	}
	return "", ""
}

// ExtractColocatedAssets scans rootDir for //fw:js and //fw:css const string literals,
// writes content-hashed files to <outDir>/_fw/colocated/<name>.<hash8>.<ext>,
// computes sha384 SRI integrity hashes, and writes <outDir>/_fw/colocated/manifest.json.
func ExtractColocatedAssets(rootDir, outDir string) ([]ColocatedAsset, error) {
	if strings.TrimSpace(outDir) == "" {
		return nil, fmt.Errorf("colocated extract: outDir must not be empty")
	}
	assets, err := ScanColocatedAssets(rootDir)
	if err != nil {
		return nil, err
	}

	colocatedDir := filepath.Join(outDir, "_fw", "colocated")
	if err := os.MkdirAll(colocatedDir, 0o755); err != nil {
		return nil, fmt.Errorf("colocated extract: mkdir %s: %w", colocatedDir, err)
	}

	for i := range assets {
		if !isValidFWName(assets[i].Name) {
			return nil, fmt.Errorf("colocated extract: invalid asset name %q", assets[i].Name)
		}
		if assets[i].Kind != "js" && assets[i].Kind != "css" {
			return nil, fmt.Errorf("colocated extract: unsupported asset kind %q", assets[i].Kind)
		}
		data := []byte(assets[i].Content)
		sum := sha256.Sum256(data)
		hash8 := hex.EncodeToString(sum[:])[:8]
		fileName := fmt.Sprintf("%s.%s.%s", assets[i].Name, hash8, assets[i].Kind)
		diskPath := filepath.Join(colocatedDir, fileName)
		if filepath.Dir(diskPath) != colocatedDir {
			return nil, fmt.Errorf("colocated extract: refusing unsafe output path %q", fileName)
		}
		if err := os.WriteFile(diskPath, data, 0o644); err != nil {
			return nil, fmt.Errorf("colocated extract: write %s: %w", diskPath, err)
		}
		assets[i].Hash = hash8
		assets[i].OutFile = "_fw/colocated/" + fileName
		assets[i].SRI = sriSHA384(data)
	}

	manifest := ColocatedAssetManifest{
		Version: 1,
		Assets:  assets,
	}
	if manifest.Assets == nil {
		manifest.Assets = []ColocatedAsset{}
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("colocated extract: marshal manifest: %w", err)
	}
	raw = append(raw, '\n')
	manifestPath := filepath.Join(colocatedDir, "manifest.json")
	if err := os.WriteFile(manifestPath, raw, 0o644); err != nil {
		return nil, fmt.Errorf("colocated extract: write %s: %w", manifestPath, err)
	}

	return assets, nil
}
