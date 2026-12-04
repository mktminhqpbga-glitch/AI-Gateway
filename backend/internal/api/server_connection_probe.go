package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers/openai"
	log "github.com/sirupsen/logrus"
)

func connectionProbeBody(model, provider string) []byte {
	probe := gin.H{"model": model, "stream": false,
		"messages": []gin.H{{"role": "user", "content": "Reply with OK."}}, "max_tokens": 16}
	// Meta Muse may otherwise spend most of the upstream gateway window on
	// reasoning before this tiny connectivity check produces an answer.
	if provider == "meta" {
		probe["reasoning_effort"] = "minimal"
	}
	body, _ := json.Marshal(probe)
	return body
}

type connectionProbeTransport interface {
	ChatCompletions(*gin.Context)
	ImagesGenerations(*gin.Context)
	VideosCreate(*gin.Context)
	VideosRetrieve(*gin.Context)
}

const connectionProbeTimeout = 120 * time.Second
const connectionProbeTimeoutStatus = 499

var errConnectionProbeTimeout = errors.New("AI connection test deadline elapsed")

// TestAIConnection uses the same authenticated model routing as normal requests.
func (s *Server) TestAIConnection(c *gin.Context) {
	s.testAIConnection(c, connectionProbeTimeout)
}

func (s *Server) testAIConnection(c *gin.Context, timeout time.Duration) {
	var request struct {
		Model string `json:"model"`
		Kind  string `json:"kind"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if c.ShouldBindJSON(&request) != nil || request.Model == "" || len(request.Model) > 200 {
		log.WithFields(log.Fields{"component": "connection_test", "stage": "request_validation", "reason": "invalid_model", "result": "failed"}).Warn("AI connection test failed")
		c.JSON(http.StatusBadRequest, gin.H{"error": "Model không hợp lệ"})
		return
	}
	ctx, cancel := context.WithTimeoutCause(c.Request.Context(), timeout, errConnectionProbeTimeout)
	defer cancel()
	start := time.Now()
	catalog, err := s.tenantCoreCatalog(ctx)
	if context.Cause(ctx) == errConnectionProbeTimeout {
		writeConnectionProbeResult(c, start, request.Model, "unknown", "model_lookup", 0, false, ctx)
		return
	}
	if err != nil {
		log.WithFields(log.Fields{"component": "connection_test", "stage": "handler_initialization", "model": request.Model, "reason": "handler_unavailable", "result": "failed"}).Warn("AI connection test failed")
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "CLI chưa sẵn sàng"})
		return
	}
	var handler connectionProbeTransport
	if s.gatewayCore != nil {
		handler = s.gatewayCore
	} else {
		handler = openai.NewOpenAIAPIHandler(s.handlers)
	}
	found := false
	provider := "unknown"
	for _, item := range catalog {
		if item["id"] == request.Model {
			found = true
			if name, ok := item["owned_by"].(string); ok && name != "" {
				provider = name
			}
			break
		}
	}
	if !found {
		log.WithFields(log.Fields{"component": "connection_test", "stage": "model_lookup", "model": request.Model, "reason": "model_not_found", "result": "failed"}).Warn("AI connection test failed")
		c.JSON(http.StatusBadRequest, gin.H{"error": "Model không có trong danh mục CLI"})
		return
	}
	if request.Kind == "" {
		request.Kind = "text"
	}
	imageModel := tenantImageEndpointSupportsModel(request.Model)
	veoModel := tenantcli.IsVertexVeoModel(request.Model)
	veoCredential := s.vertexVeoCredential(ctx, request.Model, "")
	videoModel := openai.SupportsVideoGeneration(request.Model) || veoCredential != nil
	if !(request.Kind == "text" && !imageModel && !videoModel && !veoModel ||
		request.Kind == "image" && imageModel || request.Kind == "video" && videoModel) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Model không hỗ trợ loại test đã chọn"})
		return
	}

	var status int
	var stage string
	var valid bool
	if veoCredential != nil && request.Kind == "video" {
		provider = "vertex"
		stage = "video_generation"
		client := s.newVertexVeoClient(ctx, veoCredential, request.Model)
		body, _, _ := vertexVeoPayload(map[string]any{"prompt": "A red circle moving slowly on a white background.", "seconds": "4"})
		operation, err := client.call(ctx, "predictLongRunning", body, 1_000_000)
		if err == nil {
			_, err = client.await(ctx, operation)
		}
		var upstreamStatus vertexVeoHTTPError
		switch {
		case err == nil:
			status, valid = http.StatusOK, true
		case errors.As(err, &upstreamStatus):
			status = int(upstreamStatus)
		default:
			status = http.StatusBadGateway
		}
	} else {
		status, stage, valid = runConnectionProbe(ctx, handler, request.Model, provider, request.Kind)
	}
	writeConnectionProbeResult(c, start, request.Model, provider, stage, status, valid, ctx)
}

func writeConnectionProbeResult(c *gin.Context, started time.Time, model, provider, stage string, status int, valid bool, ctx context.Context) {
	probeTimedOut := context.Cause(ctx) == errConnectionProbeTimeout
	ok := !probeTimedOut && status >= 200 && status < 300 && valid
	reason := ""
	if !ok {
		switch {
		case probeTimedOut:
			reason = "probe_timeout"
		case status == http.StatusGatewayTimeout || ctx.Err() == context.DeadlineExceeded:
			reason = "upstream_timeout"
		case status >= 500:
			reason = "upstream_unavailable"
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			reason = "provider_auth_rejected"
		case status == http.StatusTooManyRequests:
			reason = "provider_rate_limited"
		case status >= 200 && status < 300:
			reason = "invalid_ai_response"
		default:
			reason = "upstream_request_failed"
		}
	}
	duration := time.Since(started).Milliseconds()
	fields := log.Fields{"component": "connection_test", "stage": stage, "model": model,
		"provider": provider, "upstream_status": status, "duration_ms": duration, "result": "success"}
	if !ok {
		fields["result"] = "failed"
		fields["reason"] = reason
		log.WithFields(fields).Warn("AI connection test failed")
	} else {
		log.WithFields(fields).Info("AI connection test succeeded")
	}
	responseStatus := http.StatusOK
	if probeTimedOut {
		responseStatus, status = connectionProbeTimeoutStatus, connectionProbeTimeoutStatus
	}
	c.JSON(responseStatus, gin.H{"ok": ok, "status": status,
		"duration_ms": duration, "model": model, "provider": provider,
		"stage": stage, "reason": reason})
}

func runConnectionProbe(ctx context.Context, handler connectionProbeTransport, model, provider, kind string) (status int, stage string, valid bool) {
	switch kind {
	case "image":
		body, _ := json.Marshal(gin.H{"model": model, "prompt": "A red circle on a white background.", "n": 1})
		rec := callConnectionProbe(ctx, http.MethodPost, "/v1/images/generations", body, "", handler.ImagesGenerations)
		var result struct {
			Data []struct {
				URL    string `json:"url"`
				Base64 string `json:"b64_json"`
			} `json:"data"`
		}
		valid := json.Unmarshal(rec.Body.Bytes(), &result) == nil && len(result.Data) > 0 &&
			(result.Data[0].URL != "" || result.Data[0].Base64 != "")
		return rec.Code, "image_generation", valid
	case "video":
		body, _ := json.Marshal(gin.H{"model": model, "prompt": "A red circle moving slowly on a white background.", "seconds": "1"})
		rec := callConnectionProbe(ctx, http.MethodPost, "/openai/v1/videos", body, "", handler.VideosCreate)
		const stage = "video_generation"
		var video struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			if rec.Code < 200 || rec.Code >= 300 || json.Unmarshal(rec.Body.Bytes(), &video) != nil || video.ID == "" {
				return rec.Code, stage, false
			}
			switch video.Status {
			case "completed":
				return rec.Code, stage, true
			case "queued", "in_progress":
			default:
				return rec.Code, stage, false
			}
			select {
			case <-ctx.Done():
				return http.StatusGatewayTimeout, stage, false
			case <-ticker.C:
				id := video.ID
				rec = callConnectionProbe(ctx, http.MethodGet, "/openai/v1/videos", nil, id, handler.VideosRetrieve)
				video.ID, video.Status = "", ""
			}
		}
	default:
		rec := callConnectionProbe(ctx, http.MethodPost, "/v1/chat/completions", connectionProbeBody(model, provider), "", handler.ChatCompletions)
		var result struct {
			Choices []struct {
				Message struct {
					Content any `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		valid := json.Unmarshal(rec.Body.Bytes(), &result) == nil && len(result.Choices) > 0 && result.Choices[0].Message.Content != nil
		return rec.Code, "chat_completions", valid
	}
}

func callConnectionProbe(ctx context.Context, method, path string, body []byte, videoID string, handle gin.HandlerFunc) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	inner, _ := gin.CreateTestContext(rec)
	inner.Request = httptest.NewRequest(method, path, bytes.NewReader(body)).WithContext(ctx)
	inner.Request.Header.Set("Content-Type", "application/json")
	inner.Set("userApiKey", "management-connection-test")
	if videoID != "" {
		inner.AddParam("video_id", videoID)
	}
	handle(inner)
	return rec
}
