package store

import (
	"strings"
	"testing"
	"time"
)

func TestNormalizeListOptions(t *testing.T) {
	opts := NormalizeListOptions(AlertCenterListOptions{Page: -1, PageSize: 999, SortBy: "DROP", SortDir: "bad"})
	if opts.Page != 1 || opts.PageSize != 200 || opts.SortBy != "started_at" || opts.SortDir != "desc" {
		t.Fatalf("unexpected normalized options: %+v", opts)
	}
}

func TestBuildEpisodeWhereIncludesSearchAndFilters(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)
	where, args := buildEpisodeWhere(AlertCenterFilter{
		Query:      "payments",
		Status:     "firing",
		Severity:   "critical",
		Cluster:    "prod-us",
		Namespace:  "pay",
		Deployment: "api",
		Service:    "checkout",
		Category:   "infrastructure",
		Source:     "alertmanager",
		From:       &from,
		To:         &to,
	})
	checks := []string{"e.resolved_at IS NULL", "labels->>'cluster'", "e.labels::text", "ae2.annotations", "ae3.category", "ae3.source"}
	for _, c := range checks {
		if !strings.Contains(where, c) {
			t.Fatalf("where clause missing %q: %s", c, where)
		}
	}
	if len(args) < 8 {
		t.Fatalf("expected several args, got %d", len(args))
	}
}

func TestBuildEpisodeWhereUsesAlertNamePrefix(t *testing.T) {
	where, args := buildEpisodeWhere(AlertCenterFilter{AlertNamePrefix: "test"})
	if !strings.Contains(where, "e.rule_name ILIKE") {
		t.Fatalf("expected prefix search in where clause, got: %s", where)
	}
	if len(args) != 1 || args[0] != "test%" {
		t.Fatalf("expected single prefix arg test%%, got: %#v", args)
	}
}
