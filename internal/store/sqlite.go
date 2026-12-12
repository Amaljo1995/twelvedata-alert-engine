package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

func Open(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("mkdir data: %w", err)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	// WAL allows concurrent readers while one writer holds a transaction.
	// MaxOpenConns must be >1 or ApplyEvalTicks' write tx deadlocks ListBySymbol.
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(8)
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS rules (
  rule_id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  name TEXT NOT NULL,
  symbols_json TEXT NOT NULL,
  condition_json TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_rules_user ON rules(user_id);

CREATE TABLE IF NOT EXISTS rule_symbols (
  rule_id TEXT NOT NULL,
  symbol TEXT NOT NULL,
  PRIMARY KEY (rule_id, symbol)
);
CREATE INDEX IF NOT EXISTS idx_rule_symbols_symbol ON rule_symbols(symbol);

CREATE TABLE IF NOT EXISTS alerts (
  alert_id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  rule_id TEXT NOT NULL,
  symbol TEXT NOT NULL,
  triggered_at TEXT NOT NULL,
  detected_at TEXT NOT NULL,
  values_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_alerts_user_detected ON alerts(user_id, detected_at);

CREATE TABLE IF NOT EXISTS fire_state (
  rule_id TEXT NOT NULL,
  symbol TEXT NOT NULL,
  fired INTEGER NOT NULL DEFAULT 0,
  prev_json TEXT NOT NULL DEFAULT '{}',
  PRIMARY KEY (rule_id, symbol)
);

CREATE TABLE IF NOT EXISTS eval_ticks (
  symbol TEXT PRIMARY KEY,
  last_ts TEXT NOT NULL,
  last_price REAL NOT NULL
);

CREATE TABLE IF NOT EXISTS eval_candles (
  symbol TEXT NOT NULL,
  interval TEXT NOT NULL,
  start_unix INTEGER NOT NULL,
  close REAL NOT NULL,
  PRIMARY KEY (symbol, interval, start_unix)
);

CREATE TABLE IF NOT EXISTS eval_builders (
  symbol TEXT NOT NULL,
  interval TEXT NOT NULL,
  start_unix INTEGER NOT NULL,
  open REAL NOT NULL,
  high REAL NOT NULL,
  low REAL NOT NULL,
  close REAL NOT NULL,
  PRIMARY KEY (symbol, interval)
);
`)
	return err
}
