package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type AlertCenterFilter struct {
	Query           string
	Status          string
	Severity        string
	AlertName       string
	AlertNamePrefix string
	Cluster         string
	Namespace       string
	Deployment      string
	Pod             string
	Service         string
	Category        string
	Source          string
	ActiveOnly      bool
	From            *time.Time
	To              *time.Time
}

type AlertCenterListOptions struct {
	Page        int
	PageSize    int
	SortBy      string
	SortDir     string
	GroupByRule bool
	UseEpisodes bool
}

type AlertEpisodeRow struct {
	EpisodeID   string     `json:"episode_id"`
	RuleUID     string     `json:"rule_uid"`
	RuleName    string     `json:"rule_name"`
	Fingerprint string     `json:"fingerprint"`
	Status      string     `json:"status"`
	Severity    string     `json:"severity"`
	Description string     `json:"description"`
	Cluster     string     `json:"cluster"`
	Namespace   string     `json:"namespace"`
	Deployment  string     `json:"deployment"`
	Pod         string     `json:"pod"`
	Service     string     `json:"service"`
	Category    string     `json:"category"`
	StartedAt   time.Time  `json:"started_at"`
	ResolvedAt  *time.Time `json:"resolved_at"`
	LastSeenAt  time.Time  `json:"last_seen_at"`
	EventCount  int64      `json:"event_count"`
	DurationHrs float64    `json:"duration_hrs"`
}

type AlertEpisodeListResult struct {
	Items      []AlertEpisodeRow `json:"items"`
	Total      int64             `json:"total"`
	Page       int               `json:"page"`
	PageSize   int               `json:"page_size"`
	TotalPages int               `json:"total_pages"`
}

type AlertEpisodeDetail struct {
	Episode AlertEpisodeRow    `json:"episode"`
	Labels  map[string]string  `json:"labels"`
	Events  []AlertTimelineRow `json:"events"`
}

type AlertTimelineRow struct {
	EventID     string            `json:"event_id"`
	ReceivedAt  time.Time         `json:"received_at"`
	Status      string            `json:"status"`
	StartsAt    time.Time         `json:"starts_at"`
	EndsAt      *time.Time        `json:"ends_at"`
	Summary     string            `json:"summary"`
	Description string            `json:"description"`
	Annotations map[string]any    `json:"annotations"`
	RawLabels   map[string]string `json:"labels"`
}

type AlertOverview struct {
	ActiveAlerts    int64        `json:"active_alerts"`
	FiringInRange   int64        `json:"firing_in_range"`
	ResolvedInRange int64        `json:"resolved_in_range"`
	TotalEpisodes   int64        `json:"total_episodes"`
	BySeverity      []NamedValue `json:"by_severity"`
	ByCluster       []NamedValue `json:"by_cluster"`
	NoisiestAlerts  []NamedValue `json:"noisiest_alerts"`
	Trend           []TrendPoint `json:"trend"`
}

type NamedValue struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type TrendPoint struct {
	Bucket time.Time `json:"bucket"`
	Count  int64     `json:"count"`
}

type AlertFilterOptions struct {
	AlertNames  []string `json:"alert_names"`
	Severities  []string `json:"severities"`
	Clusters    []string `json:"clusters"`
	Namespaces  []string `json:"namespaces"`
	Deployments []string `json:"deployments"`
	Pods        []string `json:"pods"`
	Services    []string `json:"services"`
	Categories  []string `json:"categories"`
	Sources     []string `json:"sources"`
	Statuses    []string `json:"statuses"`
}

func NormalizeListOptions(opts AlertCenterListOptions) AlertCenterListOptions {
	if opts.Page <= 0 {
		opts.Page = 1
	}
	if opts.PageSize <= 0 {
		opts.PageSize = 25
	}
	if opts.PageSize > 200 {
		opts.PageSize = 200
	}
	if opts.SortDir != "asc" && opts.SortDir != "desc" {
		opts.SortDir = "desc"
	}
	switch opts.SortBy {
	case "started_at", "last_seen_at", "rule_name", "status", "severity", "event_count", "cluster", "namespace", "deployment", "pod", "duration":
	default:
		opts.SortBy = "started_at"
	}
	return opts
}

func sortExpression(sortBy string, useEventHistory, groupByRule bool) string {
	switch sortBy {
	case "rule_name", "status", "severity", "event_count", "cluster", "namespace", "deployment", "pod", "started_at", "last_seen_at":
		return sortBy
	case "duration":
		if useEventHistory && groupByRule {
			return "SUM(CASE WHEN ae.status='firing' THEN GREATEST(EXTRACT(EPOCH FROM (COALESCE(LEAST(ae.ends_at, NOW()), NOW()) - ae.starts_at)), 0) ELSE 0 END)"
		}
		if useEventHistory && !groupByRule {
			return "GREATEST(EXTRACT(EPOCH FROM (COALESCE(LEAST(ae.ends_at, NOW()), NOW()) - ae.starts_at)), 0)"
		}
		if !useEventHistory && groupByRule {
			return "SUM(GREATEST(EXTRACT(EPOCH FROM ((CASE WHEN st.last_status='firing' AND COALESCE(st.open_started_at, st.first_fired_at)=e.started_at THEN NOW() ELSE COALESCE(e.resolved_at, ev_last.last_received_at, e.started_at) END) - e.started_at)), 0))"
		}
		return "GREATEST(EXTRACT(EPOCH FROM (COALESCE(e.resolved_at, ev_last.last_received_at, NOW()) - e.started_at)), 0)"
	default:
		return "started_at"
	}
}

func buildEpisodeWhere(filter AlertCenterFilter) (string, []any) {
	conds := []string{"1=1"}
	args := []any{}
	next := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.From != nil {
		conds = append(conds, "e.started_at >= "+next(*filter.From))
	}
	if filter.To != nil {
		conds = append(conds, "e.started_at <= "+next(*filter.To))
	}
	if filter.Status == "firing" {
		conds = append(conds, "e.resolved_at IS NULL")
	} else if filter.Status == "resolved" {
		conds = append(conds, "e.resolved_at IS NOT NULL")
	}
	if filter.ActiveOnly {
		conds = append(conds, "EXISTS (SELECT 1 FROM alert_state st2 WHERE st2.fingerprint=e.fingerprint AND st2.last_status='firing' AND COALESCE(st2.open_started_at, st2.first_fired_at)=e.started_at)")
	}
	if filter.Severity != "" {
		conds = append(conds, "COALESCE(NULLIF(e.severity,''), e.labels->>'severity','unknown') = "+next(filter.Severity))
	}
	if filter.AlertName != "" {
		conds = append(conds, "LOWER(e.rule_name) = LOWER("+next(filter.AlertName)+")")
	}
	if filter.AlertNamePrefix != "" {
		conds = append(conds, "e.rule_name ILIKE "+next(filter.AlertNamePrefix+"%"))
	}
	if filter.Cluster != "" {
		conds = append(conds, "COALESCE(e.labels->>'cluster','') = "+next(filter.Cluster))
	}
	if filter.Namespace != "" {
		conds = append(conds, "COALESCE(e.namespace,'') = "+next(filter.Namespace))
	}
	if filter.Deployment != "" {
		conds = append(conds, "COALESCE(e.deployment,'') = "+next(filter.Deployment))
	}
	if filter.Pod != "" {
		conds = append(conds, "COALESCE(e.pod,'') = "+next(filter.Pod))
	}
	if filter.Service != "" {
		conds = append(conds, "COALESCE(e.labels->>'service','') = "+next(filter.Service))
	}
	if filter.Query != "" {
		q := "%" + filter.Query + "%"
		ph := next(q)
		conds = append(conds, "(e.rule_name ILIKE "+ph+" OR e.rule_uid ILIKE "+ph+" OR e.fingerprint ILIKE "+ph+" OR COALESCE(e.namespace,'') ILIKE "+ph+" OR COALESCE(e.deployment,'') ILIKE "+ph+" OR COALESCE(e.pod,'') ILIKE "+ph+" OR COALESCE(e.labels->>'cluster','') ILIKE "+ph+" OR COALESCE(e.labels->>'service','') ILIKE "+ph+" OR COALESCE(e.labels::text,'') ILIKE "+ph+" OR EXISTS (SELECT 1 FROM alert_events ae2 WHERE ae2.fingerprint=e.fingerprint AND ae2.starts_at=e.started_at AND ((ae2.annotations->>'summary') ILIKE "+ph+" OR (ae2.annotations->>'description') ILIKE "+ph+")))")
	}
	if filter.Category != "" || filter.Source != "" {
		sub := []string{}
		if filter.Category != "" {
			sub = append(sub, "ae3.category = "+next(filter.Category))
		}
		if filter.Source != "" {
			sub = append(sub, "ae3.source = "+next(filter.Source))
		}
		conds = append(conds, "EXISTS (SELECT 1 FROM alert_events ae3 WHERE ae3.fingerprint=e.fingerprint AND ae3.starts_at=e.started_at AND "+strings.Join(sub, " AND ")+")")
	}

	return strings.Join(conds, " AND "), args
}

func buildEventWhere(filter AlertCenterFilter) (string, []any) {
	conds := []string{"1=1"}
	args := []any{}
	next := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.From != nil {
		conds = append(conds, "ae.received_at >= "+next(*filter.From))
	}
	if filter.To != nil {
		conds = append(conds, "ae.received_at <= "+next(*filter.To))
	}
	if filter.Status == "firing" || filter.Status == "resolved" {
		conds = append(conds, "ae.status = "+next(filter.Status))
	}
	if filter.ActiveOnly {
		conds = append(conds, "ae.status='firing'")
		conds = append(conds, "EXISTS (SELECT 1 FROM alert_state st2 WHERE st2.fingerprint=ae.fingerprint AND st2.last_status='firing' AND COALESCE(st2.open_started_at, st2.first_fired_at)=ae.starts_at)")
	}
	if filter.Severity != "" {
		conds = append(conds, "COALESCE(NULLIF(ae.labels->>'severity',''),'unknown') = "+next(filter.Severity))
	}
	if filter.AlertName != "" {
		conds = append(conds, "LOWER(ae.rule_name) = LOWER("+next(filter.AlertName)+")")
	}
	if filter.AlertNamePrefix != "" {
		conds = append(conds, "ae.rule_name ILIKE "+next(filter.AlertNamePrefix+"%"))
	}
	if filter.Cluster != "" {
		conds = append(conds, "COALESCE(ae.labels->>'cluster','') = "+next(filter.Cluster))
	}
	if filter.Namespace != "" {
		conds = append(conds, "COALESCE(ae.labels->>'namespace','') = "+next(filter.Namespace))
	}
	if filter.Deployment != "" {
		conds = append(conds, "COALESCE(ae.labels->>'deployment','') = "+next(filter.Deployment))
	}
	if filter.Pod != "" {
		conds = append(conds, "COALESCE(ae.labels->>'pod','') = "+next(filter.Pod))
	}
	if filter.Service != "" {
		conds = append(conds, "COALESCE(ae.labels->>'service','') = "+next(filter.Service))
	}
	if filter.Query != "" {
		q := "%" + filter.Query + "%"
		ph := next(q)
		conds = append(conds, "(ae.rule_name ILIKE "+ph+" OR ae.rule_uid ILIKE "+ph+" OR ae.fingerprint ILIKE "+ph+" OR COALESCE(ae.labels->>'namespace','') ILIKE "+ph+" OR COALESCE(ae.labels->>'deployment','') ILIKE "+ph+" OR COALESCE(ae.labels->>'pod','') ILIKE "+ph+" OR COALESCE(ae.labels->>'cluster','') ILIKE "+ph+" OR COALESCE(ae.labels->>'service','') ILIKE "+ph+" OR COALESCE(ae.labels::text,'') ILIKE "+ph+" OR (ae.annotations->>'summary') ILIKE "+ph+" OR (ae.annotations->>'description') ILIKE "+ph+")")
	}
	if filter.Category != "" {
		conds = append(conds, "ae.category = "+next(filter.Category))
	}
	if filter.Source != "" {
		conds = append(conds, "ae.source = "+next(filter.Source))
	}
	return strings.Join(conds, " AND "), args
}

func listEventRows(ctx context.Context, db *pgxpool.Pool, where string, args []any, order string, suffix string) ([]AlertEpisodeRow, error) {
	querySQL := `
SELECT
  COALESCE(ep.episode_id::text, '') AS episode_id,
  ae.rule_uid,
  ae.rule_name,
  ae.fingerprint,
  ae.status,
  COALESCE(NULLIF(ae.labels->>'severity',''),'unknown') AS severity,
  COALESCE(NULLIF(ae.annotations->>'description',''), '') AS description,
  COALESCE(ae.labels->>'cluster','') AS cluster,
  COALESCE(ae.labels->>'namespace','') AS namespace,
  COALESCE(ae.labels->>'deployment','') AS deployment,
  COALESCE(ae.labels->>'pod','') AS pod,
  COALESCE(ae.labels->>'service','') AS service,
  COALESCE(ae.category, '') AS category,
  ae.received_at AS started_at,
  CASE WHEN ae.status='resolved' THEN COALESCE(ae.ends_at, ae.received_at) ELSE NULL END AS resolved_at,
  ae.received_at AS last_seen_at,
  1::bigint AS event_count,
  (GREATEST(EXTRACT(EPOCH FROM (COALESCE(LEAST(ae.ends_at, NOW()), NOW()) - ae.starts_at)), 0) / 3600.0) AS duration_hrs
FROM alert_events ae
LEFT JOIN alert_episodes ep
  ON ep.fingerprint = ae.fingerprint
 AND ep.started_at = ae.starts_at
WHERE ` + where + `
ORDER BY ` + order + ` ` + suffix

	rows, err := db.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AlertEpisodeRow{}
	for rows.Next() {
		var item AlertEpisodeRow
		if err := rows.Scan(&item.EpisodeID, &item.RuleUID, &item.RuleName, &item.Fingerprint, &item.Status, &item.Severity, &item.Description, &item.Cluster, &item.Namespace, &item.Deployment, &item.Pod, &item.Service, &item.Category, &item.StartedAt, &item.ResolvedAt, &item.LastSeenAt, &item.EventCount, &item.DurationHrs); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func listEpisodeRows(ctx context.Context, db *pgxpool.Pool, where string, args []any, order string, suffix string) ([]AlertEpisodeRow, error) {
	querySQL := `
SELECT
  e.episode_id::text,
  e.rule_uid,
  e.rule_name,
  e.fingerprint,
  CASE WHEN e.resolved_at IS NULL THEN 'firing' ELSE 'resolved' END AS status,
  COALESCE(NULLIF(e.severity,''), e.labels->>'severity','unknown') AS severity,
  COALESCE(ev_meta.description, '') AS description,
  COALESCE(e.labels->>'cluster','') AS cluster,
  COALESCE(e.namespace,'') AS namespace,
  COALESCE(e.deployment,'') AS deployment,
  COALESCE(e.pod,'') AS pod,
  COALESCE(e.labels->>'service','') AS service,
  COALESCE(ev_meta.category, '') AS category,
  e.started_at,
  e.resolved_at,
  COALESCE(ev_last.last_received_at, e.resolved_at, e.started_at) AS last_seen_at,
  COALESCE(ev_count.cnt,0) AS event_count,
  (GREATEST(EXTRACT(EPOCH FROM (COALESCE(e.resolved_at, ev_last.last_received_at, NOW()) - e.started_at)), 0) / 3600.0) AS duration_hrs
FROM alert_episodes e
LEFT JOIN LATERAL (
  SELECT ae.category, COALESCE(NULLIF(ae.annotations->>'description',''), '') AS description FROM alert_events ae
  WHERE ae.fingerprint=e.fingerprint AND ae.starts_at=e.started_at
  ORDER BY ae.received_at DESC LIMIT 1
) ev_meta ON true
LEFT JOIN LATERAL (
  SELECT MAX(ae.received_at) AS last_received_at FROM alert_events ae
  WHERE ae.fingerprint=e.fingerprint AND ae.starts_at=e.started_at
) ev_last ON true
LEFT JOIN LATERAL (
  SELECT COUNT(*) AS cnt FROM alert_events ae
  WHERE ae.fingerprint=e.fingerprint AND ae.starts_at=e.started_at
) ev_count ON true
WHERE ` + where + `
ORDER BY ` + order + ` ` + suffix

	rows, err := db.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AlertEpisodeRow{}
	for rows.Next() {
		var item AlertEpisodeRow
		if err := rows.Scan(&item.EpisodeID, &item.RuleUID, &item.RuleName, &item.Fingerprint, &item.Status, &item.Severity, &item.Description, &item.Cluster, &item.Namespace, &item.Deployment, &item.Pod, &item.Service, &item.Category, &item.StartedAt, &item.ResolvedAt, &item.LastSeenAt, &item.EventCount, &item.DurationHrs); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func ListAlertEpisodes(ctx context.Context, db *pgxpool.Pool, filter AlertCenterFilter, opts AlertCenterListOptions) (AlertEpisodeListResult, error) {
	opts = NormalizeListOptions(opts)
	useEventHistory := !filter.ActiveOnly
	if opts.UseEpisodes {
		useEventHistory = false
	}
	whereBuilder := buildEpisodeWhere
	fromSource := "alert_episodes e"
	if useEventHistory {
		whereBuilder = buildEventWhere
		fromSource = "alert_events ae"
	}
	where, args := whereBuilder(filter)

	countSQL := "SELECT COUNT(*) FROM " + fromSource + " WHERE " + where
	if opts.GroupByRule && !useEventHistory {
		countSQL = "SELECT COUNT(*) FROM (SELECT e.rule_name, COALESCE(NULLIF(e.pod,''), NULLIF(e.deployment,''), NULLIF(e.labels->>'nodepool',''), '') AS pod_group FROM alert_episodes e WHERE " + where + " GROUP BY e.rule_name, pod_group) grouped_rules"
	}
	if opts.GroupByRule && useEventHistory {
		countSQL = "SELECT COUNT(*) FROM (SELECT ae.rule_name, COALESCE(NULLIF(ae.labels->>'pod',''), NULLIF(ae.labels->>'deployment',''), NULLIF(ae.labels->>'nodepool',''), '') AS pod_group FROM alert_events ae WHERE " + where + " GROUP BY ae.rule_name, pod_group) grouped_rules"
	}
	var total int64
	if err := db.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return AlertEpisodeListResult{}, err
	}

	offset := (opts.Page - 1) * opts.PageSize
	argsWithPage := append(args, opts.PageSize, offset)
	limitPH := fmt.Sprintf("$%d", len(argsWithPage)-1)
	offsetPH := fmt.Sprintf("$%d", len(argsWithPage))
	order := sortExpression(opts.SortBy, useEventHistory, opts.GroupByRule) + " " + strings.ToUpper(opts.SortDir)
	var (
		items []AlertEpisodeRow
		err   error
	)
	if opts.GroupByRule {
		if useEventHistory {
			items, err = listRuleGroupedEventRows(ctx, db, where, argsWithPage, order, "LIMIT "+limitPH+" OFFSET "+offsetPH)
		} else {
			items, err = listRuleGroupedRows(ctx, db, where, argsWithPage, order, "LIMIT "+limitPH+" OFFSET "+offsetPH)
		}
	} else if useEventHistory {
		items, err = listEventRows(ctx, db, where, argsWithPage, order, "LIMIT "+limitPH+" OFFSET "+offsetPH)
	} else {
		items, err = listEpisodeRows(ctx, db, where, argsWithPage, order, "LIMIT "+limitPH+" OFFSET "+offsetPH)
	}
	if err != nil {
		return AlertEpisodeListResult{}, err
	}

	totalPages := int((total + int64(opts.PageSize) - 1) / int64(opts.PageSize))
	return AlertEpisodeListResult{Items: items, Total: total, Page: opts.Page, PageSize: opts.PageSize, TotalPages: totalPages}, nil
}

func listRuleGroupedRows(ctx context.Context, db *pgxpool.Pool, where string, args []any, order string, suffix string) ([]AlertEpisodeRow, error) {
	querySQL := `
SELECT
  COALESCE(((ARRAY_AGG(e.episode_id ORDER BY COALESCE(ev_last.last_received_at, e.resolved_at, e.started_at) DESC))[1])::text, '') AS episode_id,
  COALESCE(MAX(e.rule_uid), '') AS rule_uid,
  e.rule_name,
  COALESCE(MAX(e.fingerprint), '') AS fingerprint,
  CASE WHEN SUM(CASE WHEN st.last_status='firing' AND COALESCE(st.open_started_at, st.first_fired_at)=e.started_at THEN 1 ELSE 0 END) > 0 THEN 'firing' ELSE 'resolved' END AS status,
  COALESCE(MAX(COALESCE(NULLIF(e.severity,''), e.labels->>'severity','unknown')), 'unknown') AS severity,
  COALESCE(MAX(ev_desc.description), '') AS description,
  '' AS cluster,
  '' AS namespace,
  COALESCE(MAX(e.deployment), '') AS deployment,
  COALESCE(NULLIF(e.pod, ''), NULLIF(e.deployment, ''), NULLIF(e.labels->>'nodepool', ''), '') AS pod,
  '' AS service,
  '' AS category,
  MAX(e.started_at) AS started_at,
  NULL::timestamptz AS resolved_at,
  MAX(COALESCE(ev_last.last_received_at, e.resolved_at, e.started_at)) AS last_seen_at,
  COUNT(*)::bigint AS event_count,
  (SUM(GREATEST(EXTRACT(EPOCH FROM ((CASE WHEN st.last_status='firing' AND COALESCE(st.open_started_at, st.first_fired_at)=e.started_at THEN NOW() ELSE COALESCE(e.resolved_at, ev_last.last_received_at, e.started_at) END) - e.started_at)), 0)) / 3600.0) AS duration_hrs
FROM alert_episodes e
LEFT JOIN alert_state st
  ON st.fingerprint = e.fingerprint
LEFT JOIN LATERAL (
  SELECT MAX(ae.received_at) AS last_received_at FROM alert_events ae
  WHERE ae.fingerprint=e.fingerprint AND ae.starts_at=e.started_at
) ev_last ON true
LEFT JOIN LATERAL (
  SELECT COALESCE(NULLIF(ae.annotations->>'description',''), '') AS description
  FROM alert_events ae
  WHERE ae.fingerprint=e.fingerprint AND ae.starts_at=e.started_at
  ORDER BY ae.received_at DESC
  LIMIT 1
) ev_desc ON true
WHERE ` + where + `
GROUP BY e.rule_name, COALESCE(NULLIF(e.pod, ''), NULLIF(e.deployment, ''), NULLIF(e.labels->>'nodepool', ''), '')
ORDER BY ` + order + ` ` + suffix
	rows, err := db.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AlertEpisodeRow{}
	for rows.Next() {
		var item AlertEpisodeRow
		if err := rows.Scan(&item.EpisodeID, &item.RuleUID, &item.RuleName, &item.Fingerprint, &item.Status, &item.Severity, &item.Description, &item.Cluster, &item.Namespace, &item.Deployment, &item.Pod, &item.Service, &item.Category, &item.StartedAt, &item.ResolvedAt, &item.LastSeenAt, &item.EventCount, &item.DurationHrs); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func listRuleGroupedEventRows(ctx context.Context, db *pgxpool.Pool, where string, args []any, order string, suffix string) ([]AlertEpisodeRow, error) {
	querySQL := `
SELECT
  '' AS episode_id,
  COALESCE(MAX(ae.rule_uid), '') AS rule_uid,
  ae.rule_name,
  COALESCE(MAX(ae.fingerprint), '') AS fingerprint,
  CASE WHEN SUM(CASE WHEN ae.status='firing' THEN 1 ELSE 0 END) > 0 THEN 'firing' ELSE 'resolved' END AS status,
  COALESCE(MAX(COALESCE(NULLIF(ae.labels->>'severity',''),'unknown')), 'unknown') AS severity,
  COALESCE(MAX(NULLIF(ae.annotations->>'description','')), '') AS description,
  '' AS cluster,
  '' AS namespace,
  COALESCE(MAX(ae.labels->>'deployment'), '') AS deployment,
  COALESCE(NULLIF(ae.labels->>'pod', ''), NULLIF(ae.labels->>'deployment', ''), NULLIF(ae.labels->>'nodepool', ''), '') AS pod,
  '' AS service,
  '' AS category,
  MAX(ae.starts_at) AS started_at,
  NULL::timestamptz AS resolved_at,
  MAX(ae.received_at) AS last_seen_at,
  SUM(CASE WHEN ae.status='firing' THEN 1 ELSE 0 END)::bigint AS event_count,
  (COALESCE(AVG(CASE WHEN ae.status='firing' THEN GREATEST(EXTRACT(EPOCH FROM (COALESCE(LEAST(ae.ends_at, NOW()), NOW()) - ae.starts_at)), 0) END), 0) / 3600.0) AS duration_hrs
FROM alert_events ae
WHERE ` + where + `
GROUP BY ae.rule_name, COALESCE(NULLIF(ae.labels->>'pod', ''), NULLIF(ae.labels->>'deployment', ''), NULLIF(ae.labels->>'nodepool', ''), '')
ORDER BY ` + order + ` ` + suffix

	rows, err := db.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AlertEpisodeRow{}
	for rows.Next() {
		var item AlertEpisodeRow
		if err := rows.Scan(&item.EpisodeID, &item.RuleUID, &item.RuleName, &item.Fingerprint, &item.Status, &item.Severity, &item.Description, &item.Cluster, &item.Namespace, &item.Deployment, &item.Pod, &item.Service, &item.Category, &item.StartedAt, &item.ResolvedAt, &item.LastSeenAt, &item.EventCount, &item.DurationHrs); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func GetAlertEpisodeDetail(ctx context.Context, db *pgxpool.Pool, episodeID string) (AlertEpisodeDetail, error) {
	var d AlertEpisodeDetail
	var labelsRaw []byte
	query := `SELECT e.episode_id::text, e.rule_uid, e.rule_name, e.fingerprint,
CASE WHEN e.resolved_at IS NULL THEN 'firing' ELSE 'resolved' END,
COALESCE(NULLIF(e.severity,''), e.labels->>'severity','unknown'),
COALESCE(e.labels->>'cluster',''), COALESCE(e.namespace,''), COALESCE(e.deployment,''), COALESCE(e.pod,''), COALESCE(e.labels->>'service',''),
COALESCE(ev_meta.category,''), e.started_at, e.resolved_at,
COALESCE(ev_last.last_received_at, e.resolved_at, e.started_at),
COALESCE(ev_count.cnt,0), e.labels
FROM alert_episodes e
LEFT JOIN LATERAL (SELECT ae.category FROM alert_events ae WHERE ae.fingerprint=e.fingerprint AND ae.starts_at=e.started_at ORDER BY ae.received_at DESC LIMIT 1) ev_meta ON true
LEFT JOIN LATERAL (SELECT MAX(ae.received_at) AS last_received_at FROM alert_events ae WHERE ae.fingerprint=e.fingerprint AND ae.starts_at=e.started_at) ev_last ON true
LEFT JOIN LATERAL (SELECT COUNT(*) AS cnt FROM alert_events ae WHERE ae.fingerprint=e.fingerprint AND ae.starts_at=e.started_at) ev_count ON true
WHERE e.episode_id=$1`
	if err := db.QueryRow(ctx, query, episodeID).Scan(&d.Episode.EpisodeID, &d.Episode.RuleUID, &d.Episode.RuleName, &d.Episode.Fingerprint, &d.Episode.Status, &d.Episode.Severity, &d.Episode.Cluster, &d.Episode.Namespace, &d.Episode.Deployment, &d.Episode.Pod, &d.Episode.Service, &d.Episode.Category, &d.Episode.StartedAt, &d.Episode.ResolvedAt, &d.Episode.LastSeenAt, &d.Episode.EventCount, &labelsRaw); err != nil {
		return AlertEpisodeDetail{}, err
	}
	d.Labels = map[string]string{}
	_ = json.Unmarshal(labelsRaw, &d.Labels)

	eventsQ := `SELECT event_id::text, received_at, status, starts_at, ends_at,
COALESCE(annotations->>'summary',''), COALESCE(annotations->>'description',''),
COALESCE(annotations,'{}'::jsonb), labels
FROM alert_events WHERE fingerprint=$1 AND starts_at=$2 ORDER BY received_at ASC`
	rows, err := db.Query(ctx, eventsQ, d.Episode.Fingerprint, d.Episode.StartedAt)
	if err != nil {
		return AlertEpisodeDetail{}, err
	}
	defer rows.Close()

	for rows.Next() {
		var t AlertTimelineRow
		var annoRaw []byte
		var labelsRaw2 []byte
		if err := rows.Scan(&t.EventID, &t.ReceivedAt, &t.Status, &t.StartsAt, &t.EndsAt, &t.Summary, &t.Description, &annoRaw, &labelsRaw2); err != nil {
			return AlertEpisodeDetail{}, err
		}
		t.Annotations = map[string]any{}
		t.RawLabels = map[string]string{}
		_ = json.Unmarshal(annoRaw, &t.Annotations)
		_ = json.Unmarshal(labelsRaw2, &t.RawLabels)
		d.Events = append(d.Events, t)
	}
	return d, rows.Err()
}

func FetchAlertOverview(ctx context.Context, db *pgxpool.Pool, filter AlertCenterFilter) (AlertOverview, error) {
	where, args := buildEpisodeWhere(filter)
	o := AlertOverview{}
	if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM alert_state WHERE last_status='firing'").Scan(&o.ActiveAlerts); err != nil {
		return o, err
	}
	if filter.ActiveOnly {
		if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM alert_episodes e WHERE "+where, args...).Scan(&o.TotalEpisodes); err != nil {
			return o, err
		}
		firingWhere := "e.resolved_at IS NULL"
		firingArgs := []any{}
		if filter.From != nil {
			firingArgs = append(firingArgs, *filter.From)
			firingWhere += fmt.Sprintf(" AND e.started_at >= $%d", len(firingArgs))
		}
		if filter.To != nil {
			firingArgs = append(firingArgs, *filter.To)
			firingWhere += fmt.Sprintf(" AND e.started_at <= $%d", len(firingArgs))
		}
		if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM alert_episodes e WHERE "+firingWhere, firingArgs...).Scan(&o.FiringInRange); err != nil {
			return o, err
		}
		resolvedWhere := "e.resolved_at IS NOT NULL"
		resolvedArgs := []any{}
		if filter.From != nil {
			resolvedArgs = append(resolvedArgs, *filter.From)
			resolvedWhere += fmt.Sprintf(" AND e.resolved_at >= $%d", len(resolvedArgs))
		}
		if filter.To != nil {
			resolvedArgs = append(resolvedArgs, *filter.To)
			resolvedWhere += fmt.Sprintf(" AND e.resolved_at <= $%d", len(resolvedArgs))
		}
		if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM alert_episodes e WHERE "+resolvedWhere, resolvedArgs...).Scan(&o.ResolvedInRange); err != nil {
			return o, err
		}
	} else {
		eventWhere, eventArgs := buildEventWhere(filter)
		if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM alert_events ae WHERE "+eventWhere, eventArgs...).Scan(&o.TotalEpisodes); err != nil {
			return o, err
		}
		firingFilter := filter
		firingFilter.Status = "firing"
		firingWhere, firingArgs := buildEventWhere(firingFilter)
		if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM alert_events ae WHERE "+firingWhere, firingArgs...).Scan(&o.FiringInRange); err != nil {
			return o, err
		}
		resolvedFilter := filter
		resolvedFilter.Status = "resolved"
		resolvedWhere, resolvedArgs := buildEventWhere(resolvedFilter)
		if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM alert_events ae WHERE "+resolvedWhere, resolvedArgs...).Scan(&o.ResolvedInRange); err != nil {
			return o, err
		}
	}

	fillNamed := func(sql string, target *[]NamedValue) error {
		rows, err := db.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v NamedValue
			if err := rows.Scan(&v.Name, &v.Count); err != nil {
				return err
			}
			*target = append(*target, v)
		}
		return rows.Err()
	}
	if err := fillNamed("SELECT COALESCE(NULLIF(e.severity,''), e.labels->>'severity','unknown') AS k, COUNT(*) FROM alert_episodes e WHERE "+where+" GROUP BY k ORDER BY COUNT(*) DESC LIMIT 8", &o.BySeverity); err != nil {
		return o, err
	}
	if err := fillNamed("SELECT COALESCE(e.labels->>'cluster','unknown') AS k, COUNT(*) FROM alert_episodes e WHERE "+where+" GROUP BY k ORDER BY COUNT(*) DESC LIMIT 8", &o.ByCluster); err != nil {
		return o, err
	}
	if err := fillNamed("SELECT e.rule_name, COUNT(*) FROM alert_episodes e WHERE "+where+" GROUP BY e.rule_name ORDER BY COUNT(*) DESC LIMIT 10", &o.NoisiestAlerts); err != nil {
		return o, err
	}

	rows, err := db.Query(ctx, "SELECT date_trunc('day', e.started_at) AS b, COUNT(*) FROM alert_episodes e WHERE "+where+" GROUP BY b ORDER BY b ASC LIMIT 90", args...)
	if err != nil {
		return o, err
	}
	defer rows.Close()
	for rows.Next() {
		var p TrendPoint
		if err := rows.Scan(&p.Bucket, &p.Count); err != nil {
			return o, err
		}
		o.Trend = append(o.Trend, p)
	}
	return o, rows.Err()
}

func ExportAlertEpisodes(ctx context.Context, db *pgxpool.Pool, filter AlertCenterFilter) ([]AlertEpisodeRow, error) {
	where, args := buildEpisodeWhere(filter)
	return listEpisodeRows(ctx, db, where, args, "started_at DESC", "")
}

func FetchAlertFilterOptions(ctx context.Context, db *pgxpool.Pool, alertNameLike string) (AlertFilterOptions, error) {
	options := AlertFilterOptions{
		Statuses: []string{"firing", "resolved"},
	}
	collect := func(sql string, args ...any) ([]string, error) {
		rows, err := db.Query(ctx, sql, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []string{}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				return nil, err
			}
			if strings.TrimSpace(v) != "" {
				out = append(out, v)
			}
		}
		return out, rows.Err()
	}

	var err error
	if strings.TrimSpace(alertNameLike) == "" {
		options.AlertNames, err = collect("SELECT DISTINCT rule_name FROM alert_episodes WHERE rule_name <> '' ORDER BY rule_name ASC LIMIT 10")
	} else {
		prefix := strings.TrimSpace(alertNameLike) + "%"
		options.AlertNames, err = collect("SELECT DISTINCT rule_name FROM alert_episodes WHERE rule_name ILIKE $1 ORDER BY rule_name ASC LIMIT 10", prefix)
	}
	if err != nil {
		return options, err
	}
	if options.Severities, err = collect("SELECT DISTINCT COALESCE(NULLIF(severity,''), labels->>'severity') AS severity FROM alert_episodes WHERE COALESCE(NULLIF(severity,''), labels->>'severity') IS NOT NULL ORDER BY 1 ASC LIMIT 8"); err != nil {
		return options, err
	}
	if options.Clusters, err = collect("SELECT DISTINCT labels->>'cluster' FROM alert_episodes WHERE COALESCE(labels->>'cluster','') <> '' ORDER BY 1 ASC LIMIT 8"); err != nil {
		return options, err
	}
	if options.Namespaces, err = collect("SELECT DISTINCT namespace FROM alert_episodes WHERE COALESCE(namespace,'') <> '' ORDER BY namespace ASC LIMIT 8"); err != nil {
		return options, err
	}
	if options.Deployments, err = collect("SELECT DISTINCT deployment FROM alert_episodes WHERE COALESCE(deployment,'') <> '' ORDER BY deployment ASC LIMIT 8"); err != nil {
		return options, err
	}
	if options.Pods, err = collect("SELECT DISTINCT pod FROM alert_episodes WHERE COALESCE(pod,'') <> '' ORDER BY pod ASC LIMIT 8"); err != nil {
		return options, err
	}
	if options.Services, err = collect("SELECT DISTINCT labels->>'service' FROM alert_episodes WHERE COALESCE(labels->>'service','') <> '' ORDER BY 1 ASC LIMIT 8"); err != nil {
		return options, err
	}
	if options.Categories, err = collect("SELECT DISTINCT category FROM alert_events WHERE COALESCE(category,'') <> '' ORDER BY category ASC LIMIT 8"); err != nil {
		return options, err
	}
	if options.Sources, err = collect("SELECT DISTINCT source FROM alert_events WHERE COALESCE(source,'') <> '' ORDER BY source ASC LIMIT 8"); err != nil {
		return options, err
	}
	return options, nil
}
