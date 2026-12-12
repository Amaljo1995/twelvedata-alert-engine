package alert

import (
	"context"
	"database/sql"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

// StoredBar is a closed EVAL candle (only the close feeds indicators).
type StoredBar struct {
	Interval string
	Start    time.Time
	Close    float64
}

// StoredBuilder is the forming EVAL candle for one interval.
type StoredBuilder struct {
	Interval               string
	Start                  time.Time
	Open, High, Low, Close float64
}

// EvalCandleRepo persists EVAL candle history so stream indicators on EVAL:
// symbols survive a restart (they have no API to warm up from).
type EvalCandleRepo struct{ db *sql.DB }

func NewEvalCandleRepo(db *sql.DB) *EvalCandleRepo { return &EvalCandleRepo{db: db} }

func (r *EvalCandleRepo) SaveBar(ctx context.Context, symbol string, b StoredBar) error {
	_, err := store.Exec(ctx, r.db, `
INSERT INTO eval_candles(symbol, interval, start_unix, close) VALUES(?,?,?,?)
ON CONFLICT(symbol, interval, start_unix) DO UPDATE SET close=excluded.close`,
		symbol, b.Interval, b.Start.Unix(), b.Close)
	return err
}

// PruneBefore drops bars older than the oldest one the engine still keeps.
func (r *EvalCandleRepo) PruneBefore(ctx context.Context, symbol, interval string, start time.Time) error {
	_, err := store.Exec(ctx, r.db,
		`DELETE FROM eval_candles WHERE symbol=? AND interval=? AND start_unix<?`,
		symbol, interval, start.Unix())
	return err
}

func (r *EvalCandleRepo) PutBuilder(ctx context.Context, symbol string, b StoredBuilder) error {
	_, err := store.Exec(ctx, r.db, `
INSERT INTO eval_builders(symbol, interval, start_unix, open, high, low, close) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(symbol, interval) DO UPDATE SET start_unix=excluded.start_unix, open=excluded.open,
  high=excluded.high, low=excluded.low, close=excluded.close`,
		symbol, b.Interval, b.Start.Unix(), b.Open, b.High, b.Low, b.Close)
	return err
}

// Load returns a symbol's closed bars (oldest first) and forming candles.
func (r *EvalCandleRepo) Load(ctx context.Context, symbol string) ([]StoredBar, []StoredBuilder, error) {
	rows, err := store.Query(ctx, r.db,
		`SELECT interval, start_unix, close FROM eval_candles WHERE symbol=? ORDER BY interval, start_unix`, symbol)
	if err != nil {
		return nil, nil, err
	}
	var bars []StoredBar
	for rows.Next() {
		var b StoredBar
		var start int64
		if err := rows.Scan(&b.Interval, &start, &b.Close); err != nil {
			_ = rows.Close()
			return nil, nil, err
		}
		b.Start = time.Unix(start, 0).UTC()
		bars = append(bars, b)
	}
	if err := rows.Close(); err != nil {
		return nil, nil, err
	}
	rows, err = store.Query(ctx, r.db,
		`SELECT interval, start_unix, open, high, low, close FROM eval_builders WHERE symbol=?`, symbol)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	var builders []StoredBuilder
	for rows.Next() {
		var b StoredBuilder
		var start int64
		if err := rows.Scan(&b.Interval, &start, &b.Open, &b.High, &b.Low, &b.Close); err != nil {
			return nil, nil, err
		}
		b.Start = time.Unix(start, 0).UTC()
		builders = append(builders, b)
	}
	return bars, builders, rows.Err()
}
