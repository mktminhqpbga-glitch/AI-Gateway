package tenantcli

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	translatorcommon "github.com/router-for-me/CLIProxyAPI/v8/internal/translator/common"
)

const (
	defaultRequestBytes = 1_000_000
	// Gemini's inline request limit includes base64 and the rest of the JSON.
	maxChatRequestBytes = 20_000_000
	chatInputsBucket    = "chat_inputs"
)

var (
	errChatRequestTooLarge = errors.New("Tổng yêu cầu phân tích vượt 20 MB sau khi mã hóa. Hãy nén video, giảm kích thước tệp hoặc gửi ít tệp hơn.")
	errTextRequestTooLarge = errors.New("Yêu cầu văn bản không có tệp đính kèm vượt 1 MB.")
)

func readChatRequest(c *gin.Context, body *map[string]json.RawMessage) bool {
	if c.Request.ContentLength > maxChatRequestBytes {
		sendError(c, errChatRequestTooLarge)
		return false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxChatRequestBytes)
	if mediaType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type")); mediaType == "multipart/form-data" {
		payload, err := readChatMultipart(c.Request)
		if err != nil {
			var exceeded *http.MaxBytesError
			if errors.As(err, &exceeded) {
				err = errChatRequestTooLarge
			}
			sendError(c, err)
			return false
		}
		*body = payload
		return true
	}
	raw, err := io.ReadAll(c.Request.Body)
	var exceeded *http.MaxBytesError
	switch {
	case errors.As(err, &exceeded):
		sendError(c, errChatRequestTooLarge)
	case err != nil || json.Unmarshal(raw, body) != nil:
		sendError(c, ErrInvalid)
	default:
		return true
	}
	return false
}

// prepareChatAttachments keeps the order of the supplied parts and leaves the
// original request intact unless a plain text document needs to be inlined.
func prepareChatAttachments(payload map[string]json.RawMessage, model Model) (hasFile, changed bool, err error) {
	var messages []map[string]json.RawMessage
	if json.Unmarshal(payload["messages"], &messages) != nil {
		return false, false, nil
	}
	nativeAV := supportsChatVideo(model)
	for _, message := range messages {
		var parts []json.RawMessage
		if json.Unmarshal(message["content"], &parts) != nil {
			continue
		}
		var role string
		_ = json.Unmarshal(message["role"], &role)
		changedMessage := false
		for i, raw := range parts {
			hasData, replacement, partErr := chatAttachment(raw, nativeAV)
			if partErr == nil && hasData && role != "user" {
				partErr = errors.New("chỉ hỗ trợ tệp trong tin nhắn của người dùng (role=user)")
			}
			if partErr != nil {
				return false, false, fmt.Errorf("%w. Tệp đính kèm ở mục %d: %s.", ErrInvalid, i+1, partErr)
			}
			hasFile = hasFile || hasData
			if replacement != nil {
				parts[i] = replacement
				changedMessage = true
			}
		}
		if changedMessage {
			message["content"], err = json.Marshal(parts)
			if err != nil {
				return false, false, err
			}
			changed = true
		}
	}
	if changed {
		payload["messages"], err = json.Marshal(messages)
	}
	return hasFile, changed, err
}

func supportsChatVideo(model Model) bool {
	switch model.Provider {
	case "gemini", "vertex":
		return true
	case "google":
		// The OpenAI model catalog reports Google's ownership for built-in Gemini.
		info := registry.LookupModelInfo(model.UpstreamModel, "gemini")
		return info != nil && info.Type == "gemini" && slices.Contains(info.SupportedInputModalities, "video")
	default:
		return false
	}
}

func chatAttachment(raw json.RawMessage, nativeAV bool) (bool, json.RawMessage, error) {
	part := ojson.GetBytesNoCopy(raw, "@this")
	var mimeType, data string
	var ok bool
	switch part.Get("type").String() {
	case "image_url":
		image := part.Get("image_url.url").String()
		if len(image) < len("data:") || !strings.EqualFold(image[:len("data:")], "data:") {
			return false, nil, nil // Preserve the existing handling of remote image URLs.
		}
		mimeType, data, ok = translatorcommon.NormalizeOpenAIFileData("", "", image)
		if !ok || !strings.HasPrefix(mimeType, "image/") {
			return false, nil, errors.New("image_url phải chứa dữ liệu ảnh")
		}
	case "video_url":
		if !nativeAV {
			return false, nil, videoInputError()
		}
		mimeType, data, ok = translatorcommon.NormalizeOpenAIFileData("", "", part.Get("video_url.url").String())
		if !ok || !strings.HasPrefix(mimeType, "video/") {
			return false, nil, errors.New("gửi video dưới dạng video_url.url chứa data:video/...;base64,... hoặc file.file_data")
		}
	case "input_video":
		return false, nil, errors.New("dùng video_url.url hoặc file.file_data khi gửi video tới Chat Completions")
	case "input_audio":
		data = part.Get("input_audio.data").String()
	case "file":
		fileData := part.Get("file.file_data").String()
		if fileData == "" {
			return false, nil, nil // The provider still handles existing file IDs.
		}
		name := part.Get("file.filename").String()
		ext := strings.ToLower(filepath.Ext(name))
		fallback := ""
		if ext == ".md" {
			fallback = "text/markdown"
		}
		mimeType, data, ok = translatorcommon.NormalizeOpenAIFileData(name, fallback, fileData)
		if !ok {
			return false, nil, errors.New("file_data cần có MIME trong data URL hoặc tên tệp kèm phần mở rộng")
		}
		if !nativeAV && strings.HasPrefix(mimeType, "video/") {
			return false, nil, videoInputError()
		}
		if (ext == ".txt" || ext == ".md") && (mimeType == "text/plain" || mimeType == "text/markdown") {
			decoded, err := base64.StdEncoding.DecodeString(data)
			if err != nil || len(decoded) == 0 || !utf8.Valid(decoded) {
				return false, nil, errors.New("tệp văn bản phải là UTF-8 được mã hóa base64")
			}
			replacement, err := json.Marshal(map[string]string{"type": "text", "text": name + "\n" + string(decoded)})
			return true, replacement, err
		}
	default:
		return false, nil, nil
	}
	n, err := io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
	if err != nil || n == 0 {
		return false, nil, errors.New("dữ liệu base64 rỗng hoặc không hợp lệ")
	}
	return true, nil, nil
}

func videoInputError() error {
	return errors.New("model đã chọn không nhận video gốc qua Gateway. Chọn Gemini để giữ âm thanh hoặc chọn Phân tích bằng khung hình")
}
