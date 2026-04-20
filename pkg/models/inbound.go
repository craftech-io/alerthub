package models

import "time"

// Estructura que usa el HTTP handler antes de normalizar.
type AlertWebhook struct {
	Source      string
	RuleUID     string
	RuleName    string
	Fingerprint string
	Status      string // "firing" | "resolved" (puede venir vacío)
	StartsAt    time.Time
	EndsAt      *time.Time        // puede ser nil
	Labels      map[string]string // labels crudos
	Annotations map[string]any    // annotations crudos
	PanelURL    string
}
