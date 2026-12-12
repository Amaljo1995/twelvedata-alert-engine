package alert

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) DB() *sql.DB { return r.db }

func (r *Repository) Save(ctx context.Context, a Alert) error {
	valuesJSON, err := json.Marshal(a.Values)
	if err != nil {
		return err
	}
	_, err = store.Exec(ctx, r.db, `
INSERT INTO alerts(alert_id, user_id, rule_id, symbol, triggered_at, detected_at, values_json)
VALUES(?,?,?,?,?,?,?)`,
		a.AlertID, a.UserID, a.RuleID, a.Symbol, a.TriggeredAt, a.DetectedAt, string(valuesJSON))
	return err
}

func (r *Repository) ListSince(ctx context.Context, userID, since string) ([]Alert, error) {
	rows, err := store.Query(ctx, r.db, `
SELECT alert_id, user_id, rule_id, symbol, triggered_at, detected_at, values_json
FROM alerts WHERE user_id=? AND detected_at >= ? ORDER BY detected_at ASC`, userID, since)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Alert
	for rows.Next() {
		var a Alert
		var valuesJSON string
		if err := rows.Scan(&a.AlertID, &a.UserID, &a.RuleID, &a.Symbol, &a.TriggeredAt, &a.DetectedAt, &valuesJSON); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(valuesJSON), &a.Values)
		if a.Values == nil {
			a.Values = map[string]any{}
		}
		out = append(out, a)
	}
	if out == nil {
		out = []Alert{}
	}
	return out, rows.Err()
}

type FireStateRepo struct {
	db *sql.DB
}

func NewFireStateRepo(db *sql.DB) *FireStateRepo {
	return &FireStateRepo{db: db}
}

type FireState struct {
	Fired    bool
	PrevJSON string
}

func (r *FireStateRepo) Get(ctx context.Context, ruleID, symbol string) (FireState, error) {
	var fired int
	var prev string
	err := store.QueryRow(ctx, r.db, `SELECT fired, prev_json FROM fire_state WHERE rule_id=? AND symbol=?`, ruleID, symbol).
		Scan(&fired, &prev)
	if err == sql.ErrNoRows {
		return FireState{PrevJSON: "{}"}, nil
	}
	if err != nil {
		return FireState{}, err
	}
	return FireState{Fired: fired == 1, PrevJSON: prev}, nil
}

func (r *FireStateRepo) Put(ctx context.Context, ruleID, symbol string, st FireState) error {
	fired := 0
	if st.Fired {
		fired = 1
	}
	_, err := store.Exec(ctx, r.db, `
INSERT INTO fire_state(rule_id, symbol, fired, prev_json) VALUES(?,?,?,?)
ON CONFLICT(rule_id, symbol) DO UPDATE SET fired=excluded.fired, prev_json=excluded.prev_json`,
		ruleID, symbol, fired, st.PrevJSON)
	return err
}

type EvalTickRepo struct {
	db *sql.DB
}

func NewEvalTickRepo(db *sql.DB) *EvalTickRepo {
	return &EvalTickRepo{db: db}
}

func (r *EvalTickRepo) Last(ctx context.Context, symbol string) (ts time.Time, price float64, ok bool, err error) {
	var tsStr string
	err = store.QueryRow(ctx, r.db, `SELECT last_ts, last_price FROM eval_ticks WHERE symbol=?`, symbol).Scan(&tsStr, &price)
	if err == sql.ErrNoRows {
		return time.Time{}, 0, false, nil
	}
	if err != nil {
		return time.Time{}, 0, false, err
	}
	t, err := time.Parse(time.RFC3339Nano, tsStr)
	if err != nil {
		t, err = time.Parse(time.RFC3339, tsStr)
	}
	if err != nil {
		return time.Time{}, 0, false, fmt.Errorf("bad eval ts: %w", err)
	}
	return t, price, true, nil
}

func (r *EvalTickRepo) Put(ctx context.Context, symbol string, ts time.Time, price float64) error {
	_, err := store.Exec(ctx, r.db, `
INSERT INTO eval_ticks(symbol, last_ts, last_price) VALUES(?,?,?)
ON CONFLICT(symbol) DO UPDATE SET last_ts=excluded.last_ts, last_price=excluded.last_price`,
		symbol, ts.UTC().Format(time.RFC3339Nano), price)
	return err
}
