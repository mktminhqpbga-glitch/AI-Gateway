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
)

// TestAIConnection uses the same authenticated model routing as normal requests.
func (s *Server) TestAIConnection(c *gin.Context) {
	var request struct {
		Model string `json:"model"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if c.ShouldBindJSON(&request) != nil || request.Model == "" || len(request.Model) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Model không hợp lệ"})
		return
	}
	if s.handlers == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "CLI chưa sẵn sàng"})
		return
	}
	handler := openai.NewOpenAIAPIHandler(s.handlers)
	found := false
	for _, item := range handler.Models() {
		if item["id"] == request.Model {
			found = true
			break
		}
	}
	if !found {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Model không có trong danh mục CLI"})
		return
	}
	body, _ := json.Marshal(gin.H{"model": request.Model, "stream": false,
		"messages": []gin.H{{"role": "user", "content": "Reply with OK."}}, "max_tokens": 16})
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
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
	ok := rec.Code >= 200 && rec.Code < 300 && valid
	c.JSON(http.StatusOK, gin.H{"ok": ok, "status": rec.Code,
		"duration_ms": time.Since(start).Milliseconds(), "model": request.Model})
}
