package ingest

import (
	"regexp"
	"strings"
)

// patrones comunes:
// - Deployment:  <deploy>-<rs-hash>-<suffix>  (ej: web-7f865c7f5b-abc12)
// - StatefulSet: <sts>-<ordinal>              (ej: db-0)
var (
	reDeployLike     = regexp.MustCompile(`^(.*)-[a-f0-9]{9,10}-[a-z0-9]{5}$`)
	reDaemonSetPod   = regexp.MustCompile(`^(.*)-[a-z0-9]{5}$`)
	reStatefulSetPod = regexp.MustCompile(`^(.*)-[0-9]+$`)
)

func deriveDeploymentFromPod(pod string) string {
	if pod == "" {
		return ""
	}
	if m := reDeployLike.FindStringSubmatch(pod); len(m) == 2 {
		return m[1]
	}
	if m := reDaemonSetPod.FindStringSubmatch(pod); len(m) == 2 {
		return m[1]
	}
	if m := reStatefulSetPod.FindStringSubmatch(pod); len(m) == 2 {
		return m[1]
	}
	// fallback suave: intenta quitar los dos últimos segmentos separados por '-'
	parts := strings.Split(pod, "-")
	if len(parts) > 2 {
		return strings.Join(parts[:len(parts)-2], "-")
	}
	return ""
}
