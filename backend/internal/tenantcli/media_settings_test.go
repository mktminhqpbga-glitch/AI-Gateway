package tenantcli

import (
	"errors"
	"testing"

	"github.com/MoeForge/moego/json"
)

func TestNormalizeTenantMediaSettings(t *testing.T) {
	gpt := Model{Kind: "image", UpstreamModel: "gpt-image-2"}
	grok := Model{Kind: "image", UpstreamModel: "grok-imagine-image"}
	video := Model{Kind: "video", UpstreamModel: "grok-imagine-video", Provider: "xai", PricingUnit: "video_second", MaxUnits: 8}
	for _, tt := range []struct {
		name    string
		model   Model
		input   string
		want    map[string]string
		invalid bool
	}{
		{name: "GPT uses actual dimensions", model: gpt, input: `{"aspect_ratio":"3:2","quality":" High "}`,
			want: map[string]string{"aspect_ratio": "", "size": `"1536x1024"`, "quality": `"high"`}},
		{name: "GPT preserves matching explicit dimensions", model: gpt, input: `{"aspect_ratio":"16:9","size":"2048x1152"}`,
			want: map[string]string{"size": `"2048x1152"`, "aspect_ratio": ""}},
		{name: "GPT rejects conflicting aspect ratio", model: gpt, input: `{"aspect_ratio":"9:16","size":"1536x1024"}`, invalid: true},
		{name: "Grok accepts symbolic image size", model: grok, input: `{"aspect_ratio":"portrait","size":"2K"}`,
			want: map[string]string{"size": "", "aspect_ratio": `"9:16"`, "resolution": `"2k"`}},
		{name: "video canonicalizes aliases", model: video, input: `{"duration":8,"quality":"720P"}`,
			want: map[string]string{"seconds": "8", "duration": "", "resolution": `"720p"`, "quality": ""}},
		{name: "video rejects conflicting aliases", model: video, input: `{"seconds":"5","duration":8}`, invalid: true},
		{name: "video honors account duration limit", model: video, input: `{"seconds":9}`, invalid: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var payload map[string]json.RawMessage
			if err := json.Unmarshal([]byte(tt.input), &payload); err != nil {
				t.Fatal(err)
			}
			err := normalizeTenantMediaSettings(tt.model, payload)
			if tt.invalid {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("expected an invalid-settings error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for field, expected := range tt.want {
				if actual := string(payload[field]); actual != expected {
					t.Errorf("%s = %s, want %s", field, actual, expected)
				}
			}
		})
	}
}
