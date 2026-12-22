package tools

import (
	"fmt"
	"strings"
)

// CRUDTableSpec holds validated, normalized naming variants derived from a
// `--table` flag without external dependencies.
type CRUDTableSpec struct {
	Raw          string // Original trimmed input
	Table        string // Normalized lowercase snake_case SQL/IDB table name (e.g. "tasks", "work_items")
	Slug         string // Lowercase kebab-case slug for dirs/channels/IDs (e.g. "tasks", "work-items")
	Entity       string // Singular PascalCase Go struct name (e.g. "Task", "Invoice", "WorkItem")
	EntityPlural string // Plural PascalCase name (e.g. "Tasks", "Invoices", "WorkItems")
	EntityLower  string // Singular lowercase prefix (e.g. "task", "invoice", "work-item")
	Label        string // Human-readable singular title (e.g. "Task", "Work Item")
	LabelPlural  string // Human-readable plural title (e.g. "Tasks", "Work Items")
}

// ParseCRUDTableSpec validates raw (ASCII letters, digits, '_', '-') and
// derives normalized table, slug, and singular/plural PascalCase names.
func ParseCRUDTableSpec(raw string) (CRUDTableSpec, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return CRUDTableSpec{}, fmt.Errorf("invalid --table %q: must not be empty", raw)
	}
	if len(trimmed) > 64 {
		return CRUDTableSpec{}, fmt.Errorf("invalid --table %q: must be at most 64 characters", raw)
	}
	first := trimmed[0]
	if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z')) {
		return CRUDTableSpec{}, fmt.Errorf("invalid --table %q: must start with an ASCII letter", raw)
	}
	last := trimmed[len(trimmed)-1]
	if last == '_' || last == '-' {
		return CRUDTableSpec{}, fmt.Errorf("invalid --table %q: must not end with '_' or '-'", raw)
	}

	var words []string
	var cur strings.Builder
	prevSep := false
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
			cur.WriteByte(c)
			prevSep = false
		case c >= 'A' && c <= 'Z':
			if cur.Len() > 0 && i > 0 && trimmed[i-1] >= 'a' && trimmed[i-1] <= 'z' {
				words = append(words, cur.String())
				cur.Reset()
			}
			cur.WriteByte(c + ('a' - 'A'))
			prevSep = false
		case c == '_' || c == '-':
			if prevSep {
				return CRUDTableSpec{}, fmt.Errorf("invalid --table %q: consecutive separators are not allowed", raw)
			}
			if cur.Len() > 0 {
				words = append(words, cur.String())
				cur.Reset()
			}
			prevSep = true
		default:
			return CRUDTableSpec{}, fmt.Errorf("invalid --table %q: only ASCII letters, digits, '_', and '-' are allowed", raw)
		}
	}
	if cur.Len() > 0 {
		words = append(words, cur.String())
	}
	if len(words) == 0 {
		return CRUDTableSpec{}, fmt.Errorf("invalid --table %q: must contain at least one word", raw)
	}

	tableSnake := strings.Join(words, "_")
	// The length limit applies to the derived table name, which can be longer
	// than the raw input (camelCase word boundaries add underscores).
	if len(tableSnake) > 64 {
		return CRUDTableSpec{}, fmt.Errorf("invalid --table %q: derived table name must be at most 64 characters", raw)
	}
	slug := strings.Join(words, "-")

	singularWords := make([]string, len(words))
	copy(singularWords, words)
	singularWords[len(singularWords)-1] = singularizeCRUDWord(singularWords[len(singularWords)-1])

	// A last word that is already its own singular form (for example "task",
	// "address" or "bus") is pluralized; a word that singularizes to something
	// else is already plural and is kept as written.
	pluralWords := make([]string, len(words))
	copy(pluralWords, words)
	if last := pluralWords[len(pluralWords)-1]; singularizeCRUDWord(last) == last {
		pluralWords[len(pluralWords)-1] = pluralizeCRUDWord(last)
	}

	entity := joinPascalCase(singularWords)
	entityPlural := joinPascalCase(pluralWords)
	if entityPlural == entity {
		entityPlural = entity + "List"
	}

	return CRUDTableSpec{
		Raw:          trimmed,
		Table:        tableSnake,
		Slug:         slug,
		Entity:       entity,
		EntityPlural: entityPlural,
		EntityLower:  strings.Join(singularWords, "-"),
		Label:        joinTitleWords(singularWords),
		LabelPlural:  joinTitleWords(pluralWords),
	}, nil
}

// SanitizeCRUDProjectName derives a valid project directory/module name from a
// `--table` value (e.g. "work_items" -> "work-items").
func SanitizeCRUDProjectName(table string) (string, error) {
	spec, err := ParseCRUDTableSpec(table)
	if err != nil {
		return "", err
	}
	return spec.Slug, nil
}

func singularizeCRUDWord(w string) string {
	if len(w) <= 1 {
		return w
	}
	switch w {
	case "statuses":
		return "status"
	case "aliases":
		return "alias"
	case "buses":
		return "bus"
	case "movies", "cookies", "zombies", "pies", "ties", "dies":
		return w[:len(w)-1]
	case "series", "species", "news", "data", "status":
		return w
	}
	if len(w) > 3 && strings.HasSuffix(w, "ies") {
		return w[:len(w)-3] + "y"
	}
	for _, suf := range []string{"sses", "shes", "ches", "xes", "zes"} {
		if len(w) > len(suf) && strings.HasSuffix(w, suf) {
			return w[:len(w)-2]
		}
	}
	if strings.HasSuffix(w, "ss") || strings.HasSuffix(w, "us") || strings.HasSuffix(w, "is") {
		return w
	}
	if strings.HasSuffix(w, "s") {
		return w[:len(w)-1]
	}
	return w
}

func pluralizeCRUDWord(w string) string {
	if w == "" {
		return w
	}
	switch w {
	case "series", "species", "news", "data":
		return w
	}
	if len(w) > 1 && strings.HasSuffix(w, "y") {
		prev := w[len(w)-2]
		if prev != 'a' && prev != 'e' && prev != 'i' && prev != 'o' && prev != 'u' {
			return w[:len(w)-1] + "ies"
		}
	}
	for _, suf := range []string{"s", "sh", "ch", "x", "z"} {
		if strings.HasSuffix(w, suf) {
			return w + "es"
		}
	}
	return w + "s"
}

func capitalizeASCII(w string) string {
	if w == "" {
		return ""
	}
	b := []byte(w)
	if b[0] >= 'a' && b[0] <= 'z' {
		b[0] -= 'a' - 'A'
	}
	return string(b)
}

func joinPascalCase(words []string) string {
	var b strings.Builder
	for _, w := range words {
		b.WriteString(capitalizeASCII(w))
	}
	return b.String()
}

func joinTitleWords(words []string) string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = capitalizeASCII(w)
	}
	return strings.Join(out, " ")
}

// crudTemplateFiles returns the full-stack + local-first CRUD app files driven
// by a single Go struct in shared/model.go.
func crudTemplateFiles(modName string, spec CRUDTableSpec) map[string]string {
	repl := strings.NewReplacer(
		"{{MOD}}", modName,
		"{{TABLE}}", spec.Table,
		"{{SLUG}}", spec.Slug,
		"{{ENTITY}}", spec.Entity,
		"{{ENTITY_PLURAL}}", spec.EntityPlural,
		"{{ENTITY_LOWER}}", spec.EntityLower,
		"{{LABEL}}", spec.Label,
		"{{LABEL_PLURAL}}", spec.LabelPlural,
	)
	render := func(tmpl string) string {
		return repl.Replace(tmpl)
	}

	return map[string]string{
		"go.mod":             fmt.Sprintf("module %s\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks %s\n", modName, PinnedFrameworkVersion()),
		"assets.go":          crudAssetsTemplate,
		"dist/.gitkeep":      "",
		"README.md":          render(crudReadmeTemplate),
		"shared/model.go":    render(crudModelTemplate),
		"shared/ui.go":       render(crudUITemplate),
		"cmd/client/main.go": render(crudClientTemplate),
		"cmd/server/main.go": render(crudServerTemplate),
	}
}

const crudAssetsTemplate = `package assets

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distEmbed embed.FS

// Dist returns the embedded client asset filesystem rooted at dist.
func Dist() fs.FS {
	sub, err := fs.Sub(distEmbed, "dist")
	if err != nil {
		return distEmbed
	}
	return sub
}
`

const crudReadmeTemplate = `# {{LABEL_PLURAL}} ({{MOD}})

Full-stack, local-first typed CRUD application generated by GoWebFrameWerks.

A single Go struct (` + "`{{ENTITY}}`" + ` in ` + "`shared/model.go`" + `) drives:

- **Binary IndexedDB persistence** (` + "`idb.RecordCodec[{{ENTITY}}]`" + `, zero ` + "`encoding/json`" + ` / ` + "`reflect`" + `) with automatic in-memory fallback and ` + "`BroadcastChannel`" + ` cross-tab sync
- **Shared validation** (` + "`validate.Schema[{{ENTITY}}]`" + `) enforced in both the browser editor dialog and server RPC handlers
- **Typed RPC endpoints** (` + "`List`" + `, ` + "`Save`" + `, ` + "`Delete`" + `) served alongside strict-CSP SSR
- **Reactive UI** (` + "`app.WithSetup`" + `, ` + "`rx.NewDerivedList`" + `, ` + "`rx.CommandHistory`" + `, ` + "`rx.NewSelector`" + `, ` + "`virtual.List`" + `, ` + "`a11y.Dialog`" + `, ` + "`rx.Store`" + `/` + "`rx.Field`" + `)

## Commands

` + "```sh" + `
fw vet
fw build --profile dev
fw dev
` + "```" + `
`

const crudModelTemplate = `package shared

import (
	"cmp"
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

const (
	// TableName is the canonical IndexedDB store and SQL table name.
	TableName = "{{TABLE}}"
	// DBName is the browser IndexedDB database name.
	DBName = "fw-crud-{{SLUG}}"
	// ChannelName is the BroadcastChannel used for cross-tab synchronization.
	ChannelName = "fw-crud-{{SLUG}}-sync"
	// SQLSchema is the relational DDL derived directly from {{ENTITY}}.
	SQLSchema = ` + "`" + `CREATE TABLE IF NOT EXISTS {{TABLE}} (
	id TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	priority INTEGER NOT NULL DEFAULT 3,
	done BOOLEAN NOT NULL DEFAULT FALSE,
	updated_at BIGINT NOT NULL
);` + "`" + `
)

// {{ENTITY}} is the single typed Go record driving persistence, validation,
// RPC contracts, and UI lenses across client and server.
type {{ENTITY}} struct {
	ID        string ` + "`json:\"id\"`" + `
	Title     string ` + "`json:\"title\"`" + `
	Priority  int    ` + "`json:\"priority\"`" + `
	Done      bool   ` + "`json:\"done\"`" + `
	UpdatedAt int64  ` + "`json:\"updatedAt\"`" + `
}

// {{ENTITY}}Codec encodes and decodes {{ENTITY}} records into a versioned
// binary format with zero encoding/json or reflect overhead.
var {{ENTITY}}Codec = idb.RecordCodec[{{ENTITY}}](
	1,
	func(w *idb.RecordWriter, v {{ENTITY}}) {
		w.String(v.ID).
			String(v.Title).
			Int(v.Priority).
			Bool(v.Done).
			Int64(v.UpdatedAt)
	},
	func(r *idb.RecordReader) ({{ENTITY}}, error) {
		return {{ENTITY}}{
			ID:        r.String(),
			Title:     r.String(),
			Priority:  r.Int(),
			Done:      r.Bool(),
			UpdatedAt: r.Int64(),
		}, nil
	},
)

// {{ENTITY}}Schema validates {{ENTITY}} payloads on both the client editor
// dialog and server RPC mutation handlers.
var {{ENTITY}}Schema = validate.NewSchema(
	validate.Field("title", func(v {{ENTITY}}) string { return v.Title },
		validate.Required("Title is required"),
		validate.MaxLen(120, "Title must be 120 characters or fewer"),
	),
	validate.Field("priority", func(v {{ENTITY}}) int { return v.Priority },
		validate.Range(1, 5, "Priority must be between 1 and 5"),
	),
)

// Fine-grained zero-reflection lenses into {{ENTITY}} fields for rx.Store.
var (
	TitleLens    = rx.NewLens(func(v {{ENTITY}}) string { return v.Title }, func(v *{{ENTITY}}, s string) { v.Title = s })
	PriorityLens = rx.NewLens(func(v {{ENTITY}}) int { return v.Priority }, func(v *{{ENTITY}}, p int) { v.Priority = p })
	DoneLens     = rx.NewLens(func(v {{ENTITY}}) bool { return v.Done }, func(v *{{ENTITY}}, d bool) { v.Done = d })
)

// DeleteInput identifies a record to remove via the Delete RPC action.
type DeleteInput struct {
	ID string ` + "`json:\"id\"`" + `
}

// DeleteResult reports the outcome of a Delete RPC action.
type DeleteResult struct {
	ID      string ` + "`json:\"id\"`" + `
	Deleted bool   ` + "`json:\"deleted\"`" + `
}

// Registry holds the shared typed RPC procedures for {{TABLE}}.
var Registry = rpc.NewRegistry()

// Typed CRUD RPC procedures shared between cmd/server and cmd/client.
var (
	List   = rpc.Query[struct{}, []{{ENTITY}}](Registry, "{{TABLE}}.list")
	Save   = rpc.Action[{{ENTITY}}, {{ENTITY}}](Registry, "{{TABLE}}.save")
	Delete = rpc.Action[DeleteInput, DeleteResult](Registry, "{{TABLE}}.delete")
)

// Equal{{ENTITY}} compares two {{ENTITY}} values for reactive equality.
func Equal{{ENTITY}}(a, b {{ENTITY}}) bool {
	return a == b
}

// Compare{{ENTITY}} defines the default deterministic sort order (priority,
// newest UpdatedAt first, then ID).
func Compare{{ENTITY}}(a, b {{ENTITY}}) int {
	if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
		return c
	}
	if c := cmp.Compare(b.UpdatedAt, a.UpdatedAt); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

// OpenDB opens the local IndexedDB database for {{TABLE}}, falling back to an
// in-memory store when browser storage is blocked or unavailable.
func OpenDB(ctx context.Context) (*idb.DB, bool, error) {
	return idb.OpenWithFallback(ctx, DBName, idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{
						Name:    TableName,
						KeyPath: "id",
					})
				},
			},
		},
	})
}
`

const crudUITemplate = `package shared

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

var appStateKey = rx.NewKey[*appState]()

type appState struct {
	ctx        context.Context
	items      *rx.KeyedList[string, {{ENTITY}}]
	derived    *rx.KeyedList[string, {{ENTITY}}]
	search     *rx.Signal[string]
	filter     *rx.Signal[string]
	sortBy     *rx.Signal[string]
	selectedID *rx.Signal[string]
	selected   *rx.Selector[string]
	degraded   *rx.Signal[bool]
	status     *rx.Signal[string]
	history    *rx.CommandHistory
	scrollCtrl *virtual.ScrollController

	editorDlg     *a11y.Dialog
	editingNew    *rx.Signal[bool]
	draftStore    *rx.Store[{{ENTITY}}]
	draftTitle    *rx.FieldSignal[string]
	draftPriority *rx.FieldSignal[int]
	draftDone     *rx.FieldSignal[bool]
	titleErr      *rx.Signal[string]
	priorityErr   *rx.Signal[string]

	colMu   sync.Mutex
	col     *idb.Collection[{{ENTITY}}]
	nextSeq int64
}

func newAppState(ctx context.Context) *appState {
	items := rx.NewKeyedListEqual[string, {{ENTITY}}](nil, func(v {{ENTITY}}) string { return v.ID }, Equal{{ENTITY}})
	search := rx.New("").DevKey("search")
	filter := rx.New("all").DevKey("filter")
	sortBy := rx.New("priority").DevKey("sortBy")
	selectedID := rx.New("")
	draftStore := rx.NewStore({{ENTITY}}{Priority: 3})

	st := &appState{
		ctx:           ctx,
		items:         items,
		search:        search,
		filter:        filter,
		sortBy:        sortBy,
		selectedID:    selectedID,
		selected:      rx.NewSelector(ctx, selectedID.Get),
		degraded:      rx.New(false),
		status:        rx.New("Local-first ready"),
		history:       rx.NewCommandHistory(ctx),
		scrollCtrl:    virtual.NewScrollController(),
		editorDlg:     a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true, AnnounceTitle: "Edit {{LABEL}}"}),
		editingNew:    rx.New(true),
		draftStore:    draftStore,
		draftTitle:    rx.Field(draftStore, TitleLens),
		draftPriority: rx.Field(draftStore, PriorityLens),
		draftDone:     rx.Field(draftStore, DoneLens),
		titleErr:      rx.New(""),
		priorityErr:   rx.New(""),
	}

	st.derived = rx.NewDerivedList(ctx, items, rx.DerivedListOptions[{{ENTITY}}]{
		Filter: func(row {{ENTITY}}) bool {
			switch filter.Peek() {
			case "active":
				if row.Done {
					return false
				}
			case "done":
				if !row.Done {
					return false
				}
			}
			q := strings.ToLower(strings.TrimSpace(search.Peek()))
			if q != "" && !strings.Contains(strings.ToLower(row.Title), q) {
				return false
			}
			return true
		},
		Compare: func(a, b {{ENTITY}}) int {
			switch sortBy.Peek() {
			case "title":
				if c := cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)); c != 0 {
					return c
				}
				return cmp.Compare(a.ID, b.ID)
			case "updated":
				if c := cmp.Compare(b.UpdatedAt, a.UpdatedAt); c != 0 {
					return c
				}
				return cmp.Compare(a.ID, b.ID)
			default:
				return Compare{{ENTITY}}(a, b)
			}
		},
		Deps: func(t *rx.Track) {
			_ = filter.Get(t)
			_ = search.Get(t)
			_ = sortBy.Get(t)
		},
		Equal:    Equal{{ENTITY}},
		Throttle: 150 * time.Millisecond,
	})

	return st
}

func (s *appState) setCollection(col *idb.Collection[{{ENTITY}}]) {
	s.colMu.Lock()
	s.col = col
	s.colMu.Unlock()
}

func (s *appState) getCollection() *idb.Collection[{{ENTITY}}] {
	s.colMu.Lock()
	defer s.colMu.Unlock()
	return s.col
}

func (s *appState) nextID() string {
	s.colMu.Lock()
	s.nextSeq++
	n := s.nextSeq
	s.colMu.Unlock()
	return "{{ENTITY_LOWER}}-" + strconv.FormatInt(n, 10)
}

func (s *appState) bumpSeqFrom(rows []{{ENTITY}}) {
	s.colMu.Lock()
	for _, r := range rows {
		if n, ok := parseIDSeq(r.ID); ok && n > s.nextSeq {
			s.nextSeq = n
		}
	}
	s.colMu.Unlock()
}

func parseIDSeq(id string) (int64, bool) {
	dash := strings.LastIndexByte(id, '-')
	if dash < 0 || dash+1 >= len(id) {
		return 0, false
	}
	n, err := strconv.ParseInt(id[dash+1:], 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func (s *appState) syncFromCollection(col *idb.Collection[{{ENTITY}}]) {
	list := col.List()
	n := list.PeekLen()
	rows := make([]{{ENTITY}}, 0, n)
	untracked := rx.Untracked()
	for i := 0; i < n; i++ {
		if row, ok := list.At(untracked, i); ok {
			rows = append(rows, row)
		}
	}
	slices.SortStableFunc(rows, Compare{{ENTITY}})
	s.bumpSeqFrom(rows)
	s.items.SetAll(rows)
}

func (s *appState) putRecord(rec {{ENTITY}}, syncServer bool) {
	if col := s.getCollection(); col != nil {
		col.Put(rec)
	} else if idx := s.items.IndexOf(rx.Untracked(), rec.ID); idx >= 0 {
		s.items.SetAt(idx, rec)
	} else {
		s.items.Append(rec)
	}
	if syncServer {
		app.Go(s.ctx, func(bgCtx context.Context) {
			_, _ = Save.Call(bgCtx, rec)
		})
	}
}

func (s *appState) putMany(recs []{{ENTITY}}) {
	if len(recs) == 0 {
		return
	}
	s.bumpSeqFrom(recs)
	if col := s.getCollection(); col != nil {
		col.PutMany(recs)
	} else {
		existing := s.items.PeekAll()
		merged := make([]{{ENTITY}}, 0, len(existing)+len(recs))
		byID := make(map[string]int, len(existing)+len(recs))
		for _, r := range existing {
			byID[r.ID] = len(merged)
			merged = append(merged, r)
		}
		for _, r := range recs {
			if idx, ok := byID[r.ID]; ok {
				merged[idx] = r
			} else {
				byID[r.ID] = len(merged)
				merged = append(merged, r)
			}
		}
		slices.SortStableFunc(merged, Compare{{ENTITY}})
		s.items.SetAll(merged)
	}
}

func (s *appState) deleteRecord(id string, syncServer bool) {
	if col := s.getCollection(); col != nil {
		col.Delete(id)
	} else {
		s.items.RemoveKey(id)
	}
	if s.selectedID.Peek() == id {
		s.selectedID.Set("")
	}
	if syncServer {
		app.Go(s.ctx, func(bgCtx context.Context) {
			_, _ = Delete.Call(bgCtx, DeleteInput{ID: id})
		})
	}
}

func (s *appState) openCreate() {
	s.editingNew.Set(true)
	s.titleErr.Set("")
	s.priorityErr.Set("")
	s.draftStore.Set({{ENTITY}}{Priority: 3})
	s.editorDlg.Show()
}

func (s *appState) openEdit(rec {{ENTITY}}) {
	s.editingNew.Set(false)
	s.titleErr.Set("")
	s.priorityErr.Set("")
	s.draftStore.Set(rec)
	s.editorDlg.Show()
}

func (s *appState) saveDraft() {
	candidate := s.draftStore.Peek()
	candidate.Title = strings.TrimSpace(candidate.Title)
	errs := {{ENTITY}}Schema.Validate(candidate)
	if errs.HasErrors() {
		s.titleErr.Set(errs["title"])
		s.priorityErr.Set(errs["priority"])
		return
	}
	s.titleErr.Set("")
	s.priorityErr.Set("")

	isNew := s.editingNew.Peek() || candidate.ID == ""
	if isNew {
		candidate.ID = s.nextID()
	}
	candidate.UpdatedAt = time.Now().UnixMilli()

	prev, existed := s.items.Peek(candidate.ID)
	s.history.Execute(rx.Command{
		Label: "Save {{LABEL}}",
		Do: func() {
			s.putRecord(candidate, true)
			s.selectedID.Set(candidate.ID)
		},
		Undo: func() {
			if existed {
				s.putRecord(prev, true)
			} else {
				s.deleteRecord(candidate.ID, true)
			}
		},
	})
	s.status.Set("Saved " + candidate.Title)
	s.editorDlg.Close()
}

func (s *appState) setDone(id string, done bool) {
	prev, ok := s.items.Peek(id)
	if !ok || prev.Done == done {
		return
	}
	next := prev
	next.Done = done
	next.UpdatedAt = time.Now().UnixMilli()
	s.history.Execute(rx.Command{
		Label: "Toggle {{LABEL}}",
		Do: func() {
			s.putRecord(next, true)
		},
		Undo: func() {
			s.putRecord(prev, true)
		},
	})
}

func (s *appState) remove(id string) {
	prev, ok := s.items.Peek(id)
	if !ok {
		return
	}
	s.history.Execute(rx.Command{
		Label: "Delete {{LABEL}}",
		Do: func() {
			s.deleteRecord(id, true)
		},
		Undo: func() {
			s.putRecord(prev, true)
		},
	})
	s.status.Set("Deleted " + prev.Title)
}

func (s *appState) seedSample(count int) int {
	if count <= 0 {
		return s.items.PeekLen()
	}
	if count > 5000 {
		count = 5000
	}
	now := time.Now().UnixMilli()
	batch := make([]{{ENTITY}}, count)
	for i := 0; i < count; i++ {
		id := s.nextID()
		batch[i] = {{ENTITY}}{
			ID:        id,
			Title:     "{{LABEL}} " + id,
			Priority:  (i % 5) + 1,
			Done:      i%4 == 0,
			UpdatedAt: now + int64(i),
		}
	}
	s.putMany(batch)
	s.status.Set("Added " + strconv.Itoa(count) + " {{LABEL_PLURAL}}")
	return s.items.PeekLen()
}

func (s *appState) initStorage(mountCtx context.Context) {
	app.Go(mountCtx, func(bgCtx context.Context) {
		db, isDegraded, err := OpenDB(bgCtx)
		if err != nil {
			s.degraded.Set(true)
			s.status.Set("Running in temporary memory mode")
			return
		}
		s.degraded.Set(isDegraded)
		col := idb.NewCollection(bgCtx, db, idb.CollectionOptions[{{ENTITY}}]{
			Store:   TableName,
			Codec:   {{ENTITY}}Codec,
			Key:     func(v {{ENTITY}}) string { return v.ID },
			Equal:   Equal{{ENTITY}},
			Less:    func(a, b {{ENTITY}}) bool { return Compare{{ENTITY}}(a, b) < 0 },
			Channel: ChannelName,
		})
		s.setCollection(col)

		if owner, ok := rx.OwnerFromContext(bgCtx); ok && owner != nil && !owner.Disposed() {
			rx.WatchSync(bgCtx, func(t *rx.Track) {
				_ = col.List().ContentVersion(t)
				s.syncFromCollection(col)
			})
		}

		_ = col.Load(bgCtx)
		if col.List().PeekLen() == 0 {
			if remote, listErr := List.Call(bgCtx, struct{}{}); listErr == nil && len(remote) > 0 {
				s.bumpSeqFrom(remote)
				col.PutMany(remote)
				s.status.Set("Synced " + strconv.Itoa(len(remote)) + " {{LABEL_PLURAL}}")
			}
		}
	})
}

// HomePage renders the local-first CRUD workspace for {{TABLE}}.
func HomePage(ctx context.Context, _ *router.Context) h.Node {
	st, ok := rx.Use(ctx, appStateKey)
	if !ok || st == nil {
		st = newAppState(ctx)
	}

	filterButton := func(label, value string) h.Node {
		return h.Button(
			h.Type("button"),
			h.TestID("filter-"+value),
			tw.Class("px-3 py-1.5 rounded-md border border-slate-300 text-sm font-medium cursor-pointer"),
			tw.ClassWhen(func(t *rx.Track) bool { return st.filter.Get(t) == value }, "bg-blue-600 text-white border-blue-600"),
			h.Click(func() { st.filter.Set(value) }),
			h.T(label),
		)
	}

	return h.Main(
		tw.Class("max-w-4xl mx-auto p-6 min-h-screen"),
		css.Style(
			css.DisplayGrid(),
			css.GridTemplateRows("auto auto 1fr auto"),
			css.Gap(css.Rem(1)),
		),
		h.Shortcut("Mod+Z", func(_ h.Event) { st.history.Undo() }),
		h.Shortcut("Mod+Shift+Z", func(_ h.Event) { st.history.Redo() }),
		h.OnMount(func(mountCtx context.Context, _ *h.ElRef) {
			st.initStorage(mountCtx)
			app.Expose(mountCtx, "fwCrudSeed", func(args []any) any {
				n, ok := interop.ArgInt(args, 0)
				if !ok || n <= 0 {
					n = 25
				}
				return st.seedSample(n)
			})
			app.Expose(mountCtx, "fwCrudCount", func(_ []any) any {
				return st.items.PeekLen()
			})
		}),
		h.Header(
			tw.Class("flex flex-wrap items-center justify-between gap-3"),
			h.Div(
				h.H1(tw.Class("text-2xl font-bold text-slate-900"), h.T("{{LABEL_PLURAL}}")),
				h.P(
					h.TestID("crud-status"),
					tw.Class("text-sm text-slate-600"),
					h.Text(st.status.Get),
				),
			),
			h.Div(
				tw.Class("flex items-center gap-2"),
				h.Button(
					h.Type("button"),
					h.TestID("btn-undo"),
					tw.Class("px-3 py-1.5 rounded-md border border-slate-300 text-sm cursor-pointer disabled:opacity-50"),
					h.DisabledIf(func(t *rx.Track) bool { return !st.history.CanUndo(t) }),
					h.Click(func() { st.history.Undo() }),
					h.T("Undo"),
				),
				h.Button(
					h.Type("button"),
					h.TestID("btn-redo"),
					tw.Class("px-3 py-1.5 rounded-md border border-slate-300 text-sm cursor-pointer disabled:opacity-50"),
					h.DisabledIf(func(t *rx.Track) bool { return !st.history.CanRedo(t) }),
					h.Click(func() { st.history.Redo() }),
					h.T("Redo"),
				),
				h.Button(
					h.Type("button"),
					h.TestID("btn-seed"),
					tw.Class("px-3 py-1.5 rounded-md border border-slate-300 text-sm cursor-pointer"),
					h.Click(func() { st.seedSample(25) }),
					h.T("Seed 25"),
				),
				h.Button(
					h.Type("button"),
					h.TestID("btn-new"),
					tw.Class("px-4 py-1.5 rounded-md bg-blue-600 text-white text-sm font-medium cursor-pointer"),
					h.Click(st.openCreate),
					h.T("New {{LABEL}}"),
				),
			),
		),
		h.Section(
			tw.Class("flex flex-col gap-3"),
			h.If(st.degraded.Get, func(_ context.Context) h.Node {
				return h.P(
					h.TestID("storage-degraded-banner"),
					h.Role("status"),
					tw.Class("p-3 rounded-md bg-amber-100 text-amber-900 text-sm"),
					h.T("Browser storage is blocked or unavailable; changes are stored temporarily in memory."),
				)
			}),
			h.Div(
				tw.Class("flex flex-wrap items-center justify-between gap-3"),
				h.Div(
					tw.Class("flex items-center gap-2 flex-1 min-w-60"),
					h.Input(
						h.Type("search"),
						h.Attr("name", "search"),
						h.TestID("crud-search"),
						h.Aria("label", "Search {{LABEL_PLURAL}}"),
						h.Placeholder("Filter {{LABEL_PLURAL}}..."),
						tw.Class("flex-1 px-3 py-1.5 border border-slate-300 rounded-md text-sm"),
						h.BindValue(st.search),
					),
					h.Select(
						h.TestID("crud-sort"),
						h.Attr("name", "sort"),
						h.Aria("label", "Sort {{LABEL_PLURAL}}"),
						tw.Class("px-3 py-1.5 border border-slate-300 rounded-md text-sm bg-white"),
						h.BindSelect(st.sortBy),
						h.Option(h.Value("priority"), h.T("Sort: Priority")),
						h.Option(h.Value("title"), h.T("Sort: Title")),
						h.Option(h.Value("updated"), h.T("Sort: Updated")),
					),
				),
				h.Div(
					tw.Class("flex items-center gap-2"),
					filterButton("All", "all"),
					filterButton("Active", "active"),
					filterButton("Done", "done"),
					h.Button(
						h.Type("button"),
						h.TestID("btn-scroll-top"),
						tw.Class("px-3 py-1.5 rounded-md border border-slate-300 text-sm cursor-pointer"),
						h.Click(st.scrollCtrl.ScrollToTop),
						h.T("Top"),
					),
				),
			),
		),
		virtual.List(ctx, st.derived, virtual.Options{
			ItemHeight:     56,
			Overscan:       6,
			ViewportHeight: 420,
			Height:         css.Px(420),
			Controller:     st.scrollCtrl,
			ContainerItems: []h.Item{
				h.TestID("crud-list"),
				h.Role("list"),
				h.Aria("label", "{{LABEL_PLURAL}}"),
				tw.Class("border border-slate-200 rounded-lg bg-white"),
			},
		}, func(_ context.Context, item rx.Read[{{ENTITY}}], _ rx.Read[int]) h.Node {
			id := item.Peek().ID
			return h.Div(
				h.Role("listitem"),
				h.TestID("row-"+id),
				tw.Class("h-14 px-3 border-b border-slate-100 flex items-center justify-between gap-3"),
				tw.ClassWhen(func(t *rx.Track) bool { return st.selected.IsSelected(t, id) }, "bg-blue-50"),
				h.Div(
					tw.Class("flex items-center gap-3 flex-1 min-w-0"),
					h.Input(
						h.Type("checkbox"),
						h.Attr("name", "done"),
						h.TestID("toggle-"+id),
						h.Aria("label", "Toggle {{LABEL}} completion"),
						h.BindCheckedFn(
							func(t *rx.Track) bool { return item.Get(t).Done },
							func(checked bool) { st.setDone(id, checked) },
						),
					),
					h.Button(
						h.Type("button"),
						h.TestID("select-"+id),
						h.Aria("label", "Select {{LABEL}}"),
						tw.Class("flex-1 text-left truncate text-sm font-medium text-slate-900 cursor-pointer"),
						tw.ClassWhen(func(t *rx.Track) bool { return item.Get(t).Done }, "line-through text-slate-400"),
						h.Click(func() { st.selectedID.Set(id) }),
						h.Text(rx.View(item.Get, func(rec {{ENTITY}}) string { return rec.Title })),
					),
					h.Span(
						tw.Class("px-2 py-0.5 rounded bg-slate-100 text-slate-700 text-xs font-mono"),
						h.Text(rx.View(item.Get, func(rec {{ENTITY}}) string { return "P" + strconv.Itoa(rec.Priority) })),
					),
				),
				h.Div(
					tw.Class("flex items-center gap-2"),
					h.Button(
						h.Type("button"),
						h.TestID("edit-"+id),
						tw.Class("px-2.5 py-1 rounded border border-slate-300 text-xs font-medium cursor-pointer"),
						h.Click(func() { st.openEdit(item.Peek()) }),
						h.T("Edit"),
					),
					h.Button(
						h.Type("button"),
						h.TestID("delete-"+id),
						tw.Class("px-2.5 py-1 rounded border border-red-200 text-red-700 text-xs font-medium cursor-pointer"),
						h.Click(func() { st.remove(id) }),
						h.T("Delete"),
					),
				),
			)
		}),
		h.Footer(
			tw.Class("flex items-center justify-between text-xs text-slate-500"),
			h.Span(
				h.TestID("crud-count"),
				h.Text(func(t *rx.Track) string {
					return "Showing " + strconv.Itoa(st.derived.Len(t)) + " of " + strconv.Itoa(st.items.Len(t)) + " {{LABEL_PLURAL}}"
				}),
			),
			h.Span(h.T("Shortcuts: Mod+Z Undo, Mod+Shift+Z Redo")),
		),
		h.If(st.editorDlg.IsOpen, func(_ context.Context) h.Node {
			return h.Fragment(
				h.Div(
					st.editorDlg.Backdrop(),
					tw.Class("fixed inset-0 z-40 bg-slate-900/50"),
				),
				h.Div(
					st.editorDlg.Dialog(),
					h.TestID("crud-editor-dialog"),
					tw.Class("fixed top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2 z-50 w-full max-w-md rounded-xl bg-white p-6 shadow-xl flex flex-col gap-4"),
					h.H2(
						st.editorDlg.Title(),
						tw.Class("text-lg font-semibold text-slate-900"),
						h.Text(func(t *rx.Track) string {
							if st.editingNew.Get(t) {
								return "New {{LABEL}}"
							}
							return "Edit {{LABEL}}"
						}),
					),
					h.P(
						st.editorDlg.Desc(),
						tw.Class("text-sm text-slate-600"),
						h.T("Changes save locally to IndexedDB immediately and sync across tabs."),
					),
					h.Form(
						h.TestID("crud-editor-form"),
						tw.Class("flex flex-col gap-4"),
						h.Submit(st.saveDraft),
						h.Div(
							tw.Class("flex flex-col gap-1"),
							h.Label(h.HtmlFor("crud-title"), tw.Class("text-sm font-medium text-slate-700"), h.T("Title")),
							h.Input(
								h.Type("text"),
								h.ID("crud-title"),
								h.TestID("editor-title"),
								h.Placeholder("Enter {{LABEL}} title..."),
								tw.Class("px-3 py-2 border border-slate-300 rounded-md text-sm"),
								h.BindValue(st.draftTitle),
							),
							h.If(func(t *rx.Track) bool { return st.titleErr.Get(t) != "" }, func(_ context.Context) h.Node {
								return h.P(h.TestID("editor-title-err"), tw.Class("text-xs text-red-600"), h.Text(st.titleErr.Get))
							}),
						),
						h.Div(
							tw.Class("flex flex-col gap-1"),
							h.Label(h.HtmlFor("crud-priority"), tw.Class("text-sm font-medium text-slate-700"), h.T("Priority (1-5)")),
							h.Input(
								h.Type("number"),
								h.ID("crud-priority"),
								h.TestID("editor-priority"),
								h.Attr("min", "1"),
								h.Attr("max", "5"),
								tw.Class("px-3 py-2 border border-slate-300 rounded-md text-sm"),
								h.BindIntValue(st.draftPriority),
							),
							h.If(func(t *rx.Track) bool { return st.priorityErr.Get(t) != "" }, func(_ context.Context) h.Node {
								return h.P(h.TestID("editor-priority-err"), tw.Class("text-xs text-red-600"), h.Text(st.priorityErr.Get))
							}),
						),
						h.Label(
							tw.Class("flex items-center gap-2 text-sm text-slate-700"),
							h.Input(
								h.Type("checkbox"),
								h.ID("crud-done"),
								h.TestID("editor-done"),
								h.BindChecked(st.draftDone),
							),
							h.T("Completed"),
						),
						h.Div(
							tw.Class("flex justify-end gap-2"),
							h.Button(
								h.Type("button"),
								h.TestID("editor-cancel"),
								tw.Class("px-3 py-1.5 rounded-md border border-slate-300 text-sm cursor-pointer"),
								h.Click(st.editorDlg.Close),
								h.T("Cancel"),
							),
							h.Button(
								h.Type("submit"),
								h.TestID("editor-save"),
								tw.Class("px-4 py-1.5 rounded-md bg-blue-600 text-white text-sm font-medium cursor-pointer"),
								h.T("Save"),
							),
						),
					),
				),
			)
		}),
	)
}

// NewApp constructs the shared CSR + SSR GoWebFrameWerks application using
// app.WithSetup for request- and mount-scoped state (zero global signals).
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(HomePage)
	return app.New(
		mux,
		app.WithRPC(Registry),
		app.WithSetup(func(ctx context.Context) context.Context {
			return rx.Provide(ctx, appStateKey, newAppState(ctx))
		}),
	)
}
`

const crudClientTemplate = `//go:build js && wasm

package main

import (
	"{{MOD}}/shared"
)

func main() {
	a := shared.NewApp()
	_ = a.Mount("#app")
}
`

const crudServerTemplate = `//go:build !js || !wasm

package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rpc"

	assets "{{MOD}}"
	"{{MOD}}/shared"
)

// tableSchema mirrors shared.SQLSchema for SQLite/PostgreSQL persistence when
// replacing the default in-memory tableStore below.
const tableSchema = shared.SQLSchema

type tableStore struct {
	mu   sync.RWMutex
	seq  int64
	rows map[string]shared.{{ENTITY}}
}

func newTableStore() *tableStore {
	now := time.Now().UnixMilli()
	s := &tableStore{
		seq:  2,
		rows: make(map[string]shared.{{ENTITY}}),
	}
	for _, rec := range []shared.{{ENTITY}}{
		{ID: "{{ENTITY_LOWER}}-1", Title: "Review {{TABLE}} schema", Priority: 1, Done: false, UpdatedAt: now},
		{ID: "{{ENTITY_LOWER}}-2", Title: "Ship local-first {{TABLE}} UI", Priority: 2, Done: false, UpdatedAt: now + 1},
	} {
		s.rows[rec.ID] = rec
	}
	return s
}

func (s *tableStore) list() []shared.{{ENTITY}} {
	s.mu.RLock()
	out := make([]shared.{{ENTITY}}, 0, len(s.rows))
	for _, rec := range s.rows {
		out = append(out, rec)
	}
	s.mu.RUnlock()
	slices.SortStableFunc(out, shared.Compare{{ENTITY}})
	return out
}

func (s *tableStore) save(in shared.{{ENTITY}}) shared.{{ENTITY}} {
	s.mu.Lock()
	defer s.mu.Unlock()
	in.Title = strings.TrimSpace(in.Title)
	if in.ID == "" {
		s.seq++
		in.ID = "{{ENTITY_LOWER}}-" + strconv.FormatInt(s.seq, 10)
	}
	if in.UpdatedAt == 0 {
		in.UpdatedAt = time.Now().UnixMilli()
	}
	s.rows[in.ID] = in
	return in
}

func (s *tableStore) delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.rows[id]; !exists {
		return false
	}
	delete(s.rows, id)
	return true
}

func main() {
	_ = tableSchema
	store := newTableStore()
	a := shared.NewApp()

	rpc.Handle(a, shared.List, func(_ context.Context, _ struct{}) ([]shared.{{ENTITY}}, error) {
		return store.list(), nil
	})
	rpc.Handle(a, shared.Save, func(_ context.Context, in shared.{{ENTITY}}) (shared.{{ENTITY}}, error) {
		if errs := shared.{{ENTITY}}Schema.Validate(in); errs.HasErrors() {
			return shared.{{ENTITY}}{}, rpc.Error(http.StatusBadRequest, "validation_error", errs.Error(), errs.FieldErrors())
		}
		return store.save(in), nil
	})
	rpc.Handle(a, shared.Delete, func(_ context.Context, in shared.DeleteInput) (shared.DeleteResult, error) {
		if strings.TrimSpace(in.ID) == "" {
			return shared.DeleteResult{}, rpc.Error(http.StatusBadRequest, "invalid_id", "record id is required")
		}
		return shared.DeleteResult{ID: in.ID, Deleted: store.delete(in.ID)}, nil
	})

	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           a.Handler(app.WithAssets(assets.Dist()), app.WithHealthChecks("/healthz", "/readyz")),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
`
