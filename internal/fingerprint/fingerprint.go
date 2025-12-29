package fingerprint

import (
	"crypto/sha1"
	"encoding/hex"
	"sort"
	"strings"
)

type IdentitySpec struct {
	Category     string
	IdentityKeys []string
}

func BuildIdentitySpec(labels map[string]string) IdentitySpec {
	switch {
	case labels["queue"] != "":
		return IdentitySpec{"queue", []string{"cluster", "namespace", "vhost", "queue"}}
	case labels["nodepool"] != "":
		return IdentitySpec{"nodepool", []string{"cluster", "nodepool"}}
	case labels["pod"] != "":
		return IdentitySpec{"pod", []string{"cluster", "namespace", "pod"}}
	default:
		return IdentitySpec{"other", []string{"cluster", "namespace"}}
	}
}

func Build(ruleUID string, labels map[string]string) (fp, category string, identKeys []string) {
	spec := BuildIdentitySpec(labels)
	parts := []string{"rule_uid=" + ruleUID}
	for _, k := range spec.IdentityKeys {
		parts = append(parts, k+"="+labels[k])
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if contains(spec.IdentityKeys, k) {
			continue
		}
		parts = append(parts, k+"="+labels[k])
	}
	raw := strings.Join(parts, "|")
	sum := sha1.Sum([]byte(raw))
	return hex.EncodeToString(sum[:]), spec.Category, spec.IdentityKeys
}

func contains(ss []string, x string) bool {
	for _, s := range ss {
		if s == x {
			return true
		}
	}
	return false
}
