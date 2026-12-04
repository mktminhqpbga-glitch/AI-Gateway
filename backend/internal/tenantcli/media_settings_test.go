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
	veo := Model{Kind: "video", UpstreamModel: "veo-3.1-fast-generate-001", Provider: "vertex", PricingUnit: "video_second", MaxUnits: 8}
	veoShort := veo
	veoShort.MaxUnits = 6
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
		{name: "Veo uses shorter default when duration is capped", model: veoShort, input: `{}`,
			want: map[string]string{"seconds": "6"}},
		{name: "Veo accepts 1080p only at 8 seconds", model: veo, input: `{"duration":"8","quality":"1080P","aspect_ratio":"portrait"}`,
			want: map[string]string{"seconds": "8", "resolution": `"1080p"`, "quality": "", "aspect_ratio": `"9:16"`}},
		{name: "Veo rejects 1080p with a short clip", model: veo, input: `{"seconds":6,"quality":"1080p"}`, invalid: true},
		{name: "Veo rejects invalid duration", model: veo, input: `{"seconds":5}`, invalid: true},
		{name: "Veo rejects 480p", model: veo, input: `{"resolution":"480p"}`, invalid: true},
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
