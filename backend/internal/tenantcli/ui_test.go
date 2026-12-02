package tenantcli

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"
)

// The native interface and API documentation are part of the same CLI binary.
// Catch builds that accidentally package an older JS bundle or remove the docs.
func TestTenantEmbeddedDashboardAndDocumentation(t *testing.T) {
	html, err := fs.ReadFile(webAssets, "static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(html, []byte("/management/tenants/assets/")) {
		t.Fatal("embedded dashboard asset link missing")
	}
	for _, file := range []string{"static/docs/openapi.yaml", "static/docs/plugin-contract.md", "static/docs/plugin-manifest.schema.json"} {
		if _, err := fs.ReadFile(webAssets, file); err != nil {
			t.Fatalf("missing embedded docs %s: %v", file, err)
		}
	}
	for _, item := range strings.Split(string(html), "\"") {
		if !strings.HasPrefix(item, "/management/tenants/assets/index-") {
			continue
		}
		asset, err := fs.ReadFile(webAssets, "static/"+strings.TrimPrefix(item, "/management/tenants/"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(item, ".js") {
			for _, phrase := range []string{"Tổng quan", "Bảng giá", "Hàng chờ", "Tài liệu API", "/v0/management/tenants/capabilities"} {
				if !bytes.Contains(asset, []byte(phrase)) {
					t.Fatalf("compiled interface missing %q", phrase)
				}
			}
		}
	}
}

func TestTenantSchedulerStopIsIdempotent(t *testing.T) {
	a := NewAPI(openTest(t), nil)
	a.Start()
	a.Stop()
	a.Stop()
	select {
	case <-a.stopCh:
	default:
		t.Fatal("scheduler stop signal not closed")
	}
}
