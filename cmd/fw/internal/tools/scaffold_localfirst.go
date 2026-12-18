package tools

import "fmt"

// localFirstTemplateFiles returns the canonical file map for the zero-dependency
// local-first CRUD starter template using rx.KeyedList, idb.OpenWithFallback,
// storage.LocalSignal, a11y.NewDialog, css/tw, and testkit tests.
func localFirstTemplateFiles(modName string) map[string]string {
	return map[string]string{
		"go.mod": fmt.Sprintf("module %s\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks %s\n", modName, FrameworkModuleVersion),
		"assets.go": `package assets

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
`,
		"ui/store.go": `package ui

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

const (
	taskDBName    = "local-first-tasks"
	taskStoreName = "tasks"
)

// Task is a persisted local-first task record.
type Task struct {
	ID    string
	Title string
	Done  bool
}

type taskCodec struct{}

func (taskCodec) Encode(t Task) ([]byte, error) {
	done := "0"
	if t.Done {
		done = "1"
	}
	return []byte(t.ID + "\x00" + done + "\x00" + t.Title), nil
}

func (taskCodec) Decode(data []byte) (Task, error) {
	parts := strings.SplitN(string(data), "\x00", 3)
	if len(parts) != 3 {
		return Task{}, errors.New("invalid task record")
	}
	return Task{
		ID:    parts[0],
		Done:  parts[1] == "1",
		Title: parts[2],
	}, nil
}

var defaultTaskCodec idb.Codec[Task] = taskCodec{}

// OpenTaskDB opens the local IndexedDB database, degrading gracefully to an
// in-memory fallback when browser storage is blocked or unavailable.
func OpenTaskDB(ctx context.Context) (*idb.DB, bool, error) {
	return idb.OpenWithFallback(ctx, taskDBName, idb.OpenOpts{
		Migrations: []idb.Migration{
			{
				Version: 1,
				Up: func(u *idb.Upgrader) error {
					return u.CreateStore(idb.StoreSchema{
						Name:    taskStoreName,
						KeyPath: "id",
					})
				},
			},
		},
	})
}

// LoadTasks reads all tasks from db sorted numerically by sequence ID.
func LoadTasks(ctx context.Context, db *idb.DB) ([]Task, error) {
	if db == nil {
		return nil, nil
	}
	var out []Task
	err := db.ReadTx(ctx, []string{taskStoreName}, func(tx *idb.Tx) error {
		idb.Then(tx, idb.GetAll[Task](tx, taskStoreName, defaultTaskCodec), func(items []Task) error {
			out = items
			return nil
		})
		return nil
	})
	if err == nil {
		sortTasksBySeq(out)
	}
	return out, err
}

func taskNumericSuffix(id string) (int, bool) {
	end := len(id)
	start := end
	for start > 0 && id[start-1] >= '0' && id[start-1] <= '9' {
		start--
	}
	if start == end {
		return 0, false
	}
	n, err := strconv.Atoi(id[start:end])
	if err != nil {
		return 0, false
	}
	return n, true
}

func maxNumericSuffix(tasks []Task) int {
	maxSeq := 0
	for _, t := range tasks {
		if n, ok := taskNumericSuffix(t.ID); ok && n > maxSeq {
			maxSeq = n
		}
	}
	return maxSeq
}

func sortTasksBySeq(tasks []Task) {
	slices.SortFunc(tasks, func(a, b Task) int {
		na, okA := taskNumericSuffix(a.ID)
		nb, okB := taskNumericSuffix(b.ID)
		if okA != okB {
			if okA {
				return -1
			}
			return 1
		}
		if okA && okB && na != nb {
			return cmp.Compare(na, nb)
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

// SaveTask upserts a single task into db.
func SaveTask(ctx context.Context, db *idb.DB, task Task) error {
	if db == nil {
		return nil
	}
	return idb.Put(ctx, db, taskStoreName, task.ID, task, defaultTaskCodec)
}

// DeleteTask removes a single task by ID from db.
func DeleteTask(ctx context.Context, db *idb.DB, id string) error {
	if db == nil {
		return nil
	}
	return idb.Delete(ctx, db, taskStoreName, id)
}
`,
		"ui/app.go": `package ui

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

// HomePage renders a zero-dependency local-first CRUD task board backed by
// IndexedDB (with automatic in-memory fallback) and localStorage preferences.
func HomePage(ctx context.Context, _ *router.Context) h.Node {
	tasks := rx.NewKeyedList[string, Task](nil, func(t Task) string { return t.ID })
	draft := rx.New("")
	filter := storage.LocalSignal(ctx, "tasks-filter", "all")
	degraded := rx.New(false)
	nextSeq := rx.New(1)

	clearDlg := a11y.NewDialog(ctx, a11y.DialogOptions{
		CloseOnBackdrop: true,
		AnnounceTitle:   "Clear completed tasks",
	})

	var (
		dbMu sync.Mutex
		db   *idb.DB
	)
	getDB := func() *idb.DB {
		dbMu.Lock()
		defer dbMu.Unlock()
		return db
	}
	setDB := func(d *idb.DB) {
		dbMu.Lock()
		db = d
		dbMu.Unlock()
	}

	addTask := func() {
		title := strings.TrimSpace(draft.Peek())
		if title == "" {
			return
		}
		seq := nextSeq.Peek()
		nextSeq.Set(seq + 1)
		task := Task{
			ID:    "task-" + strconv.Itoa(seq),
			Title: title,
		}
		tasks.Append(task)
		draft.Set("")
		app.Go(ctx, func(bgCtx context.Context) {
			_ = SaveTask(bgCtx, getDB(), task)
		})
	}

	toggleTask := func(id string) {
		var updated Task
		var ok bool
		tasks.UpdateKey(id, func(t *Task) {
			t.Done = !t.Done
			updated = *t
			ok = true
		})
		if ok {
			app.Go(ctx, func(bgCtx context.Context) {
				_ = SaveTask(bgCtx, getDB(), updated)
			})
		}
	}

	removeTask := func(id string) {
		if _, ok := tasks.RemoveKey(id); ok {
			app.Go(ctx, func(bgCtx context.Context) {
				_ = DeleteTask(bgCtx, getDB(), id)
			})
		}
	}

	clearCompleted := func() {
		var removedIDs []string
		for _, item := range tasks.PeekAll() {
			if item.Done {
				if _, ok := tasks.RemoveKey(item.ID); ok {
					removedIDs = append(removedIDs, item.ID)
				}
			}
		}
		clearDlg.Close()
		if len(removedIDs) > 0 {
			app.Go(ctx, func(bgCtx context.Context) {
				curDB := getDB()
				for _, id := range removedIDs {
					_ = DeleteTask(bgCtx, curDB, id)
				}
			})
		}
	}

	filterButton := func(label, value string) h.Node {
		return h.Button(
			h.Type("button"),
			tw.Class("px-3 py-1 rounded border text-sm"),
			tw.ClassWhen(func(t *rx.Track) bool { return filter.Get(t) == value }, "bg-blue-600 text-white"),
			h.Click(func() { filter.Set(value) }),
			h.T(label),
		)
	}

	triggerItems := append([]h.Item{
		h.Type("button"),
		tw.Class("px-3 py-1 rounded border text-sm text-red-600"),
		h.T("Clear completed"),
	}, clearDlg.TriggerAttrs()...)

	return h.Main(
		tw.Class("max-w-xl mx-auto p-6 flex flex-col gap-4"),
		h.OnMount(func(mountCtx context.Context, _ *h.ElRef) {
			app.Go(mountCtx, func(bgCtx context.Context) {
				opened, isDegraded, err := OpenTaskDB(bgCtx)
				if err != nil {
					degraded.Set(true)
					return
				}
				setDB(opened)
				degraded.Set(isDegraded)
				loaded, loadErr := LoadTasks(bgCtx, opened)
				if loadErr == nil && len(loaded) > 0 {
					sortTasksBySeq(loaded)
					tasks.SetAll(loaded)
					nextSeq.Set(maxNumericSuffix(loaded) + 1)
				}
			})
		}),
		h.H1(tw.Class("text-2xl font-bold"), h.T("Local-First Tasks")),
		h.If(degraded.Get, func(_ context.Context) h.Node {
			return h.P(
				h.Attr("data-testid", "degraded-banner"),
				tw.Class("p-3 rounded bg-amber-100 text-amber-900 text-sm"),
				h.T("Browser storage is unavailable; running in temporary in-memory mode."),
			)
		}),
		h.Form(
			h.Attr("data-testid", "task-form"),
			tw.Class("flex gap-2"),
			h.Submit(addTask),
			h.Input(
				h.Type("text"),
				h.Attr("data-testid", "task-input"),
				h.Placeholder("Add a task..."),
				tw.Class("flex-1 px-3 py-2 border rounded"),
				h.BindValue(draft),
			),
			h.Button(
				h.Type("submit"),
				tw.Class("px-4 py-2 rounded bg-blue-600 text-white font-medium"),
				h.T("Add"),
			),
		),
		h.Div(
			tw.Class("flex items-center justify-between gap-2"),
			h.Div(
				tw.Class("flex gap-2"),
				filterButton("All", "all"),
				filterButton("Active", "active"),
				filterButton("Done", "done"),
			),
			h.Button(triggerItems...),
		),
		h.P(
			h.Attr("data-testid", "task-count"),
			tw.Class("text-sm text-slate-600"),
			h.BindText(func(t *rx.Track) string {
				return "Total tasks: " + strconv.Itoa(tasks.Len(t))
			}),
		),
		h.Ul(
			h.Attr("data-testid", "task-list"),
			tw.Class("flex flex-col gap-2"),
			h.For(tasks, func(_ context.Context, item rx.Read[Task], _ rx.Read[int]) h.Node {
				visible := func(t *rx.Track) bool {
					cur := item.Get(t)
					switch filter.Get(t) {
					case "active":
						return !cur.Done
					case "done":
						return cur.Done
					default:
						return true
					}
				}
				return h.If(visible, func(_ context.Context) h.Node {
					id := item.Peek().ID
					return h.Li(
						h.Attr("data-testid", "task-row-"+id),
						tw.Class("flex items-center justify-between gap-2 p-3 border rounded"),
						h.Button(
							h.Type("button"),
							tw.Class("flex-1 text-left"),
							tw.ClassWhen(func(t *rx.Track) bool { return item.Get(t).Done }, "line-through text-slate-400"),
							h.Click(func() { toggleTask(id) }),
							h.BindText(func(t *rx.Track) string { return item.Get(t).Title }),
						),
						h.Button(
							h.Type("button"),
							tw.Class("px-2 py-1 text-sm text-red-600"),
							h.Click(func() { removeTask(id) }),
							h.T("Delete"),
						),
					)
				})
			}),
		),
		h.If(clearDlg.Open().Get, func(_ context.Context) h.Node {
			backdropItems := append([]h.Item{
				tw.Class("fixed inset-0 bg-slate-900/50 flex items-center justify-center p-4"),
			}, clearDlg.BackdropAttrs()...)

			titleItems := append([]h.Item{
				tw.Class("text-lg font-semibold"),
				h.T("Clear completed tasks?"),
			}, clearDlg.TitleAttrs()...)

			descItems := append([]h.Item{
				tw.Class("text-sm text-slate-600"),
				h.T("This permanently removes all completed tasks from local storage."),
			}, clearDlg.DescAttrs()...)

			dialogItems := append([]h.Item{
				tw.Class("bg-white rounded p-6 max-w-sm w-full flex flex-col gap-4 shadow"),
			}, clearDlg.DialogAttrs()...)
			dialogItems = append(dialogItems,
				h.H2(titleItems...),
				h.P(descItems...),
				h.Div(
					tw.Class("flex justify-end gap-2"),
					h.Button(
						h.Type("button"),
						tw.Class("px-3 py-1 rounded border"),
						h.Click(clearDlg.Close),
						h.T("Cancel"),
					),
					h.Button(
						h.Type("button"),
						tw.Class("px-3 py-1 rounded bg-red-600 text-white"),
						h.Click(clearCompleted),
						h.T("Confirm clear"),
					),
				),
			)

			return h.Div(append(backdropItems, h.Div(dialogItems...))...)
		}),
	)
}

// NewApp constructs the GoWebFrameWerks application instance.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(HomePage)
	return app.New(mux)
}
`,
		"ui/app_test.go": `//go:build !js || !wasm

package ui

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestHomePageCRUDAndDialog(t *testing.T) {
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return HomePage(ctx, nil)
	})

	if got := dom.ByTestID("task-count").Text(); got != "Total tasks: 0" {
		t.Fatalf("initial task count = %q, want Total tasks: 0", got)
	}

	dom.ByTestID("task-input").Input("Ship local-first app")
	dom.ByRole("button", "Add").Click()

	if got := dom.ByTestID("task-count").Text(); got != "Total tasks: 1" {
		t.Fatalf("task count after add = %q, want Total tasks: 1", got)
	}

	// Mark task completed, then clear via the accessible confirmation dialog.
	dom.ByRole("button", "Ship local-first app").Click()
	dom.ByRole("button", "Clear completed").Click()
	if !dom.ByRole("dialog").Exists() {
		t.Fatalf("expected confirmation dialog to open")
	}
	dom.ByRole("button", "Confirm clear").Click()

	if got := dom.ByTestID("task-count").Text(); got != "Total tasks: 0" {
		t.Fatalf("task count after clear = %q, want Total tasks: 0", got)
	}
}

func TestOpenTaskDBBlockedFallback(t *testing.T) {
	env := testkit.New(t)
	blockedCtx := testkit.BlockStorage(env.Ctx())

	db, degraded, err := OpenTaskDB(blockedCtx)
	if err != nil {
		t.Fatalf("OpenTaskDB err = %v", err)
	}
	if !degraded {
		t.Fatalf("expected degraded = true under BlockStorage")
	}

	want := Task{ID: "t1", Title: "Offline draft", Done: false}
	if err := SaveTask(blockedCtx, db, want); err != nil {
		t.Fatalf("SaveTask err = %v", err)
	}
	got, err := LoadTasks(blockedCtx, db)
	if err != nil {
		t.Fatalf("LoadTasks err = %v", err)
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("LoadTasks = %+v, want [%+v]", got, want)
	}
}

func TestLoadTasksNumericOrderAndNextSeqAfterDelete(t *testing.T) {
	env := testkit.New(t)
	blockedCtx := testkit.BlockStorage(env.Ctx())

	db, _, err := OpenTaskDB(blockedCtx)
	if err != nil {
		t.Fatalf("OpenTaskDB err = %v", err)
	}
	for _, task := range []Task{
		{ID: "task-10", Title: "Tenth"},
		{ID: "task-2", Title: "Second"},
		{ID: "task-1", Title: "First"},
	} {
		if err := SaveTask(blockedCtx, db, task); err != nil {
			t.Fatalf("SaveTask(%s) err = %v", task.ID, err)
		}
	}
	if err := DeleteTask(blockedCtx, db, "task-2"); err != nil {
		t.Fatalf("DeleteTask err = %v", err)
	}

	loaded, err := LoadTasks(blockedCtx, db)
	if err != nil {
		t.Fatalf("LoadTasks err = %v", err)
	}
	if len(loaded) != 2 || loaded[0].ID != "task-1" || loaded[1].ID != "task-10" {
		t.Fatalf("LoadTasks order = %+v, want [task-1 task-10]", loaded)
	}
	if got := maxNumericSuffix(loaded) + 1; got != 11 {
		t.Fatalf("nextSeq = %d, want 11", got)
	}
}
`,
		"cmd/client/main.go": fmt.Sprintf(`//go:build js && wasm

package main

import (
	"%s/ui"
)

func main() {
	a := ui.NewApp()
	_ = a.Mount("#app")
}
`, modName),
		"cmd/server/main.go": fmt.Sprintf(`//go:build !js || !wasm

package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	assets "%s"
	"%s/ui"
	"github.com/monstercameron/GoWebFrameWerks/app"
)

func main() {
	a := ui.NewApp()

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
`, modName, modName),
		"dist/.gitkeep": "",
	}
}
