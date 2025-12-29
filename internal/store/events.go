package store

import (
	"context"

	"alerthub/pkg/models"

	"github.com/jackc/pgx/v5/pgconn"
)

const insertEventSQL = `
INSERT INTO alert_events (
  event_id, source, rule_uid, rule_name, fingerprint, status, starts_at, ends_at, labels, annotations, panel_url, category
) VALUES (
  gen_random_uuid(), $1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9::jsonb, $10, $11
)
ON CONFLICT (source, fingerprint, status, starts_at) DO NOTHING;
`

func InsertEvent(ctx context.Context, db execer, ev models.EventRow) (bool, error) {
	tag, err := db.Exec(ctx, insertEventSQL,
		ev.Source, ev.RuleUID, ev.RuleName, ev.Fingerprint, ev.Status,
		ev.StartsAt, ev.EndsAt, ev.Labels, ev.Annotations, ev.PanelURL, ev.Category,
	)
	if err != nil {
		return false, err
	}

	return tag.RowsAffected() > 0, nil
}

type execer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}
