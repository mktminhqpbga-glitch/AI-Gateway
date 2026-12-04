package tenantcli

import (
	"encoding/json"
	"strings"
)

// hasBoundedInlineVideo allows one inline video to account for bytes above the
// standard JSON budget. It does not expand the budget for the rest of the request.
func hasBoundedInlineVideo(body map[string]json.RawMessage, size int) bool {
	if size > MaxTenantVideoChatJSONBytes {
		return false
	}
	var messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(body["messages"], &messages) != nil {
		return false
	}
	videoBytes := 0
	for _, message := range messages {
		var parts []struct {
			Type     string `json:"type"`
			VideoURL struct {
				URL string `json:"url"`
			} `json:"video_url"`
		}
		if message.Role != "user" || json.Unmarshal(message.Content, &parts) != nil {
			continue
		}
		for _, part := range parts {
			if part.Type != "video_url" {
				continue
			}
			url := part.VideoURL.URL
			if videoBytes != 0 || !strings.HasPrefix(url, "data:video/mp4;base64,") &&
				!strings.HasPrefix(url, "data:video/webm;base64,") {
				return false
			}
			videoBytes = len(url)
		}
	}
	return videoBytes > 0 && size-videoBytes <= maxTenantJSONBytes
}
