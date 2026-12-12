package store

import (
	"context"
	"database/sql"
)

type txKey struct{}

// WithTx attaches a transaction to ctx so repositories share one write batch.
func WithTx(ctx context.Context, tx *sql.Tx) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}

func txFrom(ctx context.Context) *sql.Tx {
	if ctx == nil {
		return nil
	}
	tx, _ := ctx.Value(txKey{}).(*sql.Tx)
	return tx
}

// Exec runs against the context transaction when present, otherwise db.
func Exec(ctx context.Context, db *sql.DB, query string, args ...any) (sql.Result, error) {
	if tx := txFrom(ctx); tx != nil {
		return tx.ExecContext(ctx, query, args...)
	}
	return db.ExecContext(ctx, query, args...)
}

// QueryRow runs against the context transaction when present, otherwise db.
func QueryRow(ctx context.Context, db *sql.DB, query string, args ...any) *sql.Row {
	if tx := txFrom(ctx); tx != nil {
		return tx.QueryRowContext(ctx, query, args...)
	}
	return db.QueryRowContext(ctx, query, args...)
}

// Query runs against the context transaction when present, otherwise db.
func Query(ctx context.Context, db *sql.DB, query string, args ...any) (*sql.Rows, error) {
	if tx := txFrom(ctx); tx != nil {
		return tx.QueryContext(ctx, query, args...)
	}
	return db.QueryContext(ctx, query, args...)
}
