package tenantcli

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/MoeForge/moego/json"
)

const maxChatMultipartParts = 64

// The caller limits the entire HTTP body. Parts are read in wire order so
// each fragment of text stays next to the attachments it describes.
func readChatMultipart(r *http.Request) (map[string]json.RawMessage, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, ErrInvalid
	}
	payload := map[string]json.RawMessage{}
	fields := map[string]json.RawMessage{}
	var content []map[string]any
	for index := 0; ; index++ {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			var exceeded *http.MaxBytesError
			if errors.As(err, &exceeded) {
				return nil, err
			}
			return nil, ErrInvalid
		}
		if index >= maxChatMultipartParts {
			return nil, fmt.Errorf("%w. Một yêu cầu multipart hỗ trợ tối đa %d phần", ErrInvalid, maxChatMultipartParts)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			var exceeded *http.MaxBytesError
			if errors.As(err, &exceeded) {
				return nil, err
			}
			return nil, ErrInvalid
		}
		name := part.FormName()
		filename := part.FileName()
		switch name {
		case "file":
			item, err := chatUpload(filename, data)
			if err != nil {
				return nil, fmt.Errorf("%w. Phần %d: %s", ErrInvalid, index+1, err)
			}
			content = append(content, item)
		case "text":
			if filename != "" || !utf8.Valid(data) || strings.TrimSpace(string(data)) == "" {
				return nil, ErrInvalid
			}
			content = append(content, map[string]any{"type": "text", "text": string(data)})
		case "request", "model", "stream":
			if _, duplicate := fields[name]; duplicate || filename != "" {
				return nil, ErrInvalid
			}
			fields[name] = data
		default:
			return nil, fmt.Errorf("%w. Trường multipart không được hỗ trợ: %s", ErrInvalid, name)
		}
	}
	if raw, ok := fields["request"]; ok {
		if json.Unmarshal(raw, &payload) != nil || payload == nil {
			return nil, ErrInvalid
		}
	}
	if raw, ok := fields["model"]; ok {
		if _, duplicate := payload["model"]; duplicate || !utf8.Valid(raw) || strings.TrimSpace(string(raw)) == "" {
			return nil, ErrInvalid
		}
		payload["model"], _ = json.Marshal(string(raw))
	}
	if raw, ok := fields["stream"]; ok {
		if _, duplicate := payload["stream"]; duplicate || (string(raw) != "true" && string(raw) != "false") {
			return nil, ErrInvalid
		}
		payload["stream"] = raw
	}
	var messages []json.RawMessage
	if raw, ok := payload["messages"]; ok && json.Unmarshal(raw, &messages) != nil {
		return nil, ErrInvalid
	}
	if len(content) != 0 {
		message, err := json.Marshal(map[string]any{"role": "user", "content": content})
		if err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	if len(messages) == 0 {
		return nil, ErrInvalid
	}
	payload["messages"], err = json.Marshal(messages)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if len(encoded) > maxChatRequestBytes {
		return nil, errChatRequestTooLarge
	}
	return payload, nil
}

func chatUpload(filename string, data []byte) (map[string]any, error) {
	if filename == "" || len(filename) > 255 || !utf8.ValidString(filename) || len(data) == 0 {
		return nil, errors.New("tệp cần có tên và nội dung")
	}
	contentType := http.DetectContentType(data)
	switch contentType {
	case "application/pdf", "image/png", "image/jpeg", "image/webp", "image/gif", "video/mp4", "video/webm":
	default:
		switch strings.ToLower(filepath.Ext(filename)) {
		case ".txt", ".md", ".csv", ".tsv", ".log", ".json":
			if utf8.Valid(data) && !strings.ContainsRune(string(data), 0) {
				return map[string]any{"type": "text", "text": filename + "\n" + string(data)}, nil
			}
		}
		return nil, errors.New("chỉ hỗ trợ tài liệu PDF, văn bản UTF-8, ảnh PNG/JPEG/WebP/GIF và video MP4/WebM")
	}
	url := "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data)
	if strings.HasPrefix(contentType, "image/") {
		return map[string]any{"type": "image_url", "image_url": map[string]string{"url": url}}, nil
	}
	if strings.HasPrefix(contentType, "video/") {
		return map[string]any{"type": "video_url", "video_url": map[string]string{"url": url}}, nil
	}
	return map[string]any{"type": "file", "file": map[string]string{"filename": filename, "file_data": url}}, nil
}
