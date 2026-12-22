package tenantcli

import (
	"encoding/json"
	"errors"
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

func TestTenantSubmitAppliesChatVideoBudget(t *testing.T) {
	store := openTest(t)
	user, identity, _ := seedTest(t, store)
	model := Model{ID: "gemini-text", Label: "Gemini", Kind: "text", Provider: "gemini", UpstreamModel: "gemini-pro",
		PoolID: "gemini", MaxConcurrent: 1, PriceCredits: 2, PricingUnit: "request", MaxUnits: 1, Enabled: true}
	if err := store.UpsertModel(model); err != nil {
		t.Fatal(err)
	}
	if err := store.Grant(user.ID, model.ID, true); err != nil {
		t.Fatal(err)
	}
	oversizeText := []byte(`{"messages":[{"role":"user","content":"` + strings.Repeat("a", maxTenantJSONBytes) + `"}]}`)
	if _, err := store.Submit(identity, model.ID, "text", "generate", "oversize-text", oversizeText); !errors.Is(err, ErrInvalid) && !errors.Is(err, errTextRequestTooLarge) {
		t.Fatalf("oversize text was not rejected: %v", err)
	}
	video := []byte(`{"messages":[{"role":"user","content":[{"type":"video_url","video_url":{"url":"data:video/mp4;base64,` +
		strings.Repeat("A", maxTenantJSONBytes) + `"}}]}]}`)
	if job, err := store.Submit(identity, model.ID, "text", "generate", "inline-video", video); err != nil || job.Status != "queued" {
		t.Fatalf("bounded inline video submission failed: %v", err)
	}
}
