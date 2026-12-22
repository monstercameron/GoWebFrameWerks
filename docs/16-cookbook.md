# 16 — GoWebFrameWerks Cookbook

Task-shaped recipes built directly from GoWebFrameWerks APIs across `auth`, `rx`, `h`, `router`, `rpc`, `virtual`, `sim`, `testkit`, and `web/*`.

---

## Recipe 1: Full-Stack Authentication Flow (`auth.SessionState`, `auth.CookieCodec`, `auth.RequireAuth`, `auth.AccountLockout`)

Use package `auth` for reactive client/SSR session state (`auth.SessionState[U]`), route guards (`auth.RequireAuth`), HMAC-SHA256 signed cookies (`auth.CookieCodec[U]`), and brute-force login throttling (`auth.AccountLockout`):

```go
package cookbook

import (
	"context"
	"net/http"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/auth"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

type Account struct {
	ID   string `json:"id"`
	Role string `json:"role"`
}

func ProtectedRouter(sessState *auth.SessionState[Account]) *router.Mux {
	mux := router.New()
	mux.Handle("/login", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.H1(h.T("Sign In")))
	})
	mux.Handle(
		"/dashboard",
		func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.H1(h.T("Dashboard")))
		},
		router.WithGuard(auth.RequireAuth(sessState, "/login")),
	)
	return mux
}

func HandleLogin(
	secret []byte,
	lockout *auth.AccountLockout,
	verify func(user, pass string) (Account, bool),
) http.HandlerFunc {
	codec, _ := auth.NewCookieCodec[Account](auth.CookieConfig{
		Secret: secret,
		TTL:    24 * time.Hour,
	})
	if lockout == nil {
		lockout = auth.NewAccountLockout(auth.LockoutConfig{MaxAttempts: 5})
	}
	return func(w http.ResponseWriter, r *http.Request) {
		user := r.FormValue("username")
		if locked, retryAfter := lockout.Check(user); locked {
			w.Header().Set("Retry-After", retryAfter.String())
			http.Error(w, "account temporarily locked", http.StatusTooManyRequests)
			return
		}
		acct, ok := verify(user, r.FormValue("password"))
		if !ok {
			lockout.RecordFailure(user)
			http.Error(w, "invalid credentials", http.StatusUnauthorized)
			return
		}
		lockout.RecordSuccess(user)
		_ = codec.SetCookie(w, auth.Session[Account]{ID: "sess-1", User: acct})
		http.Redirect(w, r, auth.SafeReturnURL(r.URL.Query().Get("next"), "/dashboard"), http.StatusSeeOther)
	}
}

func ReadRequestSession(r *http.Request, codec *auth.CookieCodec[Account]) (*auth.SessionState[Account], rpc.Middleware) {
	sess, ok := codec.FromRequest(r)
	var initial *auth.Session[Account]
	if ok {
		initial = &sess
	}
	state := auth.NewSessionState(initial)
	mw := func(next rpc.HandlerFunc) rpc.HandlerFunc {
		return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
			return next(state.Provide(ctx), call, in)
		}
	}
	return state, mw
}
```

---

## Recipe 2: Optimistic List Mutation with Automatic Rollback (`rpc.UseOptimistic` + `rx.KeyedList`)

Wrap any `*rpc.ActionDef[In, Out]` with `.Optimistic(rpc.OptimisticConfig[In, Out]{...})` (or `rpc.UseOptimistic`). `Apply` mutates `*rx.KeyedList` synchronously before the RPC fires and returns a `rollback` closure invoked idempotently via `sync.Once` on failure, panic, or context cancellation:

```go
package cookbook

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type Todo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

func OptimisticTodoList(
	ctx context.Context,
	todos *rx.KeyedList[string, Todo],
	toggleRPC *rpc.ActionDef[Todo, Todo],
) h.Node {
	errMsg := rx.New("")

	opt := toggleRPC.Optimistic(rpc.OptimisticConfig[Todo, Todo]{
		Apply: func(next Todo) func() {
			prev, ok := todos.Peek(next.ID)
			todos.UpdateKey(next.ID, func(row *Todo) { row.Done = next.Done })
			return func() {
				if ok {
					todos.UpdateKey(prev.ID, func(row *Todo) { *row = prev })
				}
			}
		},
		OnSuccess: func(_ Todo, saved Todo) {
			todos.UpdateKey(saved.ID, func(row *Todo) { *row = saved })
			errMsg.Set("")
		},
		OnError: func(_ Todo, err error) {
			errMsg.Set("Failed to update: " + err.Error())
		},
	})
	act := opt.Bind(ctx)

	return h.Div(
		h.P(h.Role("status"), h.Text(errMsg.Get)),
		h.Ul(
			h.For(todos, func(_ context.Context, item rx.Read[Todo], _ rx.Read[int]) h.Node {
				return h.Li(
					h.Button(
						h.Type("button"),
						h.Click(func() {
							cur := item.Peek()
							cur.Done = !cur.Done
							act.Submit(cur)
						}),
						h.Text(func(t *rx.Track) string { return item.Get(t).Title }),
					),
				)
			}),
		),
	)
}
```

---

## Recipe 3: Infinite Scroll & Cursor Pagination (`rpc.UsePagedQuery` + `observers.ObserveIntersection`)

`rpc.UsePagedQuery` tracks accumulated pages, `IsLoadingMore(t)`, `HasMore(t)`, deduplicates concurrent `FetchNext` calls, and cancels in-flight fetches on unmount. Trigger `pq.FetchNext` from `observers.ObserveIntersection`:

```go
package cookbook

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

type FeedItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type FeedPage struct {
	Items      []FeedItem `json:"items"`
	NextCursor string     `json:"nextCursor"`
	HasMore    bool       `json:"hasMore"`
}

func InfiniteFeed(ctx context.Context, query *rpc.QueryDef[string, FeedPage]) h.Node {
	pq := rpc.UsePagedQuery(ctx, query, "", func(last FeedPage) (string, bool) {
		return last.NextCursor, last.HasMore && last.NextCursor != ""
	})
	rows := rx.NewKeyedList(nil, func(it FeedItem) string { return it.ID })

	rx.WatchSync(ctx, func(t *rx.Track) {
		pages := pq.Pages(t)
		flat := make([]FeedItem, 0, len(pages)*20)
		for _, p := range pages {
			flat = append(flat, p.Items...)
		}
		rows.SetAll(flat)
	})

	return h.Section(
		h.Ul(
			h.For(rows, func(_ context.Context, item rx.Read[FeedItem], _ rx.Read[int]) h.Node {
				return h.Li(h.Text(func(t *rx.Track) string { return item.Get(t).Text }))
			}),
		),
		h.If(pq.HasMore, func(_ context.Context) h.Node {
			return h.Div(
				h.OnMount(func(mCtx context.Context, el *h.ElRef) {
					entry := observers.ObserveIntersection(mCtx, el, observers.IntersectionOpts{RootMargin: "200px"})
					rx.Effect(mCtx, func(effCtx context.Context, t *rx.Track) {
						if entry(t).IsIntersecting {
							app.Go(effCtx, func(bg context.Context) { _ = pq.FetchNext(bg) })
						}
					})
				}),
				h.Text(func(t *rx.Track) string {
					if pq.IsLoadingMore(t) {
						return "Loading more..."
					}
					return "Scroll for more"
				}),
			)
		}),
	)
}
```

---

## Recipe 4: File Upload with Validation & Progress (`rpc.RegisterUpload` + `device.BindFiles`)

`rpc.RegisterUpload` registers a typed multipart upload contract on `*rpc.Registry` with declarative size/MIME enforcement (`rpc.WithMaxUploadBytes`, `rpc.WithAllowedContentTypes`, `rpc.WithUploadField`) while inheriting registry CSRF protection and middleware:

```go
package cookbook

import (
	"context"
	"io"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

type UploadReceipt struct {
	Filename string `json:"filename"`
	Bytes    int64  `json:"bytes"`
}

func RegisterAvatarUpload(reg *rpc.Registry) *rpc.UploadDef[UploadReceipt] {
	return rpc.RegisterUpload(
		reg,
		"files.uploadAvatar",
		func(_ context.Context, uf rpc.UploadedFile) (UploadReceipt, error) {
			defer uf.Body.Close()
			n, err := io.Copy(io.Discard, uf.Body)
			if err != nil {
				return UploadReceipt{}, err
			}
			return UploadReceipt{Filename: uf.Filename, Bytes: n}, nil
		},
		rpc.WithUploadField("avatar"),
		rpc.WithMaxUploadBytes(5<<20),
		rpc.WithAllowedContentTypes("image/png", "image/jpeg"),
	)
}

func AvatarUploader(ctx context.Context, upload *rpc.UploadDef[UploadReceipt]) h.Node {
	status := rx.New("Select a PNG or JPEG (max 5 MiB)")
	progress := rx.New(0)

	return h.Div(
		h.Input(
			h.Type("file"),
			h.Attr("accept", "image/png,image/jpeg"),
			device.BindFiles(func(files []device.File) {
				if len(files) == 0 {
					return
				}
				f := files[0]
				app.Go(ctx, func(bg context.Context) {
					part := rpc.MultipartFile{
						Field:       "avatar",
						Filename:    f.Name,
						ContentType: f.Type,
						Size:        f.Size,
						Body:        f.Reader(),
					}
					res, err := upload.Call(bg, part, nil, func(sent, total int64) {
						if total > 0 {
							progress.Set(int((sent * 100) / total))
						}
					})
					if err != nil {
						status.Set("Upload rejected: " + err.Error())
						return
					}
					status.Set("Uploaded " + res.Filename + " (" + strconv.FormatInt(res.Bytes, 10) + " bytes)")
				})
			}),
		),
		h.P(h.Text(status.Get)),
		h.P(h.T("Progress: "), h.TextInt(progress.Get), h.T("%")),
	)
}
```

---

## Recipe 5: Offline-First Form with Crash-Safe Draft & Sync (`storage.Draft`, `rx.AutoSave`, `pwa.MutationQueue`)

Layer `storage.NewDraft` (synchronous `localStorage` crash safety), `rx.AutoSave` (debounced trailing-snapshot persistence), `app.OnBeforeUnload` (flush on tab close), and `pwa.NewMutationQueue` (durable outbox with UUID `IdempotencyKey` and automatic flush when `pwa.Online` transitions to `true`):

```go
package cookbook

import (
	"context"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

func OfflineForm(ctx context.Context, send func(context.Context, pwa.QueuedMutation[string]) pwa.MutationSendResult) h.Node {
	body := rx.New("")
	draft := storage.NewDraft[string](ctx, "cookbook:form:draft", nil, nil)
	if recovered, ok := draft.Load(); ok {
		body.Set(recovered)
	}

	autosave := rx.AutoSave(ctx, body.Get, 400*time.Millisecond, func(_ context.Context, v string) error {
		draft.Save(v)
		return nil
	})

	app.OnBeforeUnload(ctx, func() {
		autosave.Flush()
	})

	mq, _ := pwa.NewMutationQueue(ctx, pwa.MutationQueueOpts[string]{
		Name: "cookbook-forms",
		Send: send,
	})
	online := pwa.Online(ctx)

	rx.Effect(ctx, func(effCtx context.Context, t *rx.Track) {
		if online(t) && mq != nil && mq.PendingCount(rx.Untracked()) > 0 {
			app.Go(effCtx, func(bg context.Context) { _ = mq.Flush(bg) })
		}
	})

	return h.Form(
		h.Submit(func() {
			text := strings.TrimSpace(body.Peek())
			if text == "" || mq == nil {
				return
			}
			_ = mq.Enqueue(ctx, text)
			draft.Clear()
			body.Set("")
			if online(rx.Untracked()) {
				app.Go(ctx, func(bg context.Context) { _ = mq.Flush(bg) })
			}
		}),
		h.Textarea(h.BindValue(body)),
		h.P(h.Text(func(t *rx.Track) string { return "Draft: " + autosave.Status(t).String() })),
		h.Button(h.Type("submit"), h.T("Queue Submit")),
	)
}
```

---

## Recipe 6: Wrapping Third-Party JS Libraries Under Strict CSP (`interop.Widget[P]`)

Never inject inline `<script>` tags or `eval`. `web/interop.Widget[P]` validates external script origins (`ScriptPolicy`), loads the script once, mounts your third-party widget (Chart, Code Editor, Map, Data Grid) in `h.OnMount`, pushes reactive prop diffs via `rx.WatchSync` (with optional `Equal`), and guarantees single-run `Unmount` on owner disposal:

```go
package cookbook

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

type ChartProps struct {
	Title string
	Point int
}

func StrictCSPChart(ctx context.Context, title rx.Getter[string], point rx.Getter[int]) h.Node {
	return h.ErrorBoundary(
		func(err error, reset func()) h.Node {
			return h.Button(h.Type("button"), h.Click(reset), h.T("Chart failed: "+err.Error()))
		},
		func(innerCtx context.Context) h.Node {
			return interop.Widget[ChartProps](innerCtx, interop.WidgetConfig[ChartProps]{
				Name: "metrics-chart",
				Tag:  "div",
				Script: &interop.ScriptPolicy{
					Src:            "/static/vendor/chart-wrapper.js",
					AllowedOrigins: []string{"https://cdn.example.com"},
				},
				Props: func(t *rx.Track) ChartProps {
					return ChartProps{Title: title(t), Point: point(t)}
				},
				Equal: func(a, b ChartProps) bool { return a == b },
				Mount: func(_ context.Context, el *h.ElRef, initial ChartProps) (any, error) {
					lib, ok := interop.JSGlobal("MyChartLib")
					if !ok {
						return nil, interop.ErrUnavailable
					}
					inst, _ := interop.Call(lib, "create", el, initial.Title, initial.Point)
					return inst, nil
				},
				Update: func(inst any, next ChartProps) {
					_, _ = interop.Call(inst, "update", next.Title, next.Point)
				},
				Unmount: func(inst any) {
					_, _ = interop.Call(inst, "destroy")
				},
				Attrs: []h.Item{css.Style(css.Height(css.Px(260)), css.WidthFull())},
			})
		},
	)
}
```

---

## Recipe 7: Multi-Tab Live Sync (`idb.Collection`, `idbsync.Collection`, `realtime.LeaderElection`, `realtime.Presence`)

`web/storage/idb/sync` declares `package idbsync`, so you can import `"github.com/monstercameron/GoWebFrameWerks/web/storage/idb/sync"` directly alongside Go's standard `"sync"` package without an import alias or shadowing `sync.Mutex` / `sync.Once`. It coordinates IndexedDB persistence, an offline outbox, single-leader connection sharing across browser tabs (`ShareConnection: true`), and live peer presence (`Presence()`) over `BroadcastChannel`:

```go
package cookbook

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb/sync"
)

type Doc struct {
	ID        string
	Title     string
	UpdatedAt int64
}

func MultiTabDocs(
	ctx context.Context,
	db *idb.DB,
	codec idb.Codec[Doc],
	push func(context.Context, []idbsync.Mutation[Doc]) error,
	pull func(context.Context, int64) ([]Doc, []string, int64, error),
) h.Node {
	col := idbsync.NewCollection(ctx, idbsync.CollectionOptions[Doc]{
		DB:              db,
		Store:           "docs",
		Codec:           codec,
		Key:             func(d Doc) string { return d.ID },
		UpdatedAt:       func(d Doc) int64 { return d.UpdatedAt },
		Channel:         "cookbook-docs",
		ShareConnection: true,
		Push:            push,
		Pull:            pull,
		OnConflict:      idbsync.LastWriteWins(func(d Doc) int64 { return d.UpdatedAt }),
	})
	col.SetPresence("", "doc-1", "editing")

	return h.Section(
		h.P(h.Text(func(t *rx.Track) string {
			if col.IsLeader(t) {
				return "Tab role: Leader (owns server sync)"
			}
			return "Tab role: Follower (delegates to leader)"
		})),
		h.P(h.T("Active peers: "), h.TextInt(func(t *rx.Track) int { return len(col.Presence(t)) })),
		h.Ul(
			h.For(col.List(), func(_ context.Context, item rx.Read[Doc], _ rx.Read[int]) h.Node {
				return h.Li(h.Text(func(t *rx.Track) string { return item.Get(t).Title }))
			}),
		),
	)
}
```

For local-only multi-tab IndexedDB sync without a remote backend, use `idb.NewCollection`. For standalone coordination, use `realtime.NewLeaderElection(ctx, "channel")` and `realtime.NewPresence[T](ctx, "channel", opts)`.

---

## Recipe 8: Undo / Redo Editor (`rx.History[T]` + `h.Shortcut("Mod+Z", ...)`)

`rx.NewHistory` (and `rx.NewHistoryEqual` with `rx.WithMaxHistory`) provides an Owner-scoped undo/redo stack with tracked reads `Get(t)`, `CanUndo(t)`, and `CanRedo(t)`. Wire it directly to `h.Shortcut("Mod+Z", ...)` and `h.Shortcut("Mod+Shift+Z", ...)`:

```go
package cookbook

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func UndoableEditor(ctx context.Context) h.Node {
	hist := rx.NewHistoryEqual(ctx, "", func(a, b string) bool { return a == b }, rx.WithMaxHistory(50))

	return h.Div(
		h.Shortcut("Mod+Z", func(_ h.Event) { _ = hist.Undo() }),
		h.Shortcut("Mod+Shift+Z", func(_ h.Event) { _ = hist.Redo() }),
		h.Textarea(
			h.BindAttr("value", hist.Get),
			h.OnInput(func(e h.Event) { hist.Push(e.Value()) }),
		),
		h.Button(h.Type("button"), h.DisabledIf(rx.Not(hist.CanUndo)), h.Click(func() { _ = hist.Undo() }), h.T("Undo")),
		h.Button(h.Type("button"), h.DisabledIf(rx.Not(hist.CanRedo)), h.Click(func() { _ = hist.Redo() }), h.T("Redo")),
	)
}
```

---

## Recipe 9: Keyboard Shortcuts & Post-Commit Focus (`h.Shortcut`, `h.OnDocument`, `rx.AfterCommit`)

`h.Shortcut` ignores IME composition (`e.IsComposing()`) and calls `PreventDefault()` synchronously before your handler runs. When toggling a conditionally mounted input via `h.If`, schedule `ref.Focus()` inside `rx.AfterCommit(ctx, ...)` so focus moves only after the reactive flush and DOM commit finish:

```go
package cookbook

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func CommandPalette(ctx context.Context) h.Node {
	open := rx.New(false)
	query := rx.New("")
	var inputRef h.ElRef

	openPalette := func() {
		open.Set(true)
		rx.AfterCommit(ctx, func() {
			if open.Peek() {
				inputRef.Focus()
			}
		})
	}

	return h.Div(
		h.Shortcut("Mod+K", func(_ h.Event) { openPalette() }),
		h.OnDocument("keydown", func(e h.Event) {
			if e.Key() == "Escape" && open.Peek() {
				open.Set(false)
			}
		}),
		h.If(open.Get, func(_ context.Context) h.Node {
			return h.Div(
				h.Role("dialog"),
				h.Aria("label", "Command palette"),
				h.Input(h.Type("search"), h.Ref(&inputRef), h.BindValue(query)),
			)
		}),
	)
}
```

---

## Recipe 10: Headless Virtualized Sortable Grid (`virtual.List` + `rx.KeyedList` + `rx.NewSelector`)

Pair `virtual.List` (only viewport rows + `Overscan` mount into the DOM) with `rx.KeyedList`, `rx.NewSelector` (O(1) row selection highlights), `slices.SortFunc`, and WAI-ARIA `grid` / `columnheader` / `row` / `gridcell` roles:

```go
package cookbook

import (
	"cmp"
	"context"
	"slices"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

type MetricRow struct {
	ID    int
	Name  string
	Score int
}

func VirtualSortableGrid(ctx context.Context, initial []MetricRow) h.Node {
	rows := rx.NewKeyedList(initial, func(r MetricRow) int { return r.ID })
	selectedID := rx.New(-1)
	isSelected := rx.NewSelector(ctx, selectedID.Get)
	sortAsc := rx.New(false)

	toggleSortScore := func() {
		asc := !sortAsc.Peek()
		sortAsc.Set(asc)
		snap := rows.PeekAll()
		slices.SortFunc(snap, func(a, b MetricRow) int {
			if asc {
				return cmp.Compare(a.Score, b.Score)
			}
			return cmp.Compare(b.Score, a.Score)
		})
		rows.SetAll(snap)
	}

	return h.Div(
		h.Role("grid"),
		h.Div(
			h.Role("row"),
			h.Button(
				h.Type("button"),
				h.Role("columnheader"),
				h.BindAttr("aria-sort", func(t *rx.Track) string {
					if sortAsc.Get(t) {
						return "ascending"
					}
					return "descending"
				}),
				h.Click(toggleSortScore),
				h.T("Score"),
			),
		),
		virtual.List(ctx, rows, virtual.Options{ItemHeight: 36, Overscan: 6, ViewportHeight: 360}, func(_ context.Context, item rx.Read[MetricRow], _ rx.Read[int]) h.Node {
			id := item.Peek().ID
			return h.Div(
				h.Role("row"),
				h.BindAttr("aria-selected", func(t *rx.Track) string {
					if isSelected.IsSelected(t, id) {
						return "true"
					}
					return "false"
				}),
				css.When(func(t *rx.Track) bool { return isSelected.IsSelected(t, id) }, css.Bg("#dbeafe")),
				h.Click(func() { selectedID.Set(id) }),
				h.Span(h.Role("gridcell"), h.Text(func(t *rx.Track) string { return item.Get(t).Name })),
				h.Span(h.Role("gridcell"), h.TextInt(func(t *rx.Track) int { return item.Get(t).Score })),
			)
		}),
	)
}
```

---

## Recipe 11: Deterministic UI Simulation & Multi-Tab Fault Testing (`sim.NewHarness` + `testkit.MultiTab` + `testkit.BlockStorage`)

Combine `sim.NewHarness` (deterministic multi-seed stepping with automatic delta-debug trace shrinking) with `testkit.NewMultiTab` and `testkit.BlockStorage` to test multi-tab convergence and private-browsing fallback before shipping:

```go
package cookbook

import (
	"context"
	"math/rand/v2"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/sim"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

type draftSimModel struct {
	t   testing.TB
	mt  *testkit.MultiTab
	val string
}

func (m *draftSimModel) Reset(_ uint64) {
	if m.mt != nil {
		m.mt.Close()
	}
	m.mt = testkit.NewMultiTab(m.t, 2)
	m.val = ""
}

func (m *draftSimModel) GenerateStep(_ *rand.Rand, idx int) sim.Step {
	if idx%5 == 4 {
		return sim.Step{Index: idx, Tab: 0, Kind: sim.StepFault, Name: "block-storage"}
	}
	return sim.Step{Index: idx, Tab: idx % 2, Kind: sim.StepAction, Name: "save", Arg: "note"}
}

func (m *draftSimModel) Apply(step sim.Step) error {
	switch step.Kind {
	case sim.StepFault:
		m.mt.SetStorageBlocked(true)
	case sim.StepAction:
		sig := storage.LocalSignal(m.mt.Context(step.Tab), "sim:draft", "")
		sig.Set(step.Arg)
		m.val = step.Arg
	}
	return nil
}

func (m *draftSimModel) CheckInvariants() []sim.InvariantViolation {
	blockedCtx := testkit.BlockStorage(context.Background())
	fallback := storage.LocalSignal(blockedCtx, "sim:draft", "ok")
	if fallback.Peek() != "ok" {
		return []sim.InvariantViolation{{Name: "fallback_broken", Detail: "expected default when blocked"}}
	}
	return nil
}

func TestDraftSimulationAndBlockedStorage(t *testing.T) {
	m := &draftSimModel{t: t}
	h := sim.NewHarness(m, sim.Config{Seeds: 5, BaseSeed: 1, StepsPerSeed: 20})
	if rep := h.Run(); !rep.Passed() {
		t.Fatalf("simulation failed: %+v", rep.Failures[0].Violation)
	}
	if m.mt != nil {
		m.mt.TabA().AssertNoLeaks()
		m.mt.TabB().AssertNoLeaks()
	}
}
```

## Recipe 12: Password Hashing & TOTP Second Factor (`auth.HashPassword`, `auth.VerifyPassword`, `auth.VerifyTOTP`)

Native server builds only (`!js || !wasm`). Passwords are hashed with Argon2id (RFC 9106) in a PHC string, which carries its own salt and parameters, so a stored hash keeps working after the defaults change. The TOTP helpers implement RFC 6238 with a one-step skew and replay protection. Keep the last accepted step per user; it is what stops a code from being used twice.

```go
package example

import (
	"errors"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/auth"
)

// userStore is your own database layer.
type userStore interface {
	PasswordHash(userID string) string
	SetPasswordHash(userID, encoded string) error
	TOTPSecret(userID string) string
	// ClaimTOTPStep stores step only when it is greater than the stored one and
	// reports whether it did, in one atomic update, so that two requests with
	// the same code cannot both pass.
	ClaimTOTPStep(userID string, step int64) (bool, error)
	TOTPLastStep(userID string) int64
}

var errBadLogin = errors.New("wrong email, password or code")

// signUp stores the whole encoded string.
func signUp(store userStore, userID, password string) error {
	encoded, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	return store.SetPasswordHash(userID, encoded)
}

// signIn verifies the password, then upgrades a hash whose stored parameters
// are weaker than the current defaults.
func signIn(store userStore, userID, password string) error {
	ok, rehash, err := auth.VerifyPassword(store.PasswordHash(userID), password)
	if err != nil {
		return err // malformed stored hash; do not sign in
	}
	if !ok {
		return errBadLogin
	}
	if rehash {
		return signUp(store, userID, password)
	}
	return nil
}

// enrolTOTP returns a secret to store and a URI to show as a QR code.
func enrolTOTP(account string) (secret, uri string, err error) {
	secret, err = auth.NewTOTPSecret() // 160 bits, base32
	if err != nil {
		return "", "", err
	}
	return secret, auth.TOTPURI(secret, "Acme", account), nil
}

// checkTOTP accepts a code once and records the step it was accepted at.
func checkTOTP(store userStore, userID, code string) error {
	step, ok := auth.VerifyTOTP(store.TOTPSecret(userID), code, time.Now(), store.TOTPLastStep(userID))
	if !ok {
		return errBadLogin
	}
	claimed, err := store.ClaimTOTPStep(userID, step)
	if err != nil {
		return err
	}
	if !claimed {
		return errBadLogin
	}
	return nil
}
```

Defaults and limits:

- `HashPassword` uses Argon2id with 64 MiB, 3 passes and 4 lanes, a 16-byte random salt and a 32-byte hash. That is above OWASP's current minimum (19 MiB, 2 passes, 1 lane).
- `VerifyPassword` rejects a malformed string with `auth.ErrMalformedHash`. It accepts at most 256 MiB, 10 passes and 16 lanes, so a hostile stored value cannot exhaust memory. A wrong password returns `ok == false` with a nil error. `rehash` is true only when `ok` is true and the parameters are below the defaults.
- The default cost takes about 0.26 s to hash on the development machine (`BenchmarkHashPassword`, 18-core arm64, loaded by other work). Measure it on your own hardware and rate-limit login with `auth.AccountLockout`.
- `VerifyTOTP` takes a base32 secret of at least 160 bits and a six-digit code. It refuses any step at or before `lastStep`, and it returns the highest matching step. Store that value, not the wall-clock time.
- `TOTPURI` percent-encodes the issuer and account, so `:`, `/`, `?`, `&` and `#` in a name cannot change the URI's structure.

---

## Recipe 13: Unlock Encrypted Data with a Passkey (`auth.PasskeyPRF`)

A passkey signature proves who someone is, but it is not a key. The WebAuthn `prf` extension gives a secret that only this passkey can compute. Use it to wrap the key that encrypts the data on the device. No server is needed.

```go
package example

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"

	"github.com/monstercameron/GoWebFrameWerks/auth"
)

var errNoPRF = errors.New("this passkey cannot unlock data; keep the passcode")

// lock is what the app stores next to the encrypted data. Nothing in it is secret.
type lock struct {
	CredentialID []byte
	Salt         []byte
	Wrapped      []byte
}

// addPasskey makes a passkey and wraps dataKey with it.
func addPasskey(ctx context.Context, user auth.PasskeyUser, dataKey []byte) (*lock, error) {
	salt, challenge := make([]byte, 32), make([]byte, 32)
	_, _ = rand.Read(salt) // crypto/rand.Read never returns an error
	_, _ = rand.Read(challenge)
	made, err := auth.CreatePasskey(ctx, auth.PasskeyCreateOptions{
		RP:               auth.PasskeyRP{Name: "Notes"},
		User:             user,
		Challenge:        challenge,
		ResidentKey:      "required",
		UserVerification: "required",
		PRF:              &auth.PasskeyPRF{First: salt},
	})
	if err != nil {
		return nil, err
	}
	if !made.PRFEnabled {
		return nil, errNoPRF
	}
	l := &lock{CredentialID: made.RawID, Salt: salt}
	prf := made.PRF
	if prf == nil {
		// Many authenticators answer only at sign-in, so ask once more.
		if prf, err = l.ask(ctx); err != nil {
			return nil, err
		}
	}
	gcm, err := wrapper(prf)
	if err != nil {
		return nil, err
	}
	l.Wrapped = gcm.Seal(nil, nil, dataKey, nil)
	return l, nil
}

// unlock returns the data key after a fingerprint, face or PIN check.
func (l *lock) unlock(ctx context.Context) ([]byte, error) {
	prf, err := l.ask(ctx)
	if err != nil {
		return nil, err
	}
	gcm, err := wrapper(prf)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nil, l.Wrapped, nil)
}

func (l *lock) ask(ctx context.Context) (*auth.PasskeyPRF, error) {
	challenge := make([]byte, 32)
	_, _ = rand.Read(challenge)
	got, err := auth.RequestPasskey(ctx, auth.PasskeyRequestOptions{
		Challenge:        challenge,
		AllowCredentials: []auth.PasskeyDescriptor{{ID: l.CredentialID}},
		UserVerification: "required",
		PRF:              &auth.PasskeyPRF{First: l.Salt},
	})
	if err != nil {
		return nil, err
	}
	if got.PRF == nil {
		return nil, errNoPRF
	}
	return got.PRF, nil
}

// wrapper derives the wrapping key. The nonce is random and part of the output.
func wrapper(prf *auth.PasskeyPRF) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, prf.First, nil, "notes data key v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
```

- `PRFEnabled` and `PRF` are separate. After creation there are three cases: no PRF at all (`false`, `nil`), a PRF that answers only at sign-in (`true`, `nil`), and a result at once (`true`, not `nil`).
- **`PRF` results are key material.** Never log them, store them or send them to a server. The JSON of `PasskeyAttestation` and `PasskeyAssertion` leaves them out, encoding a result on its own is an error, and printing one shows `[redacted]`. Bytes that you copy out of `First` or `Second` have none of that protection.
- Do not post the browser's own `credential.toJSON()` to a server: that form includes the results.
- The salt is not secret, but without it the data stays locked. Keep it with the data. `Second` takes a second salt in the same sign-in, for changing to a new key.
- With several passkeys that have different salts, set `PRFByCredential` with `auth.EncodeBase64URL(id)` as the key, and list the same IDs in `AllowCredentials`.
- Keep another way in, such as the passcode. A deleted passkey takes its PRF with it.
- To test all three cases without hardware, use `fw_webauthn` with `prf` set to `none`, `signin` or `create`.

---

**Previous:** [&larr; 15 — Component Patterns &amp; Architecture](15-component-patterns.md) &middot; **Next:** [17 — Production Deployment Guide &rarr;](17-deployment-guide.md) &middot; **Up:** [Documentation Index](README.md)
