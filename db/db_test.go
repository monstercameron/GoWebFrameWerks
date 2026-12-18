//go:build !js || !wasm

package db_test

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/db"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// --- Pure-stdlib in-memory database/sql/driver mock ---

type memNoteRow struct {
	id     string
	title  string
	body   string
	folder string
}

type memSQLStore struct {
	mu    sync.Mutex
	notes map[string]memNoteRow
}

func newMemSQLDB(t *testing.T) *sql.DB {
	t.Helper()
	store := &memSQLStore{notes: make(map[string]memNoteRow)}
	sqlDB := sql.OpenDB(&memConnector{store: store})
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB
}

type memDriver struct{}

func (memDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use sql.OpenDB with memConnector")
}

type memConnector struct {
	store *memSQLStore
}

func (c *memConnector) Connect(context.Context) (driver.Conn, error) {
	return &memConn{store: c.store}, nil
}

func (c *memConnector) Driver() driver.Driver { return memDriver{} }

type memConn struct {
	store  *memSQLStore
	txSnap map[string]memNoteRow
	inTx   bool
}

func (c *memConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepared statements not implemented in test mock")
}

func (c *memConn) Close() error { return nil }

func (c *memConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *memConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	snap := make(map[string]memNoteRow, len(c.store.notes))
	for k, v := range c.store.notes {
		snap[k] = v
	}
	c.txSnap = snap
	c.inTx = true
	return &memTx{conn: c}, nil
}

func (c *memConn) activeMap() map[string]memNoteRow {
	if c.inTx {
		return c.txSnap
	}
	return c.store.notes
}

func (c *memConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.inTx {
		c.store.mu.Lock()
		defer c.store.mu.Unlock()
	}
	table := c.activeMap()
	q := strings.TrimSpace(query)

	switch {
	case strings.HasPrefix(q, "INSERT INTO notes"):
		if len(args) != 4 {
			return nil, errors.New("INSERT expects 4 args")
		}
		row := memNoteRow{
			id:     args[0].Value.(string),
			title:  args[1].Value.(string),
			body:   args[2].Value.(string),
			folder: args[3].Value.(string),
		}
		table[row.id] = row
		return driver.RowsAffected(1), nil

	case strings.HasPrefix(q, "UPDATE notes SET title = ? WHERE id = ?"):
		if len(args) != 2 {
			return nil, errors.New("UPDATE expects 2 args")
		}
		title := args[0].Value.(string)
		id := args[1].Value.(string)
		row, ok := table[id]
		if !ok {
			return driver.RowsAffected(0), nil
		}
		row.title = title
		table[id] = row
		return driver.RowsAffected(1), nil

	case strings.HasPrefix(q, "DELETE FROM notes WHERE id = ?"):
		if len(args) != 1 {
			return nil, errors.New("DELETE expects 1 arg")
		}
		id := args[0].Value.(string)
		if _, ok := table[id]; !ok {
			return driver.RowsAffected(0), nil
		}
		delete(table, id)
		return driver.RowsAffected(1), nil

	default:
		return nil, errors.New("unsupported exec query: " + q)
	}
}

func (c *memConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.inTx {
		c.store.mu.Lock()
		defer c.store.mu.Unlock()
	}
	table := c.activeMap()
	q := strings.TrimSpace(query)

	var matched []memNoteRow
	switch {
	case strings.Contains(q, "WHERE folder = ?"):
		if len(args) != 1 {
			return nil, errors.New("SELECT by folder expects 1 arg")
		}
		folder := args[0].Value.(string)
		for _, r := range table {
			if r.folder == folder {
				matched = append(matched, r)
			}
		}
	case strings.Contains(q, "WHERE id = ?"):
		if len(args) != 1 {
			return nil, errors.New("SELECT by id expects 1 arg")
		}
		id := args[0].Value.(string)
		if r, ok := table[id]; ok {
			matched = append(matched, r)
		}
	case strings.HasPrefix(q, "SELECT id, title, body, folder FROM notes"):
		for _, r := range table {
			matched = append(matched, r)
		}
	default:
		return nil, errors.New("unsupported select query: " + q)
	}

	sort.Slice(matched, func(i, j int) bool {
		return matched[i].id < matched[j].id
	})
	return &memRows{rows: matched}, nil
}

type memTx struct {
	conn *memConn
	done bool
}

func (tx *memTx) Commit() error {
	if tx.done {
		return sql.ErrTxDone
	}
	tx.done = true
	tx.conn.store.mu.Lock()
	tx.conn.store.notes = tx.conn.txSnap
	tx.conn.store.mu.Unlock()
	tx.conn.txSnap = nil
	tx.conn.inTx = false
	return nil
}

func (tx *memTx) Rollback() error {
	if tx.done {
		return sql.ErrTxDone
	}
	tx.done = true
	tx.conn.txSnap = nil
	tx.conn.inTx = false
	return nil
}

type memRows struct {
	rows []memNoteRow
	idx  int
}

func (r *memRows) Columns() []string { return []string{"id", "title", "body", "folder"} }
func (r *memRows) Close() error      { return nil }
func (r *memRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	row := r.rows[r.idx]
	r.idx++
	dest[0] = row.id
	dest[1] = row.title
	dest[2] = row.body
	dest[3] = row.folder
	return nil
}

// --- Domain types and zero-reflection scanner ---

type Note struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Folder string `json:"folder"`
}

func scanNote(s db.Scanner) (Note, error) {
	var n Note
	err := s.Scan(&n.ID, &n.Title, &n.Body, &n.Folder)
	return n, err
}

type ListNotesIn struct {
	Folder string `json:"folder"`
}

// --- End-to-end tests ---

func TestSQLToRPCToDOMEndToEnd(t *testing.T) {
	ctx := context.Background()
	sqlDB := newMemSQLDB(t)

	// Seed notes through db.Exec.
	seed := []Note{
		{ID: "n1", Title: "Architecture", Body: "Zero-codegen SQL", Folder: "work"},
		{ID: "n2", Title: "Groceries", Body: "Coffee beans", Folder: "personal"},
		{ID: "n3", Title: "Sync Engine", Body: "Local-first IDB", Folder: "work"},
	}
	for _, n := range seed {
		res, err := db.Exec(ctx, sqlDB, "INSERT INTO notes (id, title, body, folder) VALUES (?, ?, ?, ?)", n.ID, n.Title, n.Body, n.Folder)
		if err != nil {
			t.Fatalf("Exec insert %s failed: %v", n.ID, err)
		}
		if affected, err := res.RowsAffected(); err != nil || affected != 1 {
			t.Fatalf("RowsAffected = (%d, %v), want (1, nil)", affected, err)
		}
	}

	// Verify direct db.Query[Note] and db.QueryOne[Note].
	workNotes, err := db.Query(ctx, sqlDB, "SELECT id, title, body, folder FROM notes WHERE folder = ? ORDER BY id", scanNote, "work")
	if err != nil {
		t.Fatalf("db.Query failed: %v", err)
	}
	if len(workNotes) != 2 || workNotes[0].ID != "n1" || workNotes[1].ID != "n3" {
		t.Fatalf("workNotes = %+v, want [n1 n3]", workNotes)
	}

	// Empty query returns non-nil empty slice so JSON encodes [].
	emptyNotes, err := db.Query(ctx, sqlDB, "SELECT id, title, body, folder FROM notes WHERE folder = ? ORDER BY id", scanNote, "archived")
	if err != nil {
		t.Fatalf("empty db.Query failed: %v", err)
	}
	if emptyNotes == nil || len(emptyNotes) != 0 {
		t.Fatalf("emptyNotes = %#v, want non-nil empty slice", emptyNotes)
	}

	one, err := db.QueryOne(ctx, sqlDB, "SELECT id, title, body, folder FROM notes WHERE id = ?", scanNote, "n2")
	if err != nil || one.Title != "Groceries" {
		t.Fatalf("db.QueryOne(n2) = (%+v, %v), want Groceries", one, err)
	}
	if _, err := db.QueryOne(ctx, sqlDB, "SELECT id, title, body, folder FROM notes WHERE id = ?", scanNote, "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("db.QueryOne(missing) err = %v, want sql.ErrNoRows", err)
	}

	// Bridge typed SQL queries and actions directly into rpc.Registry.
	reg := rpc.NewRegistry()
	listNotes := rpc.Query[ListNotesIn, []Note](reg, "notes.list", rpc.AllowGET())
	createNote := rpc.Action[Note, Note](reg, "notes.create")

	db.BindQuery(reg, listNotes, sqlDB, func(ctx context.Context, q db.Queryer, in ListNotesIn) ([]Note, error) {
		return db.Query(ctx, q, "SELECT id, title, body, folder FROM notes WHERE folder = ? ORDER BY id", scanNote, in.Folder)
	})
	db.BindAction(reg, createNote, sqlDB, func(ctx context.Context, q db.Queryer, in Note) (Note, error) {
		if _, err := db.Exec(ctx, q, "INSERT INTO notes (id, title, body, folder) VALUES (?, ?, ?, ?)", in.ID, in.Title, in.Body, in.Folder); err != nil {
			return Note{}, err
		}
		return db.QueryOne(ctx, q, "SELECT id, title, body, folder FROM notes WHERE id = ?", scanNote, in.ID)
	})

	// 1. Verify typed RPC HTTP round-trip (/notes.create -> /notes.list).
	handler := reg.HTTPHandler()
	createPayload, _ := json.Marshal(Note{ID: "n4", Title: "Typed DOM", Body: "Compiled end-to-end", Folder: "work"})
	reqCreate := httptest.NewRequest(http.MethodPost, "/_fw/rpc/notes.create", bytes.NewReader(createPayload))
	reqCreate.Header.Set("Content-Type", "application/json")
	recCreate := httptest.NewRecorder()
	handler.ServeHTTP(recCreate, reqCreate)
	if recCreate.Code != http.StatusOK {
		t.Fatalf("POST notes.create status=%d body=%s", recCreate.Code, recCreate.Body.String())
	}

	listPayload, _ := json.Marshal(ListNotesIn{Folder: "work"})
	reqList := httptest.NewRequest(http.MethodPost, "/_fw/rpc/notes.list", bytes.NewReader(listPayload))
	reqList.Header.Set("Content-Type", "application/json")
	recList := httptest.NewRecorder()
	handler.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("POST notes.list status=%d body=%s", recList.Code, recList.Body.String())
	}
	var httpNotes []Note
	if err := json.Unmarshal(recList.Body.Bytes(), &httpNotes); err != nil {
		t.Fatalf("unmarshal notes.list response: %v", err)
	}
	if len(httpNotes) != 3 || httpNotes[2].ID != "n4" {
		t.Fatalf("httpNotes = %+v, want 3 work notes ending with n4", httpNotes)
	}

	// 2. Verify full end-to-end SSR dispatch -> typed QueryDef.Call -> h.* UI rendering.
	ssrCtx := rpc.WithSSRDispatch(ctx, reg, httptest.NewRequest(http.MethodGet, "/notes", nil))
	fetched, err := listNotes.Call(ssrCtx, ListNotesIn{Folder: "work"})
	if err != nil {
		t.Fatalf("listNotes.Call via SSR dispatch failed: %v", err)
	}

	notesList := rx.NewKeyedListEqual(fetched, func(n Note) string { return n.ID }, func(a, b Note) bool { return a == b })
	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Section(
			h.Attr("data-testid", "notes-panel"),
			h.H1(h.T("Work Notes")),
			h.Ul(
				h.For(notesList, func(_ context.Context, item rx.Read[Note], _ rx.Read[int]) h.Node {
					return h.Li(
						h.Attr("data-note-id", item.Peek().ID),
						h.Strong(h.BindText(func(tr *rx.Track) string { return item.Get(tr).Title })),
						h.Span(h.T(": ")),
						h.Span(h.BindText(func(tr *rx.Track) string { return item.Get(tr).Body })),
					)
				}),
			),
		)
	})

	html := dom.HTML()
	for _, want := range []string{"Work Notes", "Architecture", "Zero-codegen SQL", "Sync Engine", "Typed DOM", "Compiled end-to-end"} {
		if !strings.Contains(html, want) {
			t.Fatalf("rendered DOM HTML missing %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "Groceries") {
		t.Fatalf("rendered DOM HTML should not contain personal note Groceries:\n%s", html)
	}
}

func TestInTxCommitRollbackAndPanicRecovery(t *testing.T) {
	ctx := context.Background()
	sqlDB := newMemSQLDB(t)

	// 1. Commit path persists all statements atomically.
	err := db.InTx(ctx, sqlDB, nil, func(txCtx context.Context, tx *sql.Tx) error {
		if _, err := db.Exec(txCtx, tx, "INSERT INTO notes (id, title, body, folder) VALUES (?, ?, ?, ?)", "tx1", "Committed A", "Body A", "tx"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, tx, "INSERT INTO notes (id, title, body, folder) VALUES (?, ?, ?, ?)", "tx2", "Committed B", "Body B", "tx"); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("InTx commit failed: %v", err)
	}
	committed, err := db.Query(ctx, sqlDB, "SELECT id, title, body, folder FROM notes WHERE folder = ? ORDER BY id", scanNote, "tx")
	if err != nil || len(committed) != 2 {
		t.Fatalf("after commit got (%+v, %v), want 2 notes", committed, err)
	}

	// 2. Error rollback path discards writes inside tx.
	wantErr := errors.New("business rule violation")
	err = db.InTx(ctx, sqlDB, nil, func(txCtx context.Context, tx *sql.Tx) error {
		if _, err := db.Exec(txCtx, tx, "INSERT INTO notes (id, title, body, folder) VALUES (?, ?, ?, ?)", "tx3", "Should Rollback", "Body C", "tx"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, tx, "UPDATE notes SET title = ? WHERE id = ?", "Mutated", "tx1"); err != nil {
			return err
		}
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("InTx error = %v, want %v", err, wantErr)
	}
	afterRollback, err := db.Query(ctx, sqlDB, "SELECT id, title, body, folder FROM notes WHERE folder = ? ORDER BY id", scanNote, "tx")
	if err != nil || len(afterRollback) != 2 || afterRollback[0].Title != "Committed A" {
		t.Fatalf("after error rollback got (%+v, %v), want unchanged [tx1(Committed A), tx2]", afterRollback, err)
	}

	// 3. Panic rollback path discards writes AND re-raises the original panic.
	var panicked any
	func() {
		defer func() { panicked = recover() }()
		_ = db.InTx(ctx, sqlDB, nil, func(txCtx context.Context, tx *sql.Tx) error {
			_, _ = db.Exec(txCtx, tx, "INSERT INTO notes (id, title, body, folder) VALUES (?, ?, ?, ?)", "tx4", "Panic Note", "Body D", "tx")
			panic("boom in tx")
		})
	}()
	if panicked != "boom in tx" {
		t.Fatalf("recovered panic = %v, want %q", panicked, "boom in tx")
	}
	afterPanic, err := db.Query(ctx, sqlDB, "SELECT id, title, body, folder FROM notes WHERE folder = ? ORDER BY id", scanNote, "tx")
	if err != nil || len(afterPanic) != 2 {
		t.Fatalf("after panic rollback got (%+v, %v), want 2 notes", afterPanic, err)
	}
}

func TestNilGuardErrors(t *testing.T) {
	ctx := context.Background()
	sqlDB := newMemSQLDB(t)

	if _, err := db.Query[Note](ctx, nil, "SELECT 1", scanNote); !errors.Is(err, db.ErrNilQueryer) {
		t.Fatalf("Query(nil q) = %v, want ErrNilQueryer", err)
	}
	if _, err := db.Query[Note](ctx, sqlDB, "SELECT 1", nil); !errors.Is(err, db.ErrNilScanner) {
		t.Fatalf("Query(nil scan) = %v, want ErrNilScanner", err)
	}
	if _, err := db.QueryOne[Note](ctx, nil, "SELECT 1", scanNote); !errors.Is(err, db.ErrNilQueryer) {
		t.Fatalf("QueryOne(nil q) = %v, want ErrNilQueryer", err)
	}
	if _, err := db.QueryOne[Note](ctx, sqlDB, "SELECT 1", nil); !errors.Is(err, db.ErrNilScanner) {
		t.Fatalf("QueryOne(nil scan) = %v, want ErrNilScanner", err)
	}
	if _, err := db.Exec(ctx, nil, "DELETE FROM notes"); !errors.Is(err, db.ErrNilQueryer) {
		t.Fatalf("Exec(nil q) = %v, want ErrNilQueryer", err)
	}
	if err := db.InTx(ctx, nil, nil, func(context.Context, *sql.Tx) error { return nil }); !errors.Is(err, db.ErrNilDB) {
		t.Fatalf("InTx(nil db) = %v, want ErrNilDB", err)
	}
	if err := db.InTx(ctx, sqlDB, nil, nil); !errors.Is(err, db.ErrNilTxFunc) {
		t.Fatalf("InTx(nil fn) = %v, want ErrNilTxFunc", err)
	}
}
