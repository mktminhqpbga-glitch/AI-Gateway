package tenantcli

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
)

func (a *API) standardChat(c *gin.Context, identity *Identity) {
	if !a.rateLimit(c) {
		return
	}
	var body map[string]json.RawMessage
	if !readChatJSON(c, &body) {
		return
	}
	var modelID string
	var messages []json.RawMessage
	if json.Unmarshal(body["model"], &modelID) != nil || strings.TrimSpace(modelID) == "" ||
		json.Unmarshal(body["messages"], &messages) != nil || len(messages) == 0 {
		sendError(c, ErrInvalid)
		return
	}
	var stream bool
	var streamOptions struct {
		IncludeUsage bool `json:"include_usage"`
	}
	if raw := body["stream"]; raw != nil && json.Unmarshal(raw, &stream) != nil {
		sendError(c, ErrInvalid)
		return
	}
	if raw := body["stream_options"]; raw != nil && json.Unmarshal(raw, &streamOptions) != nil {
		sendError(c, ErrInvalid)
		return
	}
	if modelID == "text-default" {
		model, err := a.Store.DefaultModelForKey(identity.Key, "text")
		if err != nil {
			sendError(c, err)
			return
		}
		modelID = model.ID
	}
	c.Set("tenant-model-id", modelID)
	if err := a.Store.ValidatePluginRoute(modelID, "text", "generate"); err != nil {
		sendError(c, err)
		return
	}
	if a.Executor == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"message": "Dịch vụ chat tenant chưa sẵn sàng."}})
		return
	}

	// Stream preferences affect only the HTTP response. The metered job uses
	// the same non-streaming execution and idempotency as the native tenant API.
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
	job, err := a.Store.Submit(identity, modelID, "text", "generate", requestKey, payload)
	if err != nil {
		sendError(c, err)
		return
	}
	c.Set("tenant-job-id", job.ID)
	c.Header("X-AI-Gateway-Job-Id", job.ID)
	c.Header("X-Tenant-Job-Id", job.ID)
	// OpenAI clients otherwise retry 5xx responses after a job may already have run.
	c.Header("X-Should-Retry", "false")
	a.Schedule()

	// Keep HTTP status available for upstream and quota errors. A client
	// disconnect stops waiting but does not change the durable job's outcome.
	ctx, cancel := context.WithTimeout(c.Request.Context(), tenantExecutionTimeout)
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		job, err := a.Store.GetJobForKey(identity.User.ID, identity.Key.ID, job.ID)
		if err != nil {
			sendError(c, err)
			return
		}
		switch job.Status {
		case "completed":
			writeStandardChat(c, job, stream, streamOptions.IncludeUsage)
			return
		case "queued", "running", "resuming":
		default:
			c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"message": "Gateway không nhận được kết quả hoàn tất. Kiểm tra tác vụ trong AI-Gateway."}})
			return
		}
		select {
		case <-ctx.Done():
			if c.Request.Context().Err() != nil {
				c.Status(499)
				return
			}
			c.JSON(http.StatusGatewayTimeout, gin.H{"error": gin.H{"message": "Hết thời gian chờ. Xem trạng thái tác vụ trong AI-Gateway."}})
			return
		case <-ticker.C:
		}
	}
}

func writeStandardChat(c *gin.Context, job Job, stream, includeUsage bool) {
	var response map[string]json.RawMessage
	var choices []map[string]json.RawMessage
	if json.Unmarshal(job.Output, &response) != nil || json.Unmarshal(response["choices"], &choices) != nil || len(choices) == 0 {
		c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"message": "Gateway nhận được phản hồi chat không hợp lệ."}})
		return
	}
	response["model"], _ = json.Marshal(job.ModelID)
	if !stream {
		c.JSON(http.StatusOK, response)
		return
	}
	data, err := formatStandardChatStream(response, choices, includeUsage)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"message": "Gateway nhận được phản hồi chat không hợp lệ."}})
		return
	}
	c.Header("X-Accel-Buffering", "no")
	c.Data(http.StatusOK, "text/event-stream; charset=utf-8", data)
}

func formatStandardChatStream(response map[string]json.RawMessage, choices []map[string]json.RawMessage, includeUsage bool) ([]byte, error) {
	chunk := gin.H{"object": "chat.completion.chunk"}
	for _, field := range []string{"id", "created", "model", "system_fingerprint", "service_tier"} {
		if raw := response[field]; raw != nil {
			chunk[field] = raw
		}
	}
	deltas := make([]gin.H, 0, len(choices))
	finishes := make([]gin.H, 0, len(choices))
	for i, choice := range choices {
		var delta map[string]json.RawMessage
		if err := json.Unmarshal(choice["message"], &delta); err != nil {
			return nil, err
		}
		if raw := delta["tool_calls"]; raw != nil && string(raw) != "null" {
			var calls []map[string]json.RawMessage
			if err := json.Unmarshal(raw, &calls); err != nil {
				return nil, err
			}
			for index, call := range calls {
				if call != nil {
					call["index"], _ = json.Marshal(index)
				}
			}
			delta["tool_calls"], _ = json.Marshal(calls)
		}
		index := any(i)
		if raw := choice["index"]; raw != nil {
			index = raw
		}
		deltas = append(deltas, gin.H{"index": index, "delta": delta, "finish_reason": nil, "logprobs": choice["logprobs"]})
		finishes = append(finishes, gin.H{"index": index, "delta": gin.H{}, "finish_reason": choice["finish_reason"], "logprobs": nil})
	}
	var buffer bytes.Buffer
	writeChunk := func(choices []gin.H) error {
		chunk["choices"] = choices
		data, err := json.Marshal(chunk)
		if err != nil {
			return err
		}
		buffer.WriteString("data: ")
		buffer.Write(data)
		buffer.WriteString("\n\n")
		return nil
	}
	if includeUsage {
		chunk["usage"] = nil
	}
	if err := writeChunk(deltas); err != nil {
		return nil, err
	}
	if err := writeChunk(finishes); err != nil {
		return nil, err
	}
	if includeUsage && response["usage"] != nil {
		chunk["usage"] = response["usage"]
		if err := writeChunk([]gin.H{}); err != nil {
			return nil, err
		}
	}
	buffer.WriteString("data: [DONE]\n\n")
	return buffer.Bytes(), nil
}
