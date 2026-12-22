package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const generateContract = `package shared

import "github.com/monstercameron/GoWebFrameWerks/rpc"

type Item struct {
	Name   string ` + "`json:\"name\"`" + `
	Count  int
	Secret string
}

var Registry = rpc.NewRegistry()
var Add = rpc.Action[Item, Item](Registry, "item.add")
`

const generateChosen = `{"contract":"shared","ui":"ui",
  "forms":[{"type":"Item","fields":[{"name":"Name"}]}],
  "tables":[{"type":"Item","columns":[{"name":"Name"},{"name":"Count"}]}],
  "tools":[{"procedure":"item.add"}]}`

func generateProject(t *testing.T, selection string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"go.mod": "module example.com/app\n", "shared/item.go": generateContract, "ui/app.go": "package views\n", GenerateSelectionFile: selection,
	} {
		writeProjectFile(t, dir, name, content)
	}
	return dir
}

func writeProjectFile(t *testing.T, dir, name, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readProjectFile(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestGenerateFeedWritesOnlyTheSelection(t *testing.T) {
	dir := generateProject(t, generateChosen)
	result, err := GenerateFeed(dir, false)
	if err != nil || len(result.Written) != 2 {
		t.Fatalf("GenerateFeed = %+v, %v", result, err)
	}
	views := readProjectFile(t, dir, "ui/fw_gen.go")
	for _, want := range []string{"package views", "func ItemForm(", "func ItemTable(", "strconv.Itoa(row.Count)"} {
		if !strings.Contains(views, want) {
			t.Errorf("ui/fw_gen.go lacks %q:\n%s", want, views)
		}
	}
	for _, unwanted := range []string{"Secret", "valueCount"} {
		if strings.Contains(views, unwanted) {
			t.Errorf("ui/fw_gen.go holds unselected %q", unwanted)
		}
	}
	if tools := readProjectFile(t, dir, "shared/fw_tools_gen.go"); !strings.Contains(tools, "Enabled: false") || strings.Contains(tools, "Enabled: true") {
		t.Errorf("tool examples are not disabled by default:\n%s", tools)
	}
	// A checkout that converts line endings is not a hand edit.
	writeProjectFile(t, dir, "ui/fw_gen.go", strings.ReplaceAll(views, "\n", "\r\n"))
	result, err = GenerateFeed(dir, false)
	if err != nil || len(result.Written) != 0 || len(result.Unchanged) != 2 {
		t.Fatalf("second GenerateFeed = %+v, %v; want no change", result, err)
	}
}

func TestGenerateFeedKeepsHandEdits(t *testing.T) {
	dir := generateProject(t, generateChosen)
	if _, err := GenerateFeed(dir, false); err != nil {
		t.Fatal(err)
	}
	edited := readProjectFile(t, dir, "ui/fw_gen.go") + "\n// mine\n"
	writeProjectFile(t, dir, "ui/fw_gen.go", edited)
	// The selection changes too, so both files would otherwise be rewritten.
	writeProjectFile(t, dir, GenerateSelectionFile, strings.Replace(generateChosen, `"item.add"`, `"item.add","enabled":true`, 1))
	before := readProjectFile(t, dir, "shared/fw_tools_gen.go")
	if _, err := GenerateFeed(dir, false); !errors.Is(err, ErrGeneratedEdited) {
		t.Fatalf("got %v, want ErrGeneratedEdited", err)
	}
	if readProjectFile(t, dir, "ui/fw_gen.go") != edited || readProjectFile(t, dir, "shared/fw_tools_gen.go") != before {
		t.Fatal("a refused run changed a file")
	}
	result, err := GenerateFeed(dir, true)
	if err != nil || len(result.Written) != 2 || strings.Contains(readProjectFile(t, dir, "ui/fw_gen.go"), "// mine") {
		t.Fatalf("forced GenerateFeed = %+v, %v", result, err)
	}
}

func TestGenerateFeedRemovesDeselectedFilesAndSparesOthers(t *testing.T) {
	dir := generateProject(t, generateChosen)
	if _, err := GenerateFeed(dir, false); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, dir, GenerateSelectionFile, `{"contract":"shared","ui":"ui"}`)
	result, err := GenerateFeed(dir, false)
	if err != nil || len(result.Removed) != 2 {
		t.Fatalf("GenerateFeed with an empty selection = %+v, %v", result, err)
	}
	writeProjectFile(t, dir, "ui/fw_gen.go", "package views\n")
	if _, err := GenerateFeed(dir, false); err != nil || readProjectFile(t, dir, "ui/fw_gen.go") != "package views\n" {
		t.Fatalf("a hand-written file with nothing selected was touched: %v", err)
	}
	writeProjectFile(t, dir, GenerateSelectionFile, generateChosen)
	if _, err := GenerateFeed(dir, false); !errors.Is(err, ErrGeneratedEdited) {
		t.Fatalf("got %v, want a hand-written file to be refused", err)
	}
}

func TestGenerateFeedRejectsBadSelections(t *testing.T) {
	for name, selection := range map[string]string{
		"unknown field":     strings.Replace(generateChosen, `{"name":"Count"}`, `{"name":"Total"}`, 1),
		"unknown type":      strings.Replace(generateChosen, `"type":"Item","fields"`, `"type":"Other","fields"`, 1),
		"unknown procedure": strings.Replace(generateChosen, "item.add", "item.drop", 1),
		"unknown key":       strings.Replace(generateChosen, `"ui":"ui"`, `"ui":"ui","all":true`, 1),
		"escaping path":     strings.Replace(generateChosen, `"ui":"ui"`, `"ui":"../ui"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			dir := generateProject(t, selection)
			if _, err := GenerateFeed(dir, false); err == nil {
				t.Fatal("GenerateFeed accepted the selection")
			}
			if _, err := os.Stat(filepath.Join(dir, "ui", "fw_gen.go")); err == nil {
				t.Error("a rejected selection wrote a file")
			}
		})
	}
}
