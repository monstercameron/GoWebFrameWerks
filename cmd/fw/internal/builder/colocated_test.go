package builder

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanAndExtractColocatedAssets(t *testing.T) {
	root := t.TempDir()

	writeTestFile(t, filepath.Join(root, "components", "sortable.go"), `package components

//fw:js name=sortable
const sortableHook = `+"`"+`export function mount(el) { el.dataset.ready = "1"; }`+"`"+`

const (
	//fw:css
	CardStyle = ".card { display: grid; gap: 1rem; }"

	//fw:js name=tooltip
	tooltipJS = "export const tooltip = true;"

	ignoredConst = "not extracted"
)
`)

	// Hygiene: skip test files, vendor, and future Go build constraints.
	writeTestFile(t, filepath.Join(root, "components", "sortable_test.go"), `package components
//fw:js name=skip-test
const skipTest = "bad"
`)
	writeTestFile(t, filepath.Join(root, "exp", "go199.go"), "//go:build go1.99\npackage exp\ninvalid syntax\n")

	outDir := filepath.Join(root, "dist")
	assets, err := ExtractColocatedAssets(root, outDir)
	if err != nil {
		t.Fatalf("ExtractColocatedAssets failed: %v", err)
	}
	if len(assets) != 3 {
		t.Fatalf("got %d assets (%+v), want 3", len(assets), assets)
	}

	byName := make(map[string]ColocatedAsset, len(assets))
	for _, a := range assets {
		byName[a.Name] = a
	}

	sortable, ok := byName["sortable"]
	if !ok {
		t.Fatalf("missing sortable asset in %+v", assets)
	}
	sum := sha256.Sum256([]byte(sortable.Content))
	wantHash8 := hex.EncodeToString(sum[:])[:8]
	if sortable.Hash != wantHash8 {
		t.Errorf("sortable.Hash = %q, want %q", sortable.Hash, wantHash8)
	}
	wantOut := "_fw/colocated/sortable." + wantHash8 + ".js"
	if sortable.OutFile != wantOut {
		t.Errorf("sortable.OutFile = %q, want %q", sortable.OutFile, wantOut)
	}
	if sortable.SRI != sriSHA384([]byte(sortable.Content)) {
		t.Errorf("sortable.SRI mismatch: got %q", sortable.SRI)
	}

	diskBytes, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(sortable.OutFile)))
	if err != nil {
		t.Fatalf("read extracted file: %v", err)
	}
	if string(diskBytes) != sortable.Content {
		t.Errorf("extracted file content mismatch: got %q, want %q", string(diskBytes), sortable.Content)
	}

	card, ok := byName["card-style"]
	if !ok || card.Kind != "css" || !strings.HasSuffix(card.OutFile, ".css") {
		t.Fatalf("unexpected card-style asset: %+v", card)
	}

	manifestPath := filepath.Join(outDir, "_fw", "colocated", "manifest.json")
	manifestRaw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	if strings.Contains(string(manifestRaw), "display: grid") {
		t.Errorf("manifest.json should not embed raw asset content:\n%s", string(manifestRaw))
	}
	var manifest ColocatedAssetManifest
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if manifest.Version != 1 || len(manifest.Assets) != 3 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
}

func TestExtractColocatedAssetsEmpty(t *testing.T) {
	root := t.TempDir()
	outDir := filepath.Join(root, "dist")
	assets, err := ExtractColocatedAssets(root, outDir)
	if err != nil {
		t.Fatalf("ExtractColocatedAssets empty failed: %v", err)
	}
	if len(assets) != 0 {
		t.Fatalf("expected 0 assets, got %d", len(assets))
	}
	raw, err := os.ReadFile(filepath.Join(outDir, "_fw", "colocated", "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	if !strings.Contains(string(raw), `"assets": []`) {
		t.Fatalf("expected empty JSON array, got:\n%s", string(raw))
	}
}
