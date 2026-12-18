//go:build !js || !wasm

package db_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/db"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

type exampleItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func scanExampleItem(s db.Scanner) (exampleItem, error) {
	var item exampleItem
	err := s.Scan(&item.ID, &item.Name)
	return item, err
}

type exampleStore struct {
	mu    sync.Mutex
	items map[string]exampleItem
}

func newExampleDB() *sql.DB {
	return sql.OpenDB(&exampleConnector{
		store: &exampleStore{items: make(map[string]exampleItem)},
	})
}

type exampleDriver struct{}

func (exampleDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use sql.OpenDB")
}

type exampleConnector struct{ store *exampleStore }

func (c *exampleConnector) Connect(context.Context) (driver.Conn, error) {
	return &exampleConn{store: c.store}, nil
}

func (c *exampleConnector) Driver() driver.Driver { return exampleDriver{} }

type exampleConn struct {
	store  *exampleStore
	txSnap map[string]exampleItem
	inTx   bool
}

func (c *exampleConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unsupported") }
func (c *exampleConn) Close() error                        { return nil }
func (c *exampleConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *exampleConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	snap := make(map[string]exampleItem, len(c.store.items))
	for k, v := range c.store.items {
		snap[k] = v
	}
	c.txSnap = snap
	c.inTx = true
	return &exampleTx{conn: c}, nil
}

func (c *exampleConn) active() map[string]exampleItem {
	if c.inTx {
		return c.txSnap
	}
	return c.store.items
}

func (c *exampleConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if !c.inTx {
		c.store.mu.Lock()
		defer c.store.mu.Unlock()
	}
	if strings.HasPrefix(strings.TrimSpace(query), "INSERT INTO items") {
		id := args[0].Value.(string)
		name := args[1].Value.(string)
		c.active()[id] = exampleItem{ID: id, Name: name}
		return driver.RowsAffected(1), nil
	}
	return nil, errors.New("unsupported exec")
}

func (c *exampleConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if !c.inTx {
		c.store.mu.Lock()
		defer c.store.mu.Unlock()
	}
	table := c.active()
	var rows []exampleItem
	if strings.Contains(query, "WHERE id = ?") {
		if item, ok := table[args[0].Value.(string)]; ok {
			rows = append(rows, item)
		}
	} else {
		for _, item := range table {
			rows = append(rows, item)
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	}
	return &exampleRows{rows: rows}, nil
}

type exampleTx struct {
	conn *exampleConn
	done bool
}

func (tx *exampleTx) Commit() error {
	if tx.done {
		return sql.ErrTxDone
	}
	tx.done = true
	tx.conn.store.mu.Lock()
	tx.conn.store.items = tx.conn.txSnap
	tx.conn.store.mu.Unlock()
	tx.conn.txSnap = nil
	tx.conn.inTx = false
	return nil
}

func (tx *exampleTx) Rollback() error {
	if tx.done {
		return sql.ErrTxDone
	}
	tx.done = true
	tx.conn.txSnap = nil
	tx.conn.inTx = false
	return nil
}

type exampleRows struct {
	rows []exampleItem
	idx  int
}

func (r *exampleRows) Columns() []string { return []string{"id", "name"} }
func (r *exampleRows) Close() error      { return nil }
func (r *exampleRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	row := r.rows[r.idx]
	r.idx++
	dest[0] = row.ID
	dest[1] = row.Name
	return nil
}

func ExampleQuery() {
	ctx := context.Background()
	sqlDB := newExampleDB()
	defer sqlDB.Close()

	_, _ = db.Exec(ctx, sqlDB, "INSERT INTO items (id, name) VALUES (?, ?)", "i1", "Keyboard")
	_, _ = db.Exec(ctx, sqlDB, "INSERT INTO items (id, name) VALUES (?, ?)", "i2", "Mouse")

	all, err := db.Query(ctx, sqlDB, "SELECT id, name FROM items ORDER BY id", scanExampleItem)
	if err != nil {
		panic(err)
	}
	one, err := db.QueryOne(ctx, sqlDB, "SELECT id, name FROM items WHERE id = ?", scanExampleItem, "i2")
	if err != nil {
		panic(err)
	}

	fmt.Println(len(all), all[0].Name, one.Name)
	// Output:
	// 2 Keyboard Mouse
}

func ExampleInTx() {
	ctx := context.Background()
	sqlDB := newExampleDB()
	defer sqlDB.Close()

	_ = db.InTx(ctx, sqlDB, nil, func(txCtx context.Context, tx *sql.Tx) error {
		_, err := db.Exec(txCtx, tx, "INSERT INTO items (id, name) VALUES (?, ?)", "i1", "Committed")
		return err
	})

	_ = db.InTx(ctx, sqlDB, nil, func(txCtx context.Context, tx *sql.Tx) error {
		_, _ = db.Exec(txCtx, tx, "INSERT INTO items (id, name) VALUES (?, ?)", "i2", "RolledBack")
		return errors.New("abort")
	})

	items, err := db.Query(ctx, sqlDB, "SELECT id, name FROM items ORDER BY id", scanExampleItem)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(items), items[0].Name)
	// Output:
	// 1 Committed
}

func ExampleBindQuery() {
	ctx := context.Background()
	sqlDB := newExampleDB()
	defer sqlDB.Close()

	reg := rpc.NewRegistry()
	createItem := rpc.Action[exampleItem, exampleItem](reg, "items.create")
	listItems := rpc.Query[struct{}, []exampleItem](reg, "items.list", rpc.AllowGET())

	db.BindAction(reg, createItem, sqlDB, func(ctx context.Context, q db.Queryer, in exampleItem) (exampleItem, error) {
		if _, err := db.Exec(ctx, q, "INSERT INTO items (id, name) VALUES (?, ?)", in.ID, in.Name); err != nil {
			return exampleItem{}, err
		}
		return db.QueryOne(ctx, q, "SELECT id, name FROM items WHERE id = ?", scanExampleItem, in.ID)
	})
	db.BindQuery(reg, listItems, sqlDB, func(ctx context.Context, q db.Queryer, _ struct{}) ([]exampleItem, error) {
		return db.Query(ctx, q, "SELECT id, name FROM items ORDER BY id", scanExampleItem)
	})

	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	httpCtx := rpc.WithBaseURL(ctx, srv.URL)
	httpCtx = rpc.WithHTTPClient(httpCtx, srv.Client())
	created, err := createItem.Call(httpCtx, exampleItem{ID: "i1", Name: "Monitor"})
	if err != nil {
		panic(err)
	}

	ssrCtx := rpc.WithSSRDispatch(ctx, reg, httptest.NewRequest(http.MethodGet, "/", nil))
	listed, err := listItems.Call(ssrCtx, struct{}{})
	if err != nil {
		panic(err)
	}

	fmt.Println(created.Name, len(listed), listed[0].ID)
	// Output:
	// Monitor 1 i1
}
