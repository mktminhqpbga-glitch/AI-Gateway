package api

import (
	"context"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
)

// tenantImageEndpointSupportsModel is deliberately stricter than the model
// catalog: a model being discoverable is not evidence that /v1/images/generations
// can execute it. When new image adapters are added, update this allowlist or
// use the existing explicit openai-image type from model metadata.
func tenantImageEndpointSupportsModel(model string) bool {
	model = strings.TrimSpace(model)
	if info := registry.LookupModelInfo(model); info != nil && info.Type == registry.OpenAIImageModelType {
		return true
	}
	// Built-in Codex image-tool routes are accepted by ImagesGenerations.
	switch model {
	case "gpt-image-1.5", "gpt-image-2", "gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst",
		"gpt-image-2.6", "gpt-image-2.6-flare", "gpt-image-2.6-sunburst",
		"grok-imagine-image", "grok-imagine-image-quality", "grok-imagine-image-2.0":
		return true
	default:
		return false
	}
}

// tenantVideoEndpointSupportsModel mirrors the routes handled by the tenant video worker.
func tenantVideoEndpointSupportsModel(provider, model string) bool {
	if !strings.EqualFold(provider, "xai") {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "grok-imagine-video", "grok-imagine-video-1.5", "grok-imagine-video-1.5-lite", "grok-imagine-video-1.5-preview", "sora-2":
		return true
	default:
		return false
	}
}

func (s *Server) tenantVideoRouteAvailable(ctx context.Context, provider, model string) bool {
	if s.gatewayCore != nil {
		return false
	}
	if provider == "vertex" && tenantcli.IsVertexVeoModel(model) {
		return s.vertexVeoCredential(ctx, model, "") != nil
	}
	return tenantVideoEndpointSupportsModel(provider, model)
}
