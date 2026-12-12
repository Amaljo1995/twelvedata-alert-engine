package news

import (
	"context"
	"database/sql"
	"time"
)

// Repository persists the newest news item seen per symbol, so a restart
// neither re-alerts old items nor misses items published while the engine was
// down (they are newer than the stored one and get processed on the next poll).
type Repository struct {
	db *sql.DB
}

// Seen is the newest news item already processed for a symbol.
type Seen struct {
	ID          string
	PublishedAt time.Time
}

func NewRepository(ctx context.Context, db *sql.DB) (*Repository, error) {
	_, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS news_seen (
  symbol TEXT PRIMARY KEY,
  last_id TEXT NOT NULL,
  last_published_at TEXT NOT NULL
)`)
	if err != nil {
		return nil, err
	}
	return &Repository{db: db}, nil
}

func (r *Repository) Get(ctx context.Context, symbol string) (Seen, bool, error) {
	var s Seen
	var published string
	err := r.db.QueryRowContext(ctx, `SELECT last_id, last_published_at FROM news_seen WHERE symbol=?`, symbol).
		Scan(&s.ID, &published)
	if err == sql.ErrNoRows {
		return Seen{}, false, nil
	}
	if err != nil {
		return Seen{}, false, err
	}
	s.PublishedAt, err = time.Parse(time.RFC3339Nano, published)
	return s, err == nil, err
}

func (r *Repository) Put(ctx context.Context, symbol string, s Seen) error {
	_, err := r.db.ExecContext(ctx, `
INSERT INTO news_seen(symbol, last_id, last_published_at) VALUES(?,?,?)
ON CONFLICT(symbol) DO UPDATE SET last_id=excluded.last_id, last_published_at=excluded.last_published_at`,
		symbol, s.ID, s.PublishedAt.UTC().Format(time.RFC3339Nano))
	return err
}
