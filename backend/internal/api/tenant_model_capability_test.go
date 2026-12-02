package api

import "testing"

func TestTenantImageEndpointSupportsModel(t *testing.T) {
	for _, tc := range []struct {
		model string
		want  bool
	}{
		{"gpt-image-2", true},
		{"gpt-image-2.6-sunburst", true},
		{"grok-imagine-image", true},
		{"gpt-6-luna", false},
		{"gemini-3-flash", false},
		{"muse-spark-1.3", false},
		{"not-a-real-model", false},
	} {
		if got := tenantImageEndpointSupportsModel(tc.model); got != tc.want {
			t.Errorf("model %q supported=%v want=%v", tc.model, got, tc.want)
		}
	}
}
