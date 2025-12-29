package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"alerthub/pkg/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ActiveAlert struct {
	Fingerprint     string    `json:"fingerprint"`
	RuleName        string    `json:"rule_name"`
	StartedAt       time.Time `json:"started_at"`
	DurationSeconds int64     `json:"duration_seconds"`
	Description     string    `json:"description"`
}

const listActiveAlertsSQL = `
SELECT
  s.fingerprint,
  s.rule_name,
  COALESCE(s.open_started_at, s.first_fired_at) AS started_at,
  COALESCE(NULLIF(ev.annotations->>'description', ''), ev.annotations->>'summary', '') AS description,
  COALESCE(EXTRACT(EPOCH FROM (now() - COALESCE(s.open_started_at, s.first_fired_at))), 0)::bigint AS duration_seconds
FROM alert_state s
LEFT JOIN LATERAL (
  SELECT annotations
  FROM alert_events e
  WHERE e.fingerprint = s.fingerprint AND e.status = 'firing'
  ORDER BY received_at DESC
  LIMIT 1
) ev ON true
WHERE s.last_status = 'firing'
ORDER BY started_at ASC;
`

func ListActiveAlerts(ctx context.Context, db *pgxpool.Pool) ([]ActiveAlert, error) {
	rows, err := db.Query(ctx, listActiveAlertsSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ActiveAlert
	for rows.Next() {
		var a ActiveAlert
		if err := rows.Scan(&a.Fingerprint, &a.RuleName, &a.StartedAt, &a.Description, &a.DurationSeconds); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

const fetchManualResolveSQL = `
SELECT
  s.rule_uid,
  s.rule_name,
  COALESCE(s.open_started_at, s.first_fired_at) AS started_at,
  ev.labels,
  ev.annotations,
  ev.panel_url,
  ev.category
FROM alert_state s
LEFT JOIN LATERAL (
  SELECT labels, annotations, panel_url, category
  FROM alert_events e
  WHERE e.fingerprint = s.fingerprint
  ORDER BY received_at DESC
  LIMIT 1
) ev ON true
WHERE s.fingerprint = $1 AND s.last_status = 'firing';
`

func ResolveAlertManually(ctx context.Context, db *pgxpool.Pool, fingerprint string) error {
	var (
		ruleUID    string
		ruleName   string
		startedAt  time.Time
		labelsJSON []byte
		annJSON    []byte
		panelURL   string
		category   string
	)

	err := db.QueryRow(ctx, fetchManualResolveSQL, fingerprint).Scan(
		&ruleUID, &ruleName, &startedAt, &labelsJSON, &annJSON, &panelURL, &category,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err != nil {
		return err
	}

	if startedAt.IsZero() {
		return errors.New("active alert has no start time")
	}

	now := time.Now().UTC()

	lbls := map[string]string{}
	if len(labelsJSON) > 0 {
		_ = json.Unmarshal(labelsJSON, &lbls)
	}
	lbls["manual_resolution"] = "eliminacion manual"

	anns := map[string]any{}
	if len(annJSON) > 0 {
		_ = json.Unmarshal(annJSON, &anns)
	}
	anns["manual_resolution"] = "eliminacion manual"

	newLabels, _ := json.Marshal(lbls)
	newAnnotations, _ := json.Marshal(anns)

	ev := models.EventRow{
		Source:      "admin",
		RuleUID:     ruleUID,
		RuleName:    ruleName,
		Fingerprint: fingerprint,
		Status:      "resolved",
		StartsAt:    startedAt,
		EndsAt:      &now,
		Labels:      newLabels,
		Annotations: newAnnotations,
		PanelURL:    panelURL,
		Category:    category,
	}

	if _, err := InsertEvent(ctx, db, ev); err != nil {
		return err
	}

	if err := ApplyResolved(ctx, db, fingerprint, startedAt, now); err != nil {
		return err
	}

	return nil
}
