package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"redirectx/analytics"
)

// PostgresClickWriter writes click batches to PostgreSQL and queries aggregated click stats.
type PostgresClickWriter struct {
	pool *pgxpool.Pool
}

// NewPostgresClickWriter returns a click store backed by pool.
func NewPostgresClickWriter(pool *pgxpool.Pool) *PostgresClickWriter {
	return &PostgresClickWriter{pool: pool}
}

// WriteBatch inserts all clicks in one transaction using COPY.
func (w *PostgresClickWriter) WriteBatch(ctx context.Context, clicks []analytics.Click) error {
	if len(clicks) == 0 {
		return nil
	}
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("store: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	_, err = tx.CopyFrom(ctx, pgx.Identifier{"clicks"},
		[]string{"code", "clicked_at", "user_agent", "ip_hash"},
		pgx.CopyFromSlice(len(clicks), func(i int) ([]any, error) {
			c := clicks[i]
			return []any{c.Code, c.ClickedAt, c.UserAgent, c.IPHash}, nil
		}))
	if err != nil {
		return fmt.Errorf("store: copy clicks: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	return nil
}

// GetStats returns aggregated click analytics for code within [from, to].
// When from is zero, clicks across all time are aggregated.
func (w *PostgresClickWriter) GetStats(ctx context.Context, code string, from, to time.Time) (ClickStats, error) {
	stats := ClickStats{
		DailyClicks:   []DailyClick{},
		TopUserAgents: []UserAgentStat{},
	}

	bounded := !from.IsZero() && !to.IsZero()

	var err error
	if bounded {
		err = w.pool.QueryRow(ctx,
			`SELECT COUNT(*), COUNT(DISTINCT NULLIF(ip_hash, ''))
			 FROM clicks
			 WHERE code = $1 AND clicked_at >= $2 AND clicked_at <= $3`,
			code, from.UTC(), to.UTC(),
		).Scan(&stats.TotalClicks, &stats.UniqueVisitors)
	} else {
		err = w.pool.QueryRow(ctx,
			`SELECT COUNT(*), COUNT(DISTINCT NULLIF(ip_hash, ''))
			 FROM clicks
			 WHERE code = $1`,
			code,
		).Scan(&stats.TotalClicks, &stats.UniqueVisitors)
	}
	if err != nil {
		return ClickStats{}, fmt.Errorf("store: query click totals: %w", err)
	}

	if stats.TotalClicks == 0 {
		return stats, nil
	}

	var dailyRows pgx.Rows
	if bounded {
		dailyRows, err = w.pool.Query(ctx,
			`SELECT to_char(date_trunc('day', clicked_at AT TIME ZONE 'UTC'), 'YYYY-MM-DD') AS day,
			        COUNT(*) AS clicks
			 FROM clicks
			 WHERE code = $1 AND clicked_at >= $2 AND clicked_at <= $3
			 GROUP BY day
			 ORDER BY day ASC`,
			code, from.UTC(), to.UTC(),
		)
	} else {
		dailyRows, err = w.pool.Query(ctx,
			`SELECT to_char(date_trunc('day', clicked_at AT TIME ZONE 'UTC'), 'YYYY-MM-DD') AS day,
			        COUNT(*) AS clicks
			 FROM clicks
			 WHERE code = $1
			 GROUP BY day
			 ORDER BY day ASC`,
			code,
		)
	}
	if err != nil {
		return ClickStats{}, fmt.Errorf("store: query daily clicks: %w", err)
	}
	defer dailyRows.Close()
	for dailyRows.Next() {
		var d DailyClick
		if err := dailyRows.Scan(&d.Date, &d.Clicks); err != nil {
			return ClickStats{}, fmt.Errorf("store: scan daily click: %w", err)
		}
		stats.DailyClicks = append(stats.DailyClicks, d)
	}
	if err := dailyRows.Err(); err != nil {
		return ClickStats{}, fmt.Errorf("store: daily click rows: %w", err)
	}

	var uaRows pgx.Rows
	if bounded {
		uaRows, err = w.pool.Query(ctx,
			`SELECT COALESCE(NULLIF(user_agent, ''), 'unknown') AS ua, COUNT(*) AS clicks
			 FROM clicks
			 WHERE code = $1 AND clicked_at >= $2 AND clicked_at <= $3
			 GROUP BY ua
			 ORDER BY clicks DESC, ua ASC
			 LIMIT 5`,
			code, from.UTC(), to.UTC(),
		)
	} else {
		uaRows, err = w.pool.Query(ctx,
			`SELECT COALESCE(NULLIF(user_agent, ''), 'unknown') AS ua, COUNT(*) AS clicks
			 FROM clicks
			 WHERE code = $1
			 GROUP BY ua
			 ORDER BY clicks DESC, ua ASC
			 LIMIT 5`,
			code,
		)
	}
	if err != nil {
		return ClickStats{}, fmt.Errorf("store: query top user agents: %w", err)
	}
	defer uaRows.Close()
	for uaRows.Next() {
		var u UserAgentStat
		if err := uaRows.Scan(&u.UserAgent, &u.Clicks); err != nil {
			return ClickStats{}, fmt.Errorf("store: scan user agent stat: %w", err)
		}
		stats.TopUserAgents = append(stats.TopUserAgents, u)
	}
	if err := uaRows.Err(); err != nil {
		return ClickStats{}, fmt.Errorf("store: user agent rows: %w", err)
	}

	return stats, nil
}
