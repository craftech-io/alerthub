package httpapi

import (
	"net/http/httptest"
	"testing"
)

func TestParseAlertCenterQueryValidation(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/alerts/episodes?status=invalid", nil)
	_, _, err := parseAlertCenterQuery(r)
	if err == nil {
		t.Fatal("expected error for invalid status")
	}
}

func TestParseAlertCenterQueryPagination(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/alerts/episodes?page=2&page_size=50&sort_by=rule_name&sort_dir=asc", nil)
	_, opts, err := parseAlertCenterQuery(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.Page != 2 || opts.PageSize != 50 || opts.SortBy != "rule_name" || opts.SortDir != "asc" {
		t.Fatalf("unexpected opts: %+v", opts)
	}
}

func TestParseAlertCenterQueryAlertNamePrefix(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/alerts/episodes?alert_name_prefix=test&status=firing", nil)
	filter, _, err := parseAlertCenterQuery(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if filter.AlertNamePrefix != "test" {
		t.Fatalf("expected alert_name_prefix to be test, got %q", filter.AlertNamePrefix)
	}
	if filter.AlertName != "" {
		t.Fatalf("expected exact alert_name to be empty, got %q", filter.AlertName)
	}
}
