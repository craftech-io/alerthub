package ingest

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"alerthub/internal/fingerprint"
	"alerthub/pkg/models"
)

type Normalized struct {
	Event models.EventRow
}

func Normalize(in models.AlertWebhook, defaultSource string) (Normalized, error) {
	src := in.Source
	if src == "" {
		src = defaultSource
	}

	computedFP, category, _ := fingerprint.Build(in.RuleUID, in.Labels)
	fp := strings.TrimSpace(in.Fingerprint)
	if fp == "" {
		fp = computedFP
	}

	if shouldForceNoDataCategory(in.RuleName, in.Labels, in.Annotations) {
		category = "nodata"
	}

	// si no viene deployment, derivarlo desde pod
	if _, ok := in.Labels["deployment"]; !ok {
		if d := deriveDeploymentFromPod(in.Labels["pod"]); d != "" {
			in.Labels["deployment"] = d
		}
	}

	lblJSON, _ := json.Marshal(in.Labels)
	annJSON, _ := json.Marshal(in.Annotations)

	ev := models.EventRow{
		Source:      src,
		RuleUID:     in.RuleUID,
		RuleName:    in.RuleName,
		Fingerprint: fp,
		Status:      in.Status,
		StartsAt:    in.StartsAt.UTC(),
		EndsAt:      nil,
		Labels:      lblJSON,
		Annotations: annJSON,
		PanelURL:    in.PanelURL,
		Category:    category,
	}
	if in.EndsAt != nil {
		t := in.EndsAt.UTC()
		ev.EndsAt = &t
	} else if in.Status == "resolved" {
		now := time.Now().UTC()
		ev.EndsAt = &now
	}

	return Normalized{Event: ev}, nil
}

var noDataPatterns = []string{"DatasourceError", "[no value]"}

func shouldForceNoDataCategory(ruleName string, labels map[string]string, annotations map[string]any) bool {
	if containsAnyPattern(ruleName, noDataPatterns) {
		return true
	}

	for _, v := range labels {
		if containsAnyPattern(v, noDataPatterns) {
			return true
		}
	}

	if annotations != nil {
		if desc, ok := annotations["description"]; ok {
			if containsAnyPattern(fmt.Sprint(desc), noDataPatterns) {
				return true
			}
		}
	}

	return false
}

func containsAnyPattern(value string, patterns []string) bool {
	if value == "" {
		return false
	}
	for _, pattern := range patterns {
		if strings.Contains(value, pattern) {
			return true
		}
	}
	return false
}
