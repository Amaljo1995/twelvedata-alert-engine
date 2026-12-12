package rule

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Create(ctx context.Context, rule Rule) error {
	symbolsJSON, err := json.Marshal(rule.Symbols)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
INSERT INTO rules(rule_id, user_id, name, symbols_json, condition_json, created_at)
VALUES(?,?,?,?,?,?)`,
		rule.RuleID, rule.UserID, rule.Name, string(symbolsJSON), string(rule.Condition), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	for _, sym := range rule.Symbols {
		if _, err := tx.ExecContext(ctx, `INSERT INTO rule_symbols(rule_id, symbol) VALUES(?,?)`, rule.RuleID, sym); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) ListByUser(ctx context.Context, userID string) ([]Rule, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT rule_id, user_id, name, symbols_json, condition_json FROM rules WHERE user_id=? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Rule
	for rows.Next() {
		var rule Rule
		var symbolsJSON string
		var cond string
		if err := rows.Scan(&rule.RuleID, &rule.UserID, &rule.Name, &symbolsJSON, &cond); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(symbolsJSON), &rule.Symbols)
		rule.Condition = json.RawMessage(cond)
		out = append(out, rule)
	}
	if out == nil {
		out = []Rule{}
	}
	return out, rows.Err()
}

func (r *Repository) Get(ctx context.Context, userID, ruleID string) (Rule, error) {
	var rule Rule
	var symbolsJSON, cond string
	err := r.db.QueryRowContext(ctx, `
SELECT rule_id, user_id, name, symbols_json, condition_json FROM rules WHERE user_id=? AND rule_id=?`,
		userID, ruleID).Scan(&rule.RuleID, &rule.UserID, &rule.Name, &symbolsJSON, &cond)
	if err == sql.ErrNoRows {
		return Rule{}, fmt.Errorf("rule not found")
	}
	if err != nil {
		return Rule{}, err
	}
	_ = json.Unmarshal([]byte(symbolsJSON), &rule.Symbols)
	rule.Condition = json.RawMessage(cond)
	return rule, nil
}

func (r *Repository) Delete(ctx context.Context, userID, ruleID string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM rules WHERE user_id=? AND rule_id=?`, userID, ruleID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("rule not found")
	}
	_, _ = tx.ExecContext(ctx, `DELETE FROM rule_symbols WHERE rule_id=?`, ruleID)
	_, _ = tx.ExecContext(ctx, `DELETE FROM fire_state WHERE rule_id=?`, ruleID)
	return tx.Commit()
}

func (r *Repository) ListBySymbol(ctx context.Context, symbol string) ([]Rule, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT r.rule_id, r.user_id, r.name, r.symbols_json, r.condition_json
FROM rules r
JOIN rule_symbols rs ON rs.rule_id = r.rule_id
WHERE rs.symbol = ?`, symbol)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Rule
	for rows.Next() {
		var rule Rule
		var symbolsJSON, cond string
		if err := rows.Scan(&rule.RuleID, &rule.UserID, &rule.Name, &symbolsJSON, &cond); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(symbolsJSON), &rule.Symbols)
		rule.Condition = json.RawMessage(cond)
		out = append(out, rule)
	}
	return out, rows.Err()
}

func (r *Repository) AllSymbols(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT symbol FROM rule_symbols WHERE symbol NOT LIKE 'EVAL:%'`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
