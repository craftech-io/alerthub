package ingest

import "testing"

func TestDeriveDeploymentFromPod(t *testing.T) {
	tests := map[string]string{
		"web-7f865c7f5b-abc12": "web",
		"db-0":                 "db",
		"promtail-p4xhg":       "promtail",
		"aws-node-sm7p4":       "aws-node",
		"standalone":           "",
	}

	for pod, want := range tests {
		got := deriveDeploymentFromPod(pod)
		if got != want {
			t.Fatalf("deriveDeploymentFromPod(%q) = %q, want %q", pod, got, want)
		}
	}
}
