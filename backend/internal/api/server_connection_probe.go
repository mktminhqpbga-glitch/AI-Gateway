package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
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

// TestAIConnection uses the same authenticated model routing as normal requests.
func (s *Server) TestAIConnection(c *gin.Context) {
	var request struct {
		Model string `json:"model"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if c.ShouldBindJSON(&request) != nil || request.Model == "" || len(request.Model) > 200 {
		log.WithFields(log.Fields{"component": "connection_test", "stage": "request_validation", "reason": "invalid_model", "result": "failed"}).Warn("AI connection test failed")
		c.JSON(http.StatusBadRequest, gin.H{"error": "Model không hợp lệ"})
		return
	}
	if s.handlers == nil {
		log.WithFields(log.Fields{"component": "connection_test", "stage": "handler_initialization", "model": request.Model, "reason": "handler_unavailable", "result": "failed"}).Warn("AI connection test failed")
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "CLI chưa sẵn sàng"})
		return
	}
	handler := openai.NewOpenAIAPIHandler(s.handlers)
	found := false
	provider := "unknown"
	for _, item := range handler.Models() {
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
	body := connectionProbeBody(request.Model, provider)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 120*time.Second)
	defer cancel()
	start := time.Now()
	rec := httptest.NewRecorder()
	inner, _ := gin.CreateTestContext(rec)
	inner.Request, _ = http.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	inner.Request.Header.Set("Content-Type", "application/json")
	inner.Set("userApiKey", "management-connection-test")
	handler.ChatCompletions(inner)
	var result struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	valid := json.Unmarshal(rec.Body.Bytes(), &result) == nil && len(result.Choices) > 0 && result.Choices[0].Message.Content != nil
	probeTimedOut := ctx.Err() == context.DeadlineExceeded && c.Request.Context().Err() == nil
	ok := !probeTimedOut && rec.Code >= 200 && rec.Code < 300 && valid
	reason := ""
	if !ok {
		switch {
		case probeTimedOut:
			reason = "probe_timeout"
		case rec.Code == http.StatusGatewayTimeout || ctx.Err() == context.DeadlineExceeded:
			reason = "upstream_timeout"
		case rec.Code >= 500:
			reason = "upstream_unavailable"
		case rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden:
			reason = "provider_auth_rejected"
		case rec.Code == http.StatusTooManyRequests:
			reason = "provider_rate_limited"
		case rec.Code >= 200 && rec.Code < 300:
			reason = "invalid_ai_response"
		default:
			reason = "upstream_request_failed"
		}
	}
	fields := log.Fields{"component": "connection_test", "stage": "chat_completions", "model": request.Model,
		"provider": provider, "upstream_status": rec.Code, "duration_ms": time.Since(start).Milliseconds(), "result": "success"}
	if !ok {
		fields["result"] = "failed"
		fields["reason"] = reason
		log.WithFields(fields).Warn("AI connection test failed")
	} else {
		log.WithFields(fields).Info("AI connection test succeeded")
	}
	c.JSON(http.StatusOK, gin.H{"ok": ok, "status": rec.Code,
		"duration_ms": time.Since(start).Milliseconds(), "model": request.Model, "provider": provider,
		"stage": "chat_completions", "reason": reason})
}
