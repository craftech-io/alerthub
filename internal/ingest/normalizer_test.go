package ingest

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"alerthub/internal/store"
	"alerthub/pkg/models"
)

func TestNormalizeForcesNoDataCategory(t *testing.T) {
	now := time.Now().UTC()
	in := models.AlertWebhook{
		RuleUID:  "rule-123",
		RuleName: "DatasourceError in query",
		Status:   "firing",
		StartsAt: now,
		Labels: map[string]string{
			"cluster":   "prod",
			"namespace": "default",
			"metric":    "[no value]",
		},
		Annotations: map[string]any{
			"description": "[no value] received from datasource",
		},
	}

	normalized, err := Normalize(in, "grafana")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if normalized.Event.Category != "nodata" {
		t.Fatalf("expected category nodata, got %q", normalized.Event.Category)
	}
}

func TestNormalizeSetsNodepoolCategory(t *testing.T) {
	now := time.Now().UTC()
	in := models.AlertWebhook{
		RuleUID:  "rule-nodepool",
		RuleName: "Nodepool capacity",
		Status:   "firing",
		StartsAt: now,
		Labels: map[string]string{
			"cluster":  "prod",
			"nodepool": "pool-a",
		},
	}

	normalized, err := Normalize(in, "grafana")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if normalized.Event.Category != "nodepool" {
		t.Fatalf("expected category nodepool, got %q", normalized.Event.Category)
	}
}

func TestNormalizeUsesProvidedFingerprint(t *testing.T) {
	now := time.Now().UTC()
	in := models.AlertWebhook{
		RuleUID:      "rule-pod",
		RuleName:     "Pod Not Ready",
		Fingerprint:  "am-fingerprint-123",
		Status:       "firing",
		StartsAt:     now,
		Labels:       map[string]string{"cluster": "minikube-2", "namespace": "default", "pod": "pod-not"},
		Annotations:  map[string]any{"summary": "pod not ready"},
	}

	normalized, err := Normalize(in, "alertmanager")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if normalized.Event.Fingerprint != "am-fingerprint-123" {
		t.Fatalf("expected provided fingerprint to be preserved, got %q", normalized.Event.Fingerprint)
	}
}

func TestInsertEventPersistsCategory(t *testing.T) {
	recorder := &recordingExec{}
	now := time.Now().UTC()
	labels := []byte(`{"cluster":"prod"}`)
	annotations := []byte(`{"description":"[no value]"}`)
	event := models.EventRow{
		Source:      "grafana",
		RuleUID:     "rule-123",
		RuleName:    "DatasourceError in query",
		Fingerprint: "fp",
		Status:      "firing",
		StartsAt:    now,
		EndsAt:      nil,
		Labels:      labels,
		Annotations: annotations,
		PanelURL:    "http://example.com",
		Category:    "nodata",
	}

	inserted, err := store.InsertEvent(context.Background(), recorder, event)
	if err != nil {
		t.Fatalf("InsertEvent returned error: %v", err)
	}
	if !inserted {
		t.Fatalf("expected insert to report rows affected")
	}
	if got := len(recorder.args); got != 11 {
		t.Fatalf("expected 11 args, got %d", got)
	}
	if recorder.args[10] != event.Category {
		t.Fatalf("expected last arg to be category %q, got %#v", event.Category, recorder.args[10])
	}
}

type recordingExec struct {
	sql  string
	args []any
}

func (r *recordingExec) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	r.sql = sql
	r.args = append([]any(nil), args...)
	return pgconn.NewCommandTag("INSERT 1"), nil
}
