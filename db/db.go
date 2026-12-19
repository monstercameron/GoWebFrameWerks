//go:build !js || !wasm

package db

import (
	"context"
	"database/sql"
	"errors"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

var (
	// ErrNilQueryer indicates a nil Queryer was passed to Query, QueryOne, or Exec.
	ErrNilQueryer = errors.New("db: queryer is nil")
	// ErrNilScanner indicates a nil row scanner function was passed to Query or QueryOne.
	ErrNilScanner = errors.New("db: row scanner is nil")
	// ErrNilDB indicates a nil *sql.DB was passed to InTx.
	ErrNilDB = errors.New("db: sql.DB is nil")
	// ErrNilTxFunc indicates a nil transaction callback was passed to InTx.
	ErrNilTxFunc = errors.New("db: transaction function is nil")
)

// Scanner is satisfied by both *sql.Row and *sql.Rows, allowing a single
// zero-reflection row scanner function to be shared across Query and QueryOne.
type Scanner interface {
	Scan(dest ...any) error
}

// RowScanner decodes a single SQL row into a typed value of type T without reflection.
type RowScanner[T any] = func(Scanner) (T, error)

// Queryer is the minimal context-aware database execution interface satisfied
// by *sql.DB, *sql.Tx, and *sql.Conn.
type Queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

var (
	_ Scanner = (*sql.Row)(nil)
	_ Scanner = (*sql.Rows)(nil)
	_ Queryer = (*sql.DB)(nil)
	_ Queryer = (*sql.Tx)(nil)
	_ Queryer = (*sql.Conn)(nil)
)

// Query executes sqlStr against q with args and scans every returned row into a
// typed slice []T using scan. It always closes the underlying *sql.Rows and
// returns a non-nil empty slice when zero rows match (so JSON encoding emits []
// rather than null).
func Query[T any](ctx context.Context, q Queryer, sqlStr string, scan func(Scanner) (T, error), args ...any) (res []T, retErr error) {
	if q == nil {
		return nil, ErrNilQueryer
	}
	if scan == nil {
		return nil, ErrNilScanner
	}
	if ctx == nil {
		ctx = context.Background()
	}

	rows, err := q.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && retErr == nil {
			retErr = closeErr
		}
	}()

	out := make([]T, 0)
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// QueryOne executes sqlStr against q with args and scans a single row into T
// using scan. If no row matches, scan(row) returns sql.ErrNoRows.
func QueryOne[T any](ctx context.Context, q Queryer, sqlStr string, scan func(Scanner) (T, error), args ...any) (T, error) {
	var zero T
	if q == nil {
		return zero, ErrNilQueryer
	}
	if scan == nil {
		return zero, ErrNilScanner
	}
	if ctx == nil {
		ctx = context.Background()
	}

	row := q.QueryRowContext(ctx, sqlStr, args...)
	return scan(row)
}

// Exec executes a non-query statement (INSERT, UPDATE, DELETE, DDL) against q.
func Exec(ctx context.Context, q Queryer, sqlStr string, args ...any) (sql.Result, error) {
	if q == nil {
		return nil, ErrNilQueryer
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return q.ExecContext(ctx, sqlStr, args...)
}

// InTx runs fn inside a database transaction begun on sqlDB with opts.
// If fn returns a non-nil error or panics, the transaction is automatically
// rolled back (and panics are re-raised). If fn returns nil, the transaction
// is committed.
func InTx(ctx context.Context, sqlDB *sql.DB, opts *sql.TxOptions, fn func(ctx context.Context, tx *sql.Tx) error) (retErr error) {
	if sqlDB == nil {
		return ErrNilDB
	}
	if fn == nil {
		return ErrNilTxFunc
	}
	if ctx == nil {
		ctx = context.Background()
	}

	tx, err := sqlDB.BeginTx(ctx, opts)
	if err != nil {
		return err
	}

	committed := false
	defer func() {
		if rec := recover(); rec != nil {
			_ = tx.Rollback()
			panic(rec)
		}
		if !committed {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) && retErr == nil {
				retErr = rbErr
			}
		}
	}()

	if err := fn(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

// BindQuery bridges a typed SQL query function directly onto a typed
// *rpc.QueryDef[In, Out] handler in reg.
func BindQuery[In, Out any](
	reg rpc.Registrar,
	def *rpc.QueryDef[In, Out],
	q Queryer,
	fn func(ctx context.Context, q Queryer, in In) (Out, error),
) {
	if q == nil {
		panic(errcode.New(errcode.DBInvalidArgument, "db.BindQuery: queryer is nil", nil))
	}
	if fn == nil {
		panic(errcode.New(errcode.DBInvalidArgument, "db.BindQuery: handler func is nil", nil))
	}
	rpc.Handle(reg, def, func(ctx context.Context, in In) (Out, error) {
		return fn(ctx, q, in)
	})
}

// BindAction bridges a typed SQL mutation function directly onto a typed
// *rpc.ActionDef[In, Out] handler in reg.
func BindAction[In, Out any](
	reg rpc.Registrar,
	def *rpc.ActionDef[In, Out],
	q Queryer,
	fn func(ctx context.Context, q Queryer, in In) (Out, error),
) {
	if q == nil {
		panic(errcode.New(errcode.DBInvalidArgument, "db.BindAction: queryer is nil", nil))
	}
	if fn == nil {
		panic(errcode.New(errcode.DBInvalidArgument, "db.BindAction: handler func is nil", nil))
	}
	rpc.Handle(reg, def, func(ctx context.Context, in In) (Out, error) {
		return fn(ctx, q, in)
	})
}
