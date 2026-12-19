package tools

import (
	"bytes"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// RecipeInfo describes a proven GoWebFrameWerks pattern recipe installable via
// `fw add <recipe>`.
type RecipeInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	DefaultDir  string `json:"defaultDir"`
}

// AddRecipeOptions configures scaffolding a pattern recipe into an existing
// project directory.
type AddRecipeOptions struct {
	Recipe  string `json:"recipe"`
	Name    string `json:"name,omitempty"`
	Dir     string `json:"dir,omitempty"`
	Package string `json:"package,omitempty"`
	Force   bool   `json:"force,omitempty"`
}

// AddRecipeResult reports the files written by RunAddRecipe.
type AddRecipeResult struct {
	Recipe  string   `json:"recipe"`
	Name    string   `json:"name"`
	Dir     string   `json:"dir"`
	Package string   `json:"package"`
	Files   []string `json:"files"`
}

const addUsageText = "usage: fw add [--name=<Entity>] [--dir=<rel/dir>] [--pkg=<pkg>] [--force] <recipe> [Name]"

// AvailableRecipes returns the sorted list of built-in GoWebFrameWerks recipes.
func AvailableRecipes() []RecipeInfo {
	return []RecipeInfo{
		{
			Name:        "crud-screen",
			Description: "Typed CRUD grid using virtual.DataGrid, sticky headers, rx.Selector, rx.CommandHistory (Mod+Z/Mod+Shift+Z), and h.BindCheckedFn.",
			DefaultDir:  "internal/ui",
		},
		{
			Name:        "dialog-form",
			Description: "Accessible modal form using a11y.NewDialog, InitialFocus, rx.Store + rx.Field lenses, validate.NewSchema, and h.Bind*To.",
			DefaultDir:  "internal/ui",
		},
		{
			Name:        "filtered-view",
			Description: "Large-list view using rx.NewDerivedList (immediate Deps + 150ms Throttle + slices.SortStableFunc), virtual.List, and h.TextMap.",
			DefaultDir:  "internal/ui",
		},
		{
			Name:        "synced-collection",
			Description: "Local-first collection using idb.OpenWithFallback, binary idb.RecordCodec, idb.NewCollection (PutMany/DeleteMany + BroadcastChannel).",
			DefaultDir:  "shared",
		},
	}
}

// ParseAddFlags parses CLI arguments for `fw add` without mutating global flag state.
func ParseAddFlags(args []string) (AddRecipeOptions, string) {
	var opts AddRecipeOptions
	var positional []string

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--force" || a == "-f":
			opts.Force = true
		case strings.HasPrefix(a, "--name="):
			opts.Name = strings.TrimPrefix(a, "--name=")
		case a == "--name":
			if i+1 >= len(args) {
				return opts, addUsageText
			}
			i++
			opts.Name = args[i]
		case strings.HasPrefix(a, "--dir="):
			opts.Dir = strings.TrimPrefix(a, "--dir=")
		case a == "--dir":
			if i+1 >= len(args) {
				return opts, addUsageText
			}
			i++
			opts.Dir = args[i]
		case strings.HasPrefix(a, "--pkg="):
			opts.Package = strings.TrimPrefix(a, "--pkg=")
		case a == "--pkg":
			if i+1 >= len(args) {
				return opts, addUsageText
			}
			i++
			opts.Package = args[i]
		case strings.HasPrefix(a, "--package="):
			opts.Package = strings.TrimPrefix(a, "--package=")
		case a == "--package":
			if i+1 >= len(args) {
				return opts, addUsageText
			}
			i++
			opts.Package = args[i]
		case strings.HasPrefix(a, "-"):
			return opts, addUsageText
		default:
			positional = append(positional, a)
		}
	}

	if len(positional) < 1 || len(positional) > 2 {
		return opts, addUsageText
	}
	opts.Recipe = strings.ToLower(strings.TrimSpace(positional[0]))
	if len(positional) == 2 {
		if opts.Name != "" {
			return opts, addUsageText
		}
		opts.Name = positional[1]
	}
	return opts, ""
}

// RunAddRecipe scaffolds a proven GoWebFrameWerks pattern recipe into an
// existing project directory. It rejects path traversal outside projectDir and
// refuses to overwrite existing files unless opts.Force is true.
func RunAddRecipe(projectDir string, opts AddRecipeOptions) (AddRecipeResult, error) {
	if strings.TrimSpace(projectDir) == "" {
		return AddRecipeResult{}, fmt.Errorf("project directory must not be empty")
	}
	absRoot, err := filepath.Abs(projectDir)
	if err != nil {
		return AddRecipeResult{}, fmt.Errorf("resolve project directory %q: %w", projectDir, err)
	}
	absRoot = filepath.Clean(absRoot)

	recipeName := strings.ToLower(strings.TrimSpace(opts.Recipe))
	info, ok := lookupRecipe(recipeName)
	if !ok {
		return AddRecipeResult{}, fmt.Errorf("unknown recipe %q (supported: crud-screen, dialog-form, filtered-view, synced-collection)", opts.Recipe)
	}

	rawDir := strings.TrimSpace(opts.Dir)
	if rawDir == "" {
		rawDir = info.DefaultDir
	}
	targetDir, relDir, err := resolveSafeTargetDir(absRoot, rawDir)
	if err != nil {
		return AddRecipeResult{}, err
	}

	typeName, varName, fileBase, err := normalizeRecipeEntityName(opts.Name)
	if err != nil {
		return AddRecipeResult{}, err
	}

	pkgName, err := resolvePackageName(opts.Package, targetDir)
	if err != nil {
		return AddRecipeResult{}, err
	}

	files, err := renderRecipeFiles(recipeName, pkgName, typeName, varName, fileBase)
	if err != nil {
		return AddRecipeResult{}, err
	}

	// Pre-flight overwrite check so we never leave a partially written recipe.
	type plannedFile struct {
		rel  string
		full string
		data []byte
	}
	planned := make([]plannedFile, 0, len(files))
	for name, src := range files {
		full := filepath.Join(targetDir, filepath.FromSlash(name))
		relCheck, relErr := filepath.Rel(absRoot, full)
		if relErr != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) || filepath.IsAbs(relCheck) {
			return AddRecipeResult{}, fmt.Errorf("recipe output path %q escapes project directory", name)
		}
		if !opts.Force {
			if _, statErr := os.Stat(full); statErr == nil {
				return AddRecipeResult{}, fmt.Errorf("file %q already exists (use --force to overwrite)", filepath.ToSlash(relCheck))
			}
		}
		formatted, fmtErr := format.Source([]byte(src))
		if fmtErr != nil {
			return AddRecipeResult{}, fmt.Errorf("format generated recipe %q (%s): %w", recipeName, name, fmtErr)
		}
		planned = append(planned, plannedFile{
			rel:  filepath.ToSlash(relCheck),
			full: full,
			data: formatted,
		})
	}

	res := AddRecipeResult{
		Recipe:  recipeName,
		Name:    typeName,
		Dir:     relDir,
		Package: pkgName,
	}
	for _, pf := range planned {
		if err := os.MkdirAll(filepath.Dir(pf.full), 0o755); err != nil {
			return res, fmt.Errorf("create directory for %q: %w", pf.rel, err)
		}
		if err := os.WriteFile(pf.full, pf.data, 0o644); err != nil {
			return res, fmt.Errorf("write %q: %w", pf.rel, err)
		}
		res.Files = append(res.Files, pf.rel)
	}
	return res, nil
}

func lookupRecipe(name string) (RecipeInfo, bool) {
	for _, r := range AvailableRecipes() {
		if r.Name == name {
			return r, true
		}
	}
	return RecipeInfo{}, false
}

func resolveSafeTargetDir(absRoot, rawDir string) (absTarget, relSlash string, err error) {
	if filepath.IsAbs(rawDir) || filepath.VolumeName(rawDir) != "" || strings.HasPrefix(rawDir, `/`) || strings.HasPrefix(rawDir, `\`) {
		return "", "", fmt.Errorf("target directory %q must be relative to project root", rawDir)
	}
	// Normalize Windows and POSIX separators before checking for traversal segments.
	normalized := strings.ReplaceAll(rawDir, `\`, `/`)
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return "", "", fmt.Errorf("target directory %q escapes project root", rawDir)
		}
	}
	cleaned := filepath.Clean(filepath.FromSlash(normalized))
	absTarget = filepath.Clean(filepath.Join(absRoot, cleaned))

	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return "", "", fmt.Errorf("resolve target directory %q: %w", rawDir, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", "", fmt.Errorf("target directory %q escapes project root", rawDir)
	}
	return absTarget, filepath.ToSlash(rel), nil
}

func normalizeRecipeEntityName(raw string) (typeName, varName, fileBase string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		s = "Item"
	}
	if strings.ContainsAny(s, `/\:*?"<>|`) || strings.Contains(s, "..") {
		return "", "", "", fmt.Errorf("invalid entity name %q", raw)
	}

	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = cur[:0]
		}
	}
	runes := []rune(s)
	for i, r := range runes {
		if unicode.IsLetter(r) && r <= unicode.MaxASCII {
			if i > 0 && unicode.IsUpper(r) && len(cur) > 0 && unicode.IsLower(cur[len(cur)-1]) {
				flush()
			}
			cur = append(cur, r)
			continue
		}
		if unicode.IsDigit(r) && r <= unicode.MaxASCII {
			cur = append(cur, r)
			continue
		}
		if r == '_' || r == '-' || r == ' ' {
			flush()
			continue
		}
		return "", "", "", fmt.Errorf("invalid character %q in entity name %q", r, raw)
	}
	flush()

	if len(words) == 0 {
		return "", "", "", fmt.Errorf("invalid entity name %q", raw)
	}

	var pascal, camel, snake bytes.Buffer
	for i, w := range words {
		low := strings.ToLower(w)
		if i == 0 {
			snake.WriteString(low)
			camel.WriteString(low)
		} else {
			snake.WriteByte('_')
			snake.WriteString(low)
			camel.WriteByte(byte(unicode.ToUpper(rune(low[0]))))
			camel.WriteString(low[1:])
		}
		pascal.WriteByte(byte(unicode.ToUpper(rune(low[0]))))
		pascal.WriteString(low[1:])
	}

	t := pascal.String()
	v := camel.String()
	f := snake.String()
	if unicode.IsDigit(rune(t[0])) {
		t = "Entity" + t
		v = "entity" + pascal.String()
		f = "entity_" + f
	}
	return t, v, f, nil
}

func resolvePackageName(explicit, targetDir string) (string, error) {
	raw := strings.TrimSpace(explicit)
	if raw == "" {
		raw = filepath.Base(targetDir)
	}
	var b strings.Builder
	for _, r := range strings.ToLower(raw) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		}
	}
	pkg := strings.Trim(b.String(), "_")
	if pkg == "" || pkg == "." {
		pkg = "ui"
	}
	if pkg[0] >= '0' && pkg[0] <= '9' {
		pkg = "pkg_" + pkg
	}
	if explicit != "" && pkg != strings.ToLower(strings.TrimSpace(explicit)) {
		return "", fmt.Errorf("invalid Go package name %q", explicit)
	}
	return pkg, nil
}

func renderRecipeFiles(recipe, pkg, typeName, varName, fileBase string) (map[string]string, error) {
	switch recipe {
	case "filtered-view":
		return map[string]string{
			fileBase + "_filtered_view.go": renderFilteredViewRecipe(pkg, typeName, varName, fileBase),
		}, nil
	case "synced-collection":
		return map[string]string{
			fileBase + "_collection.go": renderSyncedCollectionRecipe(pkg, typeName, varName, fileBase),
		}, nil
	case "crud-screen":
		return map[string]string{
			fileBase + "_crud_screen.go": renderCRUDScreenRecipe(pkg, typeName, varName, fileBase),
		}, nil
	case "dialog-form":
		return map[string]string{
			fileBase + "_dialog_form.go": renderDialogFormRecipe(pkg, typeName, varName, fileBase),
		}, nil
	default:
		return nil, fmt.Errorf("unknown recipe %q", recipe)
	}
}

func renderFilteredViewRecipe(pkg, typeName, varName, fileBase string) string {
	return fmt.Sprintf(`package %[1]s

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

// %[2]sRow represents one row displayed in %[2]sFilteredView.
type %[2]sRow struct {
	ID       string
	Title    string
	Priority int
}

// Sort%[2]sRows stably sorts rows in place without reflection using
// slices.SortStableFunc (fast in both native and Wasm builds).
func Sort%[2]sRows(rows []%[2]sRow, byPriority bool) {
	slices.SortStableFunc(rows, func(a, b %[2]sRow) int {
		return compare%[2]sRows(a, b, byPriority)
	})
}

func compare%[2]sRows(a, b %[2]sRow, byPriority bool) int {
	if byPriority {
		if d := cmp.Compare(b.Priority, a.Priority); d != 0 {
			return d
		}
	}
	return cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
}

// %[2]sFilteredView renders a searchable, sortable, windowed list backed by
// rx.NewDerivedList (immediate Deps for filter/sort controls + 150ms Throttle
// for high-frequency source mutations) and virtual.List.
func %[2]sFilteredView(ctx context.Context, source *rx.KeyedList[string, %[2]sRow]) h.Node {
	query := rx.New("")
	sortByPriority := rx.New(false)
	controller := virtual.NewScrollController()
	searchID := "%[4]s-filter-query"

	derived := rx.NewDerivedList(ctx, source, rx.DerivedListOptions[%[2]sRow]{
		Filter: func(row %[2]sRow) bool {
			q := strings.ToLower(strings.TrimSpace(query.Peek()))
			if q == "" {
				return true
			}
			return strings.Contains(strings.ToLower(row.Title), q)
		},
		Compare: func(a, b %[2]sRow) int {
			return compare%[2]sRows(a, b, sortByPriority.Peek())
		},
		Deps: func(t *rx.Track) {
			_ = query.Get(t)
			_ = sortByPriority.Get(t)
		},
		Throttle: 150 * time.Millisecond,
	})

	return h.Section(
		tw.Class("flex flex-col gap-3"),
		h.Div(
			tw.Class("flex items-center gap-2"),
			h.Label(
				h.HtmlFor(searchID),
				tw.Class("sr-only"),
				h.T("Filter %[2]s rows"),
			),
			h.Input(
				h.ID(searchID),
				h.Type("search"),
				h.Placeholder("Filter %[3]s rows..."),
				h.BindValue(query),
				tw.Class("flex-1 rounded border px-3 py-1 text-sm"),
			),
			h.Button(
				h.Type("button"),
				tw.Class("rounded border px-3 py-1 text-sm"),
				h.Click(func() {
					sortByPriority.Update(func(v bool) bool { return !v })
					controller.ScrollToIndex(0)
				}),
				h.Text(func(t *rx.Track) string {
					if sortByPriority.Get(t) {
						return "Sort: Priority"
					}
					return "Sort: Title"
				}),
			),
			h.Button(
				h.Type("button"),
				tw.Class("rounded border px-3 py-1 text-sm"),
				h.Click(func() { controller.ScrollToIndex(0) }),
				h.T("Top"),
			),
		),
		virtual.List(
			ctx,
			derived,
			virtual.Options{
				ItemHeight:     40,
				Overscan:       6,
				ViewportHeight: 360,
				Height:         css.Px(360),
				Controller:     controller,
				ContainerItems: []h.Item{
					tw.Class("rounded border bg-white"),
					h.Role("list"),
					h.Aria("label", "%[2]s list"),
				},
			},
			func(_ context.Context, item rx.Read[%[2]sRow], _ rx.Read[int]) h.Node {
				return h.Div(
					h.Role("listitem"),
					tw.Class("flex items-center justify-between border-b px-3 py-2 text-sm"),
					h.Span(h.Text(rx.View(item.Get, func(r %[2]sRow) string { return r.Title }))),
					h.Span(
						tw.Class("text-xs text-slate-500"),
						h.Text(rx.View(item.Get, func(r %[2]sRow) string { return r.ID })),
					),
				)
			},
		),
	)
}
`, pkg, typeName, varName, fileBase)
}

func renderSyncedCollectionRecipe(pkg, typeName, varName, fileBase string) string {
	return fmt.Sprintf(`package %[1]s

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

const %[3]sStoreName = "%[4]ss"

// %[2]sRecord is a persisted record stored via binary idb.RecordCodec.
type %[2]sRecord struct {
	ID        string
	Title     string
	UpdatedAt int64
	Done      bool
}

// %[2]sRecordCodec encodes and decodes %[2]sRecord with zero reflection and schema
// version checking.
var %[2]sRecordCodec = idb.RecordCodec(
	1,
	func(w *idb.RecordWriter, rec %[2]sRecord) {
		w.String(rec.ID).
			String(rec.Title).
			Int64(rec.UpdatedAt).
			Bool(rec.Done)
	},
	func(r *idb.RecordReader) (%[2]sRecord, error) {
		return %[2]sRecord{
			ID:        r.String(),
			Title:     r.String(),
			UpdatedAt: r.Int64(),
			Done:      r.Bool(),
		}, r.Err()
	},
)

// %[2]sStore wraps an IndexedDB-backed live Collection with automatic
// cross-tab BroadcastChannel sync and blocked-storage fallback status.
type %[2]sStore struct {
	DB         *idb.DB
	Collection *idb.Collection[%[2]sRecord]
	Degraded   *rx.Signal[bool]
}

// Open%[2]sStore opens dbName using idb.OpenWithFallback and wires a synced
// idb.Collection backed by %[2]sRecordCodec.
func Open%[2]sStore(ctx context.Context, dbName string) (*%[2]sStore, error) {
	db, degraded, err := idb.OpenWithFallback(ctx, dbName, idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{Name: %[3]sStoreName})
				},
			},
		},
	})
	if err != nil {
		return nil, err
	}

	col := idb.NewCollection(ctx, db, idb.CollectionOptions[%[2]sRecord]{
		Store: %[3]sStoreName,
		Codec: %[2]sRecordCodec,
		Key: func(rec %[2]sRecord) string {
			return rec.ID
		},
		Equal: func(a, b %[2]sRecord) bool {
			return a == b
		},
		Less: func(a, b %[2]sRecord) bool {
			return a.UpdatedAt > b.UpdatedAt
		},
		Channel: %[3]sStoreName + "-sync",
	})

	return &%[2]sStore{
		DB:         db,
		Collection: col,
		Degraded:   rx.New(degraded),
	}, nil
}

// SaveBatch atomically upserts items into the collection and syncs peers once.
func (s *%[2]sStore) SaveBatch(items []%[2]sRecord, onDone ...func(error)) {
	if s == nil || s.Collection == nil {
		return
	}
	s.Collection.PutMany(items, onDone...)
}

// RemoveBatch atomically deletes ids from the collection and syncs peers once.
func (s *%[2]sStore) RemoveBatch(ids []string, onDone ...func(error)) {
	if s == nil || s.Collection == nil {
		return
	}
	s.Collection.DeleteMany(ids, onDone...)
}

// Close releases the BroadcastChannel, WriteQueue, and underlying DB handle.
func (s *%[2]sStore) Close() {
	if s == nil {
		return
	}
	if s.Collection != nil {
		s.Collection.Close()
	}
	if s.DB != nil {
		_ = s.DB.Close()
	}
}
`, pkg, typeName, varName, fileBase)
}

func renderCRUDScreenRecipe(pkg, typeName, varName, fileBase string) string {
	return fmt.Sprintf(`package %[1]s

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

// %[2]s is the typed record managed by %[2]sCRUDScreen.
type %[2]s struct {
	ID    string
	Title string
	Done  bool
}

// %[2]sCRUDScreen renders a typed CRUD table with virtual.DataGrid sticky
// headers, O(1) rx.Selector row selection, undo/redo via rx.CommandHistory
// (Mod+Z / Mod+Shift+Z), and two-way checkbox bindings via h.BindCheckedFn.
func %[2]sCRUDScreen(ctx context.Context, initial []%[2]s) h.Node {
	seed := slices.Clone(initial)
	rowsSig := rx.NewEqual(seed, nil)
	history := rx.NewCommandHistory(ctx, rx.WithMaxHistory(100))

	updateDone := func(id string, nextDone bool) {
		cur := rowsSig.Peek()
		idx := -1
		for i := range cur {
			if cur[i].ID == id {
				idx = i
				break
			}
		}
		if idx < 0 || cur[idx].Done == nextDone {
			return
		}
		prevDone := cur[idx].Done
		apply := func(val bool) {
			next := slices.Clone(rowsSig.Peek())
			for i := range next {
				if next[i].ID == id {
					next[i].Done = val
					break
				}
			}
			rowsSig.Set(next)
		}
		history.Execute(rx.Command{
			Label: "Toggle %[2]s",
			Do:    func() { apply(nextDone) },
			Undo:  func() { apply(prevDone) },
		})
	}

	cols := []virtual.Column[%[2]s]{
		{
			ID:       "done",
			Header:   "Done",
			Width:    72,
			Sortable: false,
		},
		{
			ID:       "title",
			Header:   "Title",
			Width:    320,
			Sortable: true,
			Compare: func(a, b %[2]s) int {
				return cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
			},
		},
		{
			ID:       "id",
			Header:   "ID",
			Width:    160,
			Sortable: true,
			Compare: func(a, b %[2]s) int {
				return cmp.Compare(a.ID, b.ID)
			},
		},
	}

	grid := virtual.NewDataGrid(
		ctx,
		rowsSig.Get,
		cols,
		func(r %[2]s) string { return r.ID },
		virtual.WithInitialSort("title", false),
	)

	handleShortcut := h.OnKeyDown(func(e h.Event) {
		if !(e.MetaKey() || e.CtrlKey()) {
			return
		}
		if strings.ToLower(e.Key()) != "z" {
			return
		}
		if e.ShiftKey() {
			if history.Redo() {
				e.PreventDefault()
			}
			return
		}
		if history.Undo() {
			e.PreventDefault()
		}
	})

	return h.Section(
		h.TabIndex(-1),
		handleShortcut,
		tw.Class("flex flex-col gap-3"),
		h.Div(
			tw.Class("flex items-center justify-between gap-2"),
			h.H2(
				tw.Class("text-lg font-semibold"),
				h.T("%[2]s Records"),
			),
			h.Div(
				tw.Class("flex items-center gap-2"),
				h.Button(
					h.Type("button"),
					tw.Class("rounded border px-3 py-1 text-sm"),
					h.DisabledIf(func(t *rx.Track) bool { return !history.CanUndo(t) }),
					h.Click(func() { history.Undo() }),
					h.T("Undo"),
				),
				h.Button(
					h.Type("button"),
					tw.Class("rounded border px-3 py-1 text-sm"),
					h.DisabledIf(func(t *rx.Track) bool { return !history.CanRedo(t) }),
					h.Click(func() { history.Redo() }),
					h.T("Redo"),
				),
			),
		),
		h.Div(
			tw.Class("max-h-96 overflow-y-auto rounded border bg-white"),
			h.Table(
				h.Role("grid"),
				h.Aria("label", "%[2]s table"),
				tw.Class("w-full text-left text-sm"),
				h.Thead(
					h.Tr(
						grid.StickyHeader(),
						tw.Class("border-b bg-slate-50"),
						h.Th(
							grid.HeaderCell("done"),
							tw.Class("px-3 py-2 font-medium"),
							h.T("Done"),
						),
						h.Th(
							grid.HeaderCell("title"),
							tw.Class("px-3 py-2 font-medium"),
							h.Button(
								h.Type("button"),
								h.Click(func() { grid.ToggleSort("title") }),
								h.T("Title"),
							),
						),
						h.Th(
							grid.HeaderCell("id"),
							tw.Class("px-3 py-2 font-medium"),
							h.Button(
								h.Type("button"),
								h.Click(func() { grid.ToggleSort("id") }),
								h.T("ID"),
							),
						),
					),
				),
				h.Tbody(
					h.ForSlice(
						grid.VisibleRows,
						func(r %[2]s) string { return r.ID },
						func(a, b %[2]s) bool { return a == b },
						func(_ context.Context, item rx.Read[%[2]s], _ rx.Read[int]) h.Node {
							rowID := item.Peek().ID
							return h.Tr(
								h.Role("row"),
								h.BindAttr("aria-selected", func(t *rx.Track) string {
									if grid.IsSelected(t, rowID) {
										return "true"
									}
									return "false"
								}),
								h.Click(func() { grid.Select(rowID) }),
								tw.ClassWhen(
									func(t *rx.Track) bool { return grid.IsSelected(t, rowID) },
									"bg-slate-100",
								),
								tw.Class("border-b"),
								h.Td(
									tw.Class("px-3 py-2"),
									h.Input(
										h.Type("checkbox"),
										h.Aria("label", "Mark "+item.Peek().Title+" done"),
										h.BindCheckedFn(
											func(t *rx.Track) bool { return item.Get(t).Done },
											func(next bool) { updateDone(rowID, next) },
										),
									),
								),
								h.Td(
									tw.Class("px-3 py-2"),
									h.Text(rx.View(item.Get, func(r %[2]s) string { return r.Title })),
								),
								h.Td(
									tw.Class("px-3 py-2 text-xs text-slate-500"),
									h.Text(rx.View(item.Get, func(r %[2]s) string { return r.ID })),
								),
							)
						},
					),
				),
			),
		),
	)
}
`, pkg, typeName, varName, fileBase)
}

func renderDialogFormRecipe(pkg, typeName, varName, fileBase string) string {
	return fmt.Sprintf(`package %[1]s

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// %[2]sDraft holds editable form state for %[2]sDialogForm.
type %[2]sDraft struct {
	Title    string
	Priority int
	Active   bool
}

// New%[2]sDraftSchema builds the shared typed validation schema for %[2]sDraft.
func New%[2]sDraftSchema() *validate.Schema[%[2]sDraft] {
	return validate.NewSchema(
		validate.Field("title", func(d %[2]sDraft) string { return d.Title },
			validate.Required("Title is required"),
			validate.MaxLen(120, "Title must be 120 characters or fewer"),
		),
		validate.Field("priority", func(d %[2]sDraft) int { return d.Priority },
			validate.Range(1, 5, "Priority must be between 1 and 5"),
		),
	)
}

// %[2]sDialogForm renders a trigger button and accessible centered modal dialog
// backed by a11y.NewDialog (InitialFocus + Escape focus restore), rx.Store with
// rx.Field lenses, validate.NewSchema, and h.BindValue/BindIntValue/BindChecked.
func %[2]sDialogForm(ctx context.Context, initial %[2]sDraft, onSave func(%[2]sDraft)) h.Node {
	store := rx.NewStore(initial)
	titleLens := rx.NewLens(
		func(d %[2]sDraft) string { return d.Title },
		func(d *%[2]sDraft, v string) { d.Title = v },
	)
	priorityLens := rx.NewLens(
		func(d %[2]sDraft) int { return d.Priority },
		func(d *%[2]sDraft, v int) { d.Priority = v },
	)
	activeLens := rx.NewLens(
		func(d %[2]sDraft) bool { return d.Active },
		func(d *%[2]sDraft, v bool) { d.Active = v },
	)

	titleField := rx.Field(store, titleLens)
	priorityField := rx.Field(store, priorityLens)
	activeField := rx.Field(store, activeLens)
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		owner.OnCleanup(func() {
			titleField.Dispose()
			priorityField.Dispose()
			activeField.Dispose()
		})
	}

	schema := New%[2]sDraftSchema()
	errsSig := rx.NewEqual[validate.Errors](nil, nil)
	var cancelRef h.ElRef

	dialog := a11y.NewDialog(ctx, a11y.DialogOptions{
		CloseOnBackdrop: true,
		AnnounceTitle:   "Edit %[2]s",
		InitialFocus:    &cancelRef,
	})

	titleInputID := "%[4]s-dialog-title"
	priorityInputID := "%[4]s-dialog-priority"
	activeInputID := "%[4]s-dialog-active"

	submit := func() {
		draft := store.Peek()
		errs := schema.Validate(draft)
		errsSig.Set(errs)
		if errs.HasErrors() {
			return
		}
		if onSave != nil {
			onSave(draft)
		}
		dialog.Close()
	}

	return h.Fragment(
		h.Button(
			h.Type("button"),
			dialog.Trigger(),
			tw.Class("rounded border px-3 py-1 text-sm font-medium"),
			h.T("Edit %[2]s"),
		),
		h.If(dialog.IsOpen, func(_ context.Context) h.Node {
			return h.Div(
				dialog.Backdrop(),
				tw.Class("fixed inset-0 z-40 bg-black/40"),
				h.Div(
					dialog.Dialog(),
					tw.Class("fixed top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2 z-50 w-full max-w-md rounded-lg border bg-white p-6 shadow-lg"),
					h.H2(
						dialog.Title(),
						tw.Class("text-lg font-semibold"),
						h.T("Edit %[2]s"),
					),
					h.P(
						dialog.Desc(),
						tw.Class("mt-1 text-sm text-slate-600"),
						h.T("Update the %[3]s details below. Press Escape to cancel."),
					),
					h.Form(
						h.Submit(submit),
						tw.Class("mt-4 flex flex-col gap-3"),
						h.Div(
							h.Label(
								h.HtmlFor(titleInputID),
								tw.Class("block text-sm font-medium"),
								h.T("Title"),
							),
							h.Input(
								h.ID(titleInputID),
								h.Type("text"),
								h.BindValue(titleField),
								tw.Class("mt-1 w-full rounded border px-3 py-2 text-sm"),
							),
							h.P(
								tw.Class("text-xs text-red-600"),
								h.Text(func(t *rx.Track) string {
									return errsSig.Get(t)["title"]
								}),
							),
						),
						h.Div(
							h.Label(
								h.HtmlFor(priorityInputID),
								tw.Class("block text-sm font-medium"),
								h.T("Priority (1-5)"),
							),
							h.Input(
								h.ID(priorityInputID),
								h.Type("number"),
								h.BindIntValue(priorityField),
								tw.Class("mt-1 w-full rounded border px-3 py-2 text-sm"),
							),
							h.P(
								tw.Class("text-xs text-red-600"),
								h.Text(func(t *rx.Track) string {
									return errsSig.Get(t)["priority"]
								}),
							),
						),
						h.Div(
							tw.Class("flex items-center gap-2"),
							h.Input(
								h.ID(activeInputID),
								h.Type("checkbox"),
								h.BindChecked(activeField),
							),
							h.Label(
								h.HtmlFor(activeInputID),
								tw.Class("text-sm"),
								h.T("Active"),
							),
						),
						h.Div(
							tw.Class("mt-2 flex justify-end gap-2"),
							h.Button(
								h.Ref(&cancelRef),
								h.Type("button"),
								h.Click(func() { dialog.Close() }),
								tw.Class("rounded border px-3 py-1 text-sm"),
								h.T("Cancel"),
							),
							h.Button(
								h.Type("submit"),
								tw.Class("rounded bg-slate-900 px-3 py-1 text-sm font-medium text-white"),
								h.T("Save"),
							),
						),
					),
				),
			)
		}),
	)
}
`, pkg, typeName, varName, fileBase)
}
