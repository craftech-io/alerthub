package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

const countAlertEventsSQL = `
SELECT COUNT(*)
FROM alert_events;
`

func CountAlertEvents(ctx context.Context, db *pgxpool.Pool) (int64, error) {
	var total int64
	if err := db.QueryRow(ctx, countAlertEventsSQL).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}
