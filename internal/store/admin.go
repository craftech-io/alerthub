package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
ORDER BY started_at DESC;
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

type EpisodeReconcileResult struct {
	InsertedEpisodes     int64 `json:"inserted_episodes"`
	InsertedResolvedOnly int64 `json:"inserted_resolved_only"`
	ResolvedEpisodes     int64 `json:"resolved_episodes"`
}

func ReconcileEpisodesFromEvents(ctx context.Context, db *pgxpool.Pool) (EpisodeReconcileResult, error) {
	var result EpisodeReconcileResult

	insertSQL := `
INSERT INTO alert_episodes (fingerprint, rule_uid, rule_name, namespace, deployment, pod, started_at, labels, severity)
SELECT
  e.fingerprint,
  e.rule_uid,
  e.rule_name,
  COALESCE(e.labels->>'namespace', ''),
  COALESCE(e.labels->>'deployment', ''),
  COALESCE(e.labels->>'pod', ''),
  e.starts_at,
  e.labels,
  COALESCE(NULLIF(e.labels->>'severity', ''), 'unknown')
FROM alert_events e
WHERE e.status='firing'
  AND NOT EXISTS (
    SELECT 1 FROM alert_episodes ep
    WHERE ep.fingerprint=e.fingerprint AND ep.started_at=e.starts_at
  );`

	tag, err := db.Exec(ctx, insertSQL)
	if err != nil {
		return result, fmt.Errorf("insert missing episodes: %w", err)
	}
	result.InsertedEpisodes = tag.RowsAffected()

	insertResolvedOnlySQL := `
INSERT INTO alert_episodes (fingerprint, rule_uid, rule_name, namespace, deployment, pod, started_at, labels, severity, resolved_at, duration_seconds)
SELECT
  e.fingerprint,
  e.rule_uid,
  e.rule_name,
  COALESCE(e.labels->>'namespace', ''),
  COALESCE(e.labels->>'deployment', ''),
  COALESCE(e.labels->>'pod', ''),
  e.starts_at,
  e.labels,
  COALESCE(NULLIF(e.labels->>'severity', ''), 'unknown'),
  COALESCE(e.ends_at, e.received_at) AS resolved_at,
  GREATEST(0, EXTRACT(EPOCH FROM (COALESCE(e.ends_at, e.received_at) - e.starts_at))::bigint) AS duration_seconds
FROM alert_events e
WHERE e.status='resolved'
  AND NOT EXISTS (
    SELECT 1 FROM alert_events ef
    WHERE ef.fingerprint=e.fingerprint AND ef.starts_at=e.starts_at AND ef.status='firing'
  )
  AND NOT EXISTS (
    SELECT 1 FROM alert_episodes ep
    WHERE ep.fingerprint=e.fingerprint AND ep.started_at=e.starts_at
  );`

	tag, err = db.Exec(ctx, insertResolvedOnlySQL)
	if err != nil {
		return result, fmt.Errorf("insert resolved-only episodes: %w", err)
	}
	result.InsertedResolvedOnly = tag.RowsAffected()

	resolveSQL := `
WITH resolved AS (
  SELECT
    e.fingerprint,
    e.starts_at,
    MAX(COALESCE(e.ends_at, e.received_at)) AS resolved_at
  FROM alert_events e
  WHERE e.status='resolved'
  GROUP BY e.fingerprint, e.starts_at
)
UPDATE alert_episodes ep
SET resolved_at = r.resolved_at,
    duration_seconds = EXTRACT(EPOCH FROM (r.resolved_at - ep.started_at))::bigint
FROM resolved r
WHERE ep.fingerprint=r.fingerprint
  AND ep.started_at=r.starts_at
  AND ep.resolved_at IS NULL;`

	tag, err = db.Exec(ctx, resolveSQL)
	if err != nil {
		return result, fmt.Errorf("resolve open episodes from events: %w", err)
	}
	result.ResolvedEpisodes = tag.RowsAffected()

	return result, nil
}
