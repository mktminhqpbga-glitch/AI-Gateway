package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"fmt"
	"mime"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

const geminiVoiceSampleRate = 24000

func isGeminiVoiceProvider(provider string) bool {
	return provider == "google" || provider == "gemini"
}

func isTenantGeminiVoice(model tenantcli.Model) bool {
	return model.Kind == "voice" && isGeminiVoiceProvider(model.Provider)
}

func (s *Server) tenantCatalogVoiceAvailable(entry map[string]any) bool {
	model, _ := entry["id"].(string)
	provider, _ := entry["owned_by"].(string)
	if !isGeminiVoiceProvider(provider) {
		return s.gatewayCore == nil && tenantVoiceRouteAvailable(provider, model)
	}
	if s.gatewayCore != nil {
		kind, _ := entry["type"].(string)
		return (kind == "" || kind == "gemini" || kind == "gemini-interactions") && registry.IsGeminiSpeechModel(model)
	}
	ready, _ := s.geminiVoiceCandidates(model)
	return ready
}

func (s *Server) geminiVoiceCandidates(model string) (bool, map[string]struct{}) {
	excluded := make(map[string]struct{})
	if s.handlers == nil || s.handlers.AuthManager == nil || s.handlers.AuthManager.HomeEnabled() {
		return false, excluded
	}
	manager := s.handlers.AuthManager
	ready := false
	for _, id := range manager.IDsByProvider("gemini") {
		credential, _ := manager.GetByID(id)
		if credential != nil && !credential.Disabled && credential.Status != coreauth.StatusDisabled &&
			strings.TrimSpace(credential.Attributes[coreauth.AttributeAPIKey]) != "" &&
			registry.GetGlobalRegistry().ClientSupportsModel(id, model) &&
			registry.IsGeminiSpeechModel(manager.ResolveExecutionModel(credential, model)) {
			ready = true
		} else {
			excluded[id] = struct{}{}
		}
	}
	return ready, excluded
}

type geminiVoiceInput struct{ text, voice string }

func parseGeminiVoiceInput(input map[string]json.RawMessage) (geminiVoiceInput, error) {
	fields := make(map[string]string, len(input))
	for name, value := range input {
		switch name {
		case "input", "text", "prompt", "voice", "voice_id", "response_format", "task":
			var text string
			if err := json.Unmarshal(value, &text); err != nil {
				return geminiVoiceInput{}, fmt.Errorf("%w: tham số Gemini TTS phải là văn bản", tenantcli.ErrInvalid)
			}
			fields[name] = strings.TrimSpace(text)
		default:
			return geminiVoiceInput{}, fmt.Errorf("%w: Gemini TTS chỉ nhận văn bản, tên giọng và định dạng WAV", tenantcli.ErrInvalid)
		}
	}
	if format := fields["response_format"]; format != "" && format != "wav" {
		return geminiVoiceInput{}, fmt.Errorf("%w: Gemini TTS xuất WAV. Hãy dùng response_format=wav.", tenantcli.ErrInvalid)
	}
	text := cmp.Or(fields["input"], fields["text"], fields["prompt"])
	if text == "" {
		return geminiVoiceInput{}, fmt.Errorf("%w: nhập văn bản để tạo giọng Gemini", tenantcli.ErrInvalid)
	}
	return geminiVoiceInput{text: text, voice: cmp.Or(fields["voice"], fields["voice_id"], "Kore")}, nil
}

func (input geminiVoiceInput) request(model string) (string, sdktranslator.Format, []byte, error) {
	model = strings.TrimPrefix(model, "models/")
	if registry.IsGeminiInteractionsSpeechModel(model) {
		body, err := json.Marshal(map[string]any{
			"model": model, "input": input.text, "store": false,
			"response_format": map[string]string{"type": "audio"},
			"generation_config": map[string]any{
				"speech_config": []map[string]string{{"voice": input.voice}},
			},
		})
		return "/v1beta/interactions", sdktranslator.FormatInteractions, body, err
	}
	body, err := json.Marshal(map[string]any{
		"contents": []any{map[string]any{"role": "user", "parts": []any{map[string]string{"text": input.text}}}},
		"generationConfig": map[string]any{
			"responseModalities": []string{"AUDIO"},
			"speechConfig": map[string]any{"voiceConfig": map[string]any{
				"prebuiltVoiceConfig": map[string]string{"voiceName": input.voice},
			}},
		},
	})
	return "/v1beta/models/" + model + ":generateContent", sdktranslator.FormatGemini, body, err
}

func (s *Server) executeTenantGeminiVoice(ctx context.Context, store *tenantcli.Store, job tenantcli.Job) (json.RawMessage, int64, string, error) {
	var input map[string]json.RawMessage
	if json.Unmarshal(job.Input, &input) != nil {
		return nil, 0, "", fmt.Errorf("%w: dữ liệu tác vụ Gemini TTS không hợp lệ", tenantcli.ErrTerminalUpstreamFailure)
	}
	speech, err := parseGeminiVoiceInput(input)
	if err != nil {
		return nil, 0, "", fmt.Errorf("%w: %v", tenantcli.ErrTerminalUpstreamFailure, err)
	}
	ctx = store.TraceContext(ctx, job.ID)
	model := job.Snapshot.UpstreamModel
	var raw []byte
	var status int
	var format sdktranslator.Format
	if s.gatewayCore != nil {
		if !registry.IsGeminiSpeechModel(model) {
			return nil, 0, "", fmt.Errorf("%w: model Gemini TTS không hợp lệ", tenantcli.ErrTerminalUpstreamFailure)
		}
		path, providerFormat, body, errBuild := speech.request(model)
		if errBuild != nil {
			return nil, 0, "", fmt.Errorf("%w: không thể tạo yêu cầu Gemini TTS", tenantcli.ErrTerminalUpstreamFailure)
		}
		format = providerFormat
		raw, status, err = s.gatewayCore.execute(ctx, http.MethodPost, path, body)
	} else {
		ready, excluded := s.geminiVoiceCandidates(model)
		if !ready {
			return nil, 0, "", fmt.Errorf("%w: không có khóa Gemini khả dụng cho model tạo giọng", tenantcli.ErrTerminalUpstreamFailure)
		}
		manager := s.handlers.AuthManager
		credential, errSelect := manager.SelectAuthExcluding(ctx, "gemini", model, coreexecutor.Options{}, excluded)
		if errSelect != nil || credential == nil {
			return nil, 0, "", fmt.Errorf("%w: không chọn được khóa Gemini cho model tạo giọng", tenantcli.ErrTerminalUpstreamFailure)
		}
		path, providerFormat, body, errBuild := speech.request(manager.ResolveExecutionModel(credential, model))
		if errBuild != nil {
			return nil, 0, "", fmt.Errorf("%w: không thể tạo yêu cầu Gemini TTS", tenantcli.ErrTerminalUpstreamFailure)
		}
		format = providerFormat
		opts := coreexecutor.Options{SourceFormat: format, ResponseFormat: format, OriginalRequest: body,
			Metadata: map[string]any{coreexecutor.PinnedAuthMetadataKey: credential.ID, coreexecutor.RequestPathMetadataKey: path}}
		var result coreexecutor.Response
		result, err = manager.Execute(ctx, []string{"gemini"}, coreexecutor.Request{Model: model, Payload: body}, opts)
		raw, status = result.Payload, http.StatusOK
		if err != nil {
			status = clienterror.HTTPStatusFromError(err)
		}
	}
	if status >= http.StatusBadRequest && status < http.StatusInternalServerError && status != http.StatusRequestTimeout {
		return nil, 0, "", fmt.Errorf("%w: Gemini TTS từ chối yêu cầu (HTTP %d)", tenantcli.ErrTerminalUpstreamFailure, status)
	}
	if err != nil || status != http.StatusOK {
		return nil, 0, "", fmt.Errorf("không nhận được kết quả Gemini TTS (HTTP %d)", status)
	}
	wav, err := decodeGeminiVoiceWAV(raw, format == sdktranslator.FormatInteractions)
	if err != nil {
		return nil, 0, "", err
	}
	return saveTenantVoiceOutput(store, job, wav)
}

func decodeGeminiVoiceWAV(raw []byte, interactions bool) ([]byte, error) {
	type audioPart struct {
		Type         string
		MIMEType     string `json:"mimeType"`
		MIMETypeWire string `json:"mime_type"`
		Data         []byte `json:"data"`
	}
	var reply struct {
		Steps []struct {
			Type    string
			Content []audioPart
		}
		Candidates []struct {
			Content struct {
				Parts []struct {
					InlineData audioPart `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if len(raw) > gatewayResponseLimit || json.Unmarshal(raw, &reply) != nil {
		return nil, fmt.Errorf("phản hồi Gemini TTS không có âm thanh hợp lệ")
	}
	var parts []audioPart
	if interactions {
		for _, step := range reply.Steps {
			if step.Type != "model_output" {
				continue
			}
			for _, part := range step.Content {
				if part.Type == "audio" && len(part.Data) > 0 {
					parts = append(parts, part)
				}
			}
		}
	} else if len(reply.Candidates) != 0 {
		for _, part := range reply.Candidates[0].Content.Parts {
			if len(part.InlineData.Data) > 0 {
				parts = append(parts, part.InlineData)
			}
		}
	}
	if len(parts) == 1 {
		data := parts[0].Data
		if len(data) > 44 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE" &&
			int(binary.LittleEndian.Uint32(data[4:8])) == len(data)-8 {
			return data, nil
		}
	}
	// Gemini supplies mono, signed PCM16 little-endian at 24 kHz when audio is raw.
	wav := make([]byte, 44)
	for _, part := range parts {
		mediaType, params, err := mime.ParseMediaType(cmp.Or(part.MIMETypeWire, part.MIMEType))
		if err != nil || mediaType != "audio/l16" && mediaType != "audio/pcm" ||
			(params["rate"] != "" && params["rate"] != "24000") || (params["channels"] != "" && params["channels"] != "1") ||
			(params["codec"] != "" && params["codec"] != "pcm") || len(part.Data)%2 != 0 {
			return nil, fmt.Errorf("định dạng âm thanh PCM của Gemini TTS không hợp lệ")
		}
		wav = append(wav, part.Data...)
	}
	if len(wav) == 44 {
		return nil, fmt.Errorf("Gemini TTS trả về âm thanh rỗng")
	}
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(len(wav)-8))
	copy(wav[8:16], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(wav[22:24], 1) // mono
	binary.LittleEndian.PutUint32(wav[24:28], geminiVoiceSampleRate)
	binary.LittleEndian.PutUint32(wav[28:32], geminiVoiceSampleRate*2)
	binary.LittleEndian.PutUint16(wav[32:34], 2)
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(len(wav)-44))
	return wav, nil
}

func saveTenantVoiceOutput(store *tenantcli.Store, job tenantcli.Job, raw []byte) (json.RawMessage, int64, string, error) {
	media, err := store.PutMedia(job.UserID, job.KeyID, job.ID, bytes.NewReader(raw), tenantcli.MaxMediaFileSize)
	if err != nil {
		return nil, 0, "", fmt.Errorf("cannot store generated voice: %w", err)
	}
	output, err := json.Marshal(map[string]any{
		"object": "audio", "media_id": media.ID, "mime": media.MIME,
		"size": media.Size, "url": "/v1/tenant/media/" + media.ID,
	})
	return output, 1, "", err
}
