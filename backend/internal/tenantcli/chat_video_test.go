package tenantcli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHasBoundedInlineVideo(t *testing.T) {
	video := "data:video/mp4;base64," + strings.Repeat("A", maxTenantJSONBytes)
	raw := json.RawMessage(`[{"role":"user","content":[{"type":"video_url","video_url":{"url":"` + video + `"}}]}]`)
	body := map[string]json.RawMessage{"messages": raw}
	if !hasBoundedInlineVideo(body, len(raw)) {
		t.Fatal("inline video should qualify for the attachment budget")
	}
	if hasBoundedInlineVideo(body, len(video)+maxTenantJSONBytes+1) ||
		hasBoundedInlineVideo(body, MaxTenantVideoChatJSONBytes+1) {
		t.Fatal("inline video should not extend the text budget or total request budget")
	}
	body["messages"] = json.RawMessage(`[{"role":"user","content":[{"type":"video_url","video_url":{"url":"https://example.org/video.mp4"}}]}]`)
	if hasBoundedInlineVideo(body, len(body["messages"])) {
		t.Fatal("a remote address should not qualify for the inline video budget")
	}
}
