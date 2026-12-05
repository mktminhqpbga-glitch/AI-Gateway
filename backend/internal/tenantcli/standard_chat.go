package tenantcli

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
)

func (a *API) standardChatCompletion(c *gin.Context, identity *Identity) {
	var body map[string]json.RawMessage
	if !readChatRequest(c, &body) {
		return
	}
	var model string
	var messages []json.RawMessage
	var stream bool
	if json.Unmarshal(body["model"], &model) != nil || strings.TrimSpace(model) == "" ||
		json.Unmarshal(body["messages"], &messages) != nil || len(messages) == 0 ||
		(body["stream"] != nil && json.Unmarshal(body["stream"], &stream) != nil) {
		sendError(c, ErrInvalid)
		return
	}
	model = strings.TrimSpace(model)
	if model == "text-default" {
		route, err := a.Store.DefaultModelForKey(identity.Key, "text")
		if err != nil {
			sendError(c, err)
			return
		}
		model = route.ID
	}
	if !a.rateLimit(c) {
		return
	}
	if err := a.Store.ValidatePluginRoute(model, "text", "generate"); err != nil {
		sendError(c, err)
		return
	}
	// The tenant worker meters the completed response. Stream clients receive
	// that same response as SSE once it has been accounted for.
	delete(body, "stream")
	delete(body, "stream_options")
	payload, err := json.Marshal(body)
	if err != nil {
		sendError(c, ErrInvalid)
		return
	}
	requestKey := c.GetHeader("Idempotency-Key")
	if requestKey == "" {
		requestKey = id()
	}
	job, err := a.Store.Submit(identity, model, "text", "generate", requestKey, payload)
	if err != nil {
		sendError(c, err)
		return
	}
	c.Header("X-Tenant-Job-Id", job.ID)
	a.Schedule()

	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Minute)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		current, err := a.Store.GetJobForKey(identity.User.ID, identity.Key.ID, job.ID)
		if err != nil {
			sendError(c, err)
			return
		}
		switch current.Status {
		case "completed":
			writeStandardCompletion(c, current.Output, stream)
			return
		case "queued", "running":
		default:
			c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"message": "Tác vụ văn bản không hoàn tất. Kiểm tra mã tác vụ trước khi gửi lại."}})
			return
		}
		select {
		case <-ctx.Done():
			if c.Request.Context().Err() == nil {
				c.JSON(http.StatusGatewayTimeout, gin.H{"error": gin.H{"message": "Hết thời gian chờ. Kiểm tra mã tác vụ trước khi gửi lại."}})
			}
			return
		case <-ticker.C:
		}
	}
}

func writeStandardCompletion(c *gin.Context, raw json.RawMessage, stream bool) {
	var result struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Created int64           `json:"created"`
		Usage   json.RawMessage `json:"usage"`
		Choices []struct {
			Index        int            `json:"index"`
			Message      map[string]any `json:"message"`
			FinishReason string         `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &result) != nil || len(result.Choices) == 0 {
		c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"message": "Provider trả về phản hồi văn bản không hợp lệ."}})
		return
	}
	if !stream {
		c.Data(http.StatusOK, "application/json", raw)
		return
	}

	deltas, finishes := make([]gin.H, 0, len(result.Choices)), make([]gin.H, 0, len(result.Choices))
	for _, choice := range result.Choices {
		if calls, ok := choice.Message["tool_calls"].([]any); ok {
			for index, item := range calls {
				if call, ok := item.(map[string]any); ok {
					call["index"] = index
				}
			}
		}
		deltas = append(deltas, gin.H{"index": choice.Index, "delta": choice.Message, "finish_reason": nil})
		finishes = append(finishes, gin.H{"index": choice.Index, "delta": gin.H{}, "finish_reason": choice.FinishReason})
	}
	chunk := gin.H{"id": result.ID, "object": "chat.completion.chunk", "created": result.Created, "model": result.Model}
	c.Header("Content-Type", "text/event-stream")
	for _, choices := range [][]gin.H{deltas, finishes, {}} {
		chunk["choices"] = choices
		if len(choices) == 0 && len(result.Usage) != 0 {
			chunk["usage"] = result.Usage
		}
		payload, _ := json.Marshal(chunk)
		_, _ = c.Writer.WriteString("data: " + string(payload) + "\n\n")
	}
	_, _ = c.Writer.WriteString("data: [DONE]\n\n")
}
