package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type AlertReportSummary struct {
	TotalEvents    int64
	FiringEvents   int64
	ResolvedEvents int64
	UniqueAlerts   int64
	RepeatedAlerts int64
	FirstEvent     *time.Time
	LastEvent      *time.Time
}

type AlertReportTopAlert struct {
	RuleName           string
	TotalEvents        int64
	FiringEvents       int64
	UniqueFingerprints int64
	LastSeen           *time.Time
	Description        string
	Context            string
}

type AlertReportTopDay struct {
	Day            time.Time
	TotalEvents    int64
	FiringEvents   int64
	ResolvedEvents int64
}

type AlertReportData struct {
	Summary        AlertReportSummary
	TopAlerts      []AlertReportTopAlert
	TopDays        []AlertReportTopDay
	TopDurations   []AlertReportDuration
	Events         []AlertReportEvent
	Infrastructure AlertReportCategoryMetrics
	Queue          AlertReportCategoryMetrics
}

type AlertReportDuration struct {
	RuleName    string
	EventCount  int64
	AvgDuration time.Duration
	MaxDuration time.Duration
	Context     string
}

type AlertReportCategoryMetrics struct {
	TotalEvents    int64
	FiringEvents   int64
	ResolvedEvents int64
	UniqueAlerts   int64
}

type AlertReportEvent struct {
	ReceivedAt  time.Time
	RuleName    string
	Status      string
	Queue       string
	Deployment  string
	Pod         string
	Description string
	Duration    time.Duration
}

const (
	reportSummarySQL = `
SELECT
  COUNT(*) AS total_events,
  COALESCE(SUM(CASE WHEN status = 'firing' THEN 1 ELSE 0 END), 0) AS firing_events,
  COALESCE(SUM(CASE WHEN status = 'resolved' THEN 1 ELSE 0 END), 0) AS resolved_events,
  COUNT(DISTINCT rule_uid) AS unique_alerts,
  MIN(received_at) AS first_event,
  MAX(received_at) AS last_event
FROM alert_events
WHERE received_at >= $1
  AND received_at < $2;
`

	reportTopAlertsSQL = `
SELECT
  rule_name,
  COUNT(*) AS total_events,
  COALESCE(SUM(CASE WHEN status = 'firing' THEN 1 ELSE 0 END), 0) AS firing_events,
  COUNT(DISTINCT fingerprint) AS unique_fingerprints,
  MAX(received_at) AS last_seen,
  COALESCE(MAX(NULLIF(description_value, '')), '') AS description,
  COALESCE(MAX(NULLIF(summary_value, '')), '') AS summary,
  COALESCE(context_value, '') AS context
FROM (
  SELECT
    rule_name,
    rule_uid,
    fingerprint,
    status,
    received_at,
    annotations->>'description' AS description_value,
    annotations->>'summary' AS summary_value,
    CASE
      WHEN queue IS NOT NULL AND queue <> '' THEN queue
      WHEN deployment IS NOT NULL AND deployment <> '' THEN deployment
      WHEN nodepool IS NOT NULL AND nodepool <> '' THEN nodepool
      ELSE NULL
    END AS context_value
  FROM alert_events
  WHERE received_at >= $1
    AND received_at < $2
) ranked
GROUP BY rule_name, rule_uid, context_value
ORDER BY total_events DESC, rule_name ASC, context ASC
LIMIT $3;
`

	reportTopAlertsNoLimitSQL = `
SELECT
  rule_name,
  COUNT(*) AS total_events,
  COALESCE(SUM(CASE WHEN status = 'firing' THEN 1 ELSE 0 END), 0) AS firing_events,
  COUNT(DISTINCT fingerprint) AS unique_fingerprints,
  MAX(received_at) AS last_seen,
  COALESCE(MAX(NULLIF(description_value, '')), '') AS description,
  COALESCE(MAX(NULLIF(summary_value, '')), '') AS summary,
  COALESCE(context_value, '') AS context
FROM (
  SELECT
    rule_name,
    rule_uid,
    fingerprint,
    status,
    received_at,
    annotations->>'description' AS description_value,
    annotations->>'summary' AS summary_value,
    CASE
      WHEN queue IS NOT NULL AND queue <> '' THEN queue
      WHEN deployment IS NOT NULL AND deployment <> '' THEN deployment
      WHEN nodepool IS NOT NULL AND nodepool <> '' THEN nodepool
      ELSE NULL
    END AS context_value
  FROM alert_events
  WHERE received_at >= $1
    AND received_at < $2
) ranked
GROUP BY rule_name, rule_uid, context_value
ORDER BY total_events DESC, rule_name ASC, context ASC;
`

	reportTopDaysSQL = `
SELECT
  date_trunc('day', received_at) AS day,
  COUNT(*) AS total_events,
  COALESCE(SUM(CASE WHEN status = 'firing' THEN 1 ELSE 0 END), 0) AS firing_events,
  COALESCE(SUM(CASE WHEN status = 'resolved' THEN 1 ELSE 0 END), 0) AS resolved_events
FROM alert_events
WHERE received_at >= $1
  AND received_at < $2
GROUP BY day
ORDER BY day ASC
LIMIT $3;
`

	reportTopDurationsSQL = `
SELECT
  rule_name,
  COUNT(*) AS event_count,
  AVG(duration_seconds) AS avg_duration_seconds,
  MAX(duration_seconds) AS max_duration_seconds,
  COALESCE(array_to_string(array_remove(array_agg(DISTINCT context_value ORDER BY context_value), NULL), ', '), '') AS context
FROM (
  SELECT
    rule_name,
    rule_uid,
    EXTRACT(EPOCH FROM (COALESCE(LEAST(ends_at, $2), $2) - starts_at)) AS duration_seconds,
    CASE
      WHEN queue IS NOT NULL AND queue <> '' THEN queue
      WHEN deployment IS NOT NULL AND deployment <> '' THEN deployment
      WHEN nodepool IS NOT NULL AND nodepool <> '' THEN nodepool
      ELSE NULL
    END AS context_value
  FROM alert_events
  WHERE received_at >= $1
    AND received_at < $2
) ranked
GROUP BY rule_name, rule_uid
ORDER BY avg_duration_seconds DESC, event_count DESC
LIMIT $3;
`

	reportAllEventsSQL = `
SELECT
  received_at,
  rule_name,
  status,
  COALESCE(queue, '') AS queue,
  COALESCE(deployment, '') AS deployment,
  COALESCE(pod, '') AS pod,
  COALESCE(annotations->>'description', '') AS description,
  starts_at,
  ends_at
FROM alert_events
WHERE received_at >= $1
  AND received_at < $2
ORDER BY received_at DESC;
`

	reportCategorySummarySQL = `
SELECT
  COUNT(*) AS total_events,
  COALESCE(SUM(CASE WHEN status = 'firing' THEN 1 ELSE 0 END), 0) AS firing_events,
  COALESCE(SUM(CASE WHEN status = 'resolved' THEN 1 ELSE 0 END), 0) AS resolved_events,
  COUNT(DISTINCT rule_uid) AS unique_alerts
FROM alert_events
WHERE received_at >= $1
  AND received_at < $2
  AND category = ANY($3);
`
)

func FetchAlertReport(ctx context.Context, db *pgxpool.Pool, since, until time.Time, topAlertsLimit, topDurationsLimit, dayLimit int) (AlertReportData, error) {
	if topDurationsLimit <= 0 {
		topDurationsLimit = 10
	}
	if dayLimit <= 0 {
		dayLimit = 10
	}

	data := AlertReportData{}

	var first, last pgtype.Timestamptz
	err := db.QueryRow(ctx, reportSummarySQL, since, until).Scan(
		&data.Summary.TotalEvents,
		&data.Summary.FiringEvents,
		&data.Summary.ResolvedEvents,
		&data.Summary.UniqueAlerts,
		&first,
		&last,
	)
	if err != nil {
		return AlertReportData{}, err
	}
	if data.Summary.TotalEvents >= data.Summary.UniqueAlerts {
		data.Summary.RepeatedAlerts = data.Summary.TotalEvents - data.Summary.UniqueAlerts
	}
	if first.Valid {
		t := first.Time
		data.Summary.FirstEvent = &t
	}
	if last.Valid {
		t := last.Time
		data.Summary.LastEvent = &t
	}

	data.Infrastructure, err = fetchCategorySummary(ctx, db, since, until, []string{"nodepool", "pod"})
	if err != nil {
		return AlertReportData{}, err
	}
	data.Queue, err = fetchCategorySummary(ctx, db, since, until, []string{"queue"})
	if err != nil {
		return AlertReportData{}, err
	}

	var rows pgx.Rows
	if topAlertsLimit > 0 {
		rows, err = db.Query(ctx, reportTopAlertsSQL, since, until, topAlertsLimit)
	} else {
		rows, err = db.Query(ctx, reportTopAlertsNoLimitSQL, since, until)
	}
	if err != nil {
		return AlertReportData{}, err
	}
	for rows.Next() {
		var item AlertReportTopAlert
		var lastSeen pgtype.Timestamptz
		var description pgtype.Text
		var summary pgtype.Text
		var context pgtype.Text
		if err := rows.Scan(&item.RuleName, &item.TotalEvents, &item.FiringEvents, &item.UniqueFingerprints, &lastSeen, &description, &summary, &context); err != nil {
			rows.Close()
			return AlertReportData{}, err
		}
		if lastSeen.Valid {
			t := lastSeen.Time
			item.LastSeen = &t
		}
		item.Description = normalizeTopAlertDescription(description, summary)
		if context.Valid {
			item.Context = context.String
		}
		data.TopAlerts = append(data.TopAlerts, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return AlertReportData{}, err
	}
	rows.Close()

	rows, err = db.Query(ctx, reportTopDaysSQL, since, until, dayLimit)
	if err != nil {
		return AlertReportData{}, err
	}
	for rows.Next() {
		var item AlertReportTopDay
		var day pgtype.Timestamptz
		if err := rows.Scan(&day, &item.TotalEvents, &item.FiringEvents, &item.ResolvedEvents); err != nil {
			rows.Close()
			return AlertReportData{}, err
		}
		if day.Valid {
			item.Day = day.Time
		}
		data.TopDays = append(data.TopDays, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return AlertReportData{}, err
	}
	rows.Close()

	rows, err = db.Query(ctx, reportTopDurationsSQL, since, until, topDurationsLimit)
	if err != nil {
		return AlertReportData{}, err
	}
	for rows.Next() {
		var item AlertReportDuration
		var avgSeconds, maxSeconds float64
		var context pgtype.Text
		if err := rows.Scan(&item.RuleName, &item.EventCount, &avgSeconds, &maxSeconds, &context); err != nil {
			rows.Close()
			return AlertReportData{}, err
		}
		if avgSeconds < 0 {
			avgSeconds = 0
		}
		if maxSeconds < 0 {
			maxSeconds = 0
		}
		item.AvgDuration = time.Duration(avgSeconds * float64(time.Second))
		item.MaxDuration = time.Duration(maxSeconds * float64(time.Second))
		if context.Valid {
			item.Context = context.String
		}
		data.TopDurations = append(data.TopDurations, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return AlertReportData{}, err
	}
	rows.Close()

	rows, err = db.Query(ctx, reportAllEventsSQL, since, until)
	if err != nil {
		return AlertReportData{}, err
	}
	capTime := until
	if capTime.IsZero() {
		capTime = time.Now().UTC()
	}
	for rows.Next() {
		var item AlertReportEvent
		var startsAt time.Time
		var endsAt pgtype.Timestamptz
		if err := rows.Scan(&item.ReceivedAt, &item.RuleName, &item.Status, &item.Queue, &item.Deployment, &item.Pod, &item.Description, &startsAt, &endsAt); err != nil {
			rows.Close()
			return AlertReportData{}, err
		}
		end := capTime
		if endsAt.Valid {
			end = endsAt.Time
		}
		if end.After(capTime) {
			end = capTime
		}
		if end.Before(startsAt) {
			end = startsAt
		}
		item.Duration = end.Sub(startsAt)
		data.Events = append(data.Events, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return AlertReportData{}, err
	}
	rows.Close()

	return data, nil
}

func normalizeTopAlertDescription(description, summary pgtype.Text) string {
	primary := extractCleanDescription(description)
	if primary != "" {
		return primary
	}
	return extractCleanDescription(summary)
}

func extractCleanDescription(value pgtype.Text) string {
	if !value.Valid {
		return ""
	}
	cleaned := strings.TrimSpace(value.String)
	if cleaned == "" {
		return ""
	}
	lower := strings.ToLower(cleaned)
	if strings.Contains(lower, "[no value]") {
		return ""
	}
	return cleaned
}

func fetchCategorySummary(ctx context.Context, db *pgxpool.Pool, since, until time.Time, categories []string) (AlertReportCategoryMetrics, error) {
	if len(categories) == 0 {
		return AlertReportCategoryMetrics{}, nil
	}

	var metrics AlertReportCategoryMetrics
	if err := db.QueryRow(ctx, reportCategorySummarySQL, since, until, categories).Scan(
		&metrics.TotalEvents,
		&metrics.FiringEvents,
		&metrics.ResolvedEvents,
		&metrics.UniqueAlerts,
	); err != nil {
		return AlertReportCategoryMetrics{}, err
	}
	return metrics, nil
}
