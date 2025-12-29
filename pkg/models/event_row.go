package models

import "time"

// Fila lista para insertar en alert_events.
type EventRow struct {
	Source      string
	RuleUID     string
	RuleName    string
	Fingerprint string
	Status      string
	StartsAt    time.Time
	EndsAt      *time.Time
	Labels      []byte // JSON
	Annotations []byte // JSON
	PanelURL    string
	Category    string
}
