package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	runtimeexecutor "github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

var (
	veoResourceID    = regexp.MustCompile("^[A-Za-z0-9_-]{1,200}$")
	veoProjectNumber = regexp.MustCompile("^[0-9]{1,32}$")
	veoLocation      = regexp.MustCompile("^[a-z]+(?:-[a-z]+)+[0-9]+$")
)

func isVeoModel(name string) bool {
	return name == "veo-3.1-generate-001" || name == "veo-3.1-fast-generate-001"
}

func isTenantVeoModel(model tenantcli.Model) bool {
	return model.Kind == "video" && (model.Provider == "vertex" || model.Provider == "google")
}

func (s *Server) useLegacyVeoAdapter(ctx context.Context, job tenantcli.Job) bool {
	model := job.Snapshot.UpstreamModel
	if !tenantcli.IsVertexVeoModel(model) {
		return false
	}
	if job.PriceUnit == "video_second" {
		return true
	}
	if job.UpstreamJobID == "" {
		ready, _ := s.veoCandidates(model)
		return !ready && s.vertexVeoCredential(ctx, model, "") != nil
	}
	// Older receipts may use an endpoint (for example global) that differs
	// from the current adapter. Match the stored receipt without resubmitting.
	credential := s.vertexVeoCredential(ctx, model, job.UpstreamAuthID)
	if credential == nil || credential.ID != job.UpstreamAuthID {
		return false
	}
	if target, ok := veoCredentialTarget(credential); ok {
		if _, matches := target.operationModel(job.UpstreamJobID); matches {
			return false
		}
	}
	_, resource := vertexVeoEndpoint(credential, model)
	return (vertexVeoClient{resource: resource}).validOperation(job.UpstreamJobID)
}

func veoCredentialTarget(auth *coreauth.Auth) (veoTarget, bool) {
	if auth == nil || auth.Disabled || auth.Status == coreauth.StatusDisabled ||
		auth.Provider != "vertex" || strings.TrimSpace(auth.Attributes["api_key"]) != "" {
		return veoTarget{}, false
	}
	project, location, err := runtimeexecutor.VertexServiceAccountScope(auth)
	if location == "global" {
		location = "us-central1"
	}
	if err != nil || !veoResourceID.MatchString(project) || !veoLocation.MatchString(location) {
		return veoTarget{}, false
	}
	return veoTarget{project: project, location: location}, true
}

// Match only published Veo models on eligible Vertex credentials, preserving
// aliases, prefixes, exclusions and the configured credential selector.
func (s *Server) veoCandidates(model string) (bool, map[string]struct{}) {
	excluded := make(map[string]struct{})
	if s.handlers == nil || s.handlers.AuthManager == nil || s.handlers.AuthManager.HomeEnabled() {
		return false, excluded
	}
	manager := s.handlers.AuthManager
	found := false
	for _, id := range manager.IDsByProvider("vertex") {
		auth, _ := manager.GetByID(id)
		_, eligible := veoCredentialTarget(auth)
		if eligible && registry.GetGlobalRegistry().ClientSupportsModel(id, model) &&
			isVeoModel(manager.ResolveExecutionModel(auth, model)) {
			found = true
		} else {
			excluded[id] = struct{}{}
		}
	}
	return found, excluded
}

type veoInput struct {
	Prompt      string
	References  []string
	Seconds     int
	AspectRatio string
	Resolution  string
}

func parseVeoInput(payload map[string]json.RawMessage) (veoInput, error) {
	input := veoInput{Seconds: 8}
	for name, value := range payload {
		var err error
		switch name {
		case "prompt":
			err = json.Unmarshal(value, &input.Prompt)
		case "references":
			err = json.Unmarshal(value, &input.References)
		case "aspect_ratio":
			err = json.Unmarshal(value, &input.AspectRatio)
		case "resolution":
			err = json.Unmarshal(value, &input.Resolution)
		case "seconds":
			var encoded string
			if len(value) != 0 && value[0] == '"' {
				err = json.Unmarshal(value, &encoded)
			} else {
				encoded = string(value)
			}
			if err == nil {
				input.Seconds, err = strconv.Atoi(encoded)
			}
		default:
			return input, fmt.Errorf("%w: Tham số Veo chưa hỗ trợ: %s", tenantcli.ErrInvalid, name)
		}
		if err != nil {
			return input, fmt.Errorf("%w: Giá trị tham số Veo không hợp lệ", tenantcli.ErrInvalid)
		}
	}
	input.Prompt = strings.TrimSpace(input.Prompt)
	if input.Prompt == "" || len(input.Prompt) > 16_000 {
		return input, fmt.Errorf("%w: Veo cần prompt từ 1 đến 16.000 byte", tenantcli.ErrInvalid)
	}
	if len(input.References) > 1 {
		return input, fmt.Errorf("%w: Veo nhận tối đa một ảnh khung đầu PNG hoặc JPEG", tenantcli.ErrInvalid)
	}
	if input.Seconds != 4 && input.Seconds != 6 && input.Seconds != 8 {
		return input, fmt.Errorf("%w: Thời lượng Veo phải là 4, 6 hoặc 8 giây", tenantcli.ErrInvalid)
	}
	if input.AspectRatio != "" && input.AspectRatio != "16:9" && input.AspectRatio != "9:16" {
		return input, fmt.Errorf("%w: Tỷ lệ Veo phải là 16:9 hoặc 9:16", tenantcli.ErrInvalid)
	}
	switch input.Resolution {
	case "", "720p", "1080p", "4k":
	default:
		return input, fmt.Errorf("%w: Độ phân giải Veo phải là 720p, 1080p hoặc 4k", tenantcli.ErrInvalid)
	}
	if (input.Resolution == "1080p" || input.Resolution == "4k") && input.Seconds != 8 {
		return input, fmt.Errorf("%w: Veo cần thời lượng 8 giây cho 1080p hoặc 4k", tenantcli.ErrInvalid)
	}
	return input, nil
}

type veoImage struct {
	MIMEType string `json:"mimeType"`
	Bytes    []byte `json:"bytesBase64Encoded"`
}

func buildVeoRequest(store *tenantcli.Store, job tenantcli.Job, input veoInput) ([]byte, error) {
	instance := map[string]any{"prompt": input.Prompt}
	if len(input.References) > 0 {
		media, file, err := store.GetMedia(job.UserID, job.KeyID, input.References[0])
		if err != nil {
			return nil, fmt.Errorf("%w: Ảnh khung đầu Veo không khả dụng", tenantcli.ErrTerminalUpstreamFailure)
		}
		defer file.Close()
		if (media.MIME != "image/png" && media.MIME != "image/jpeg") ||
			media.Size <= 0 || media.Size > tenantcli.MaxMediaReferenceBytes {
			return nil, fmt.Errorf("%w: Veo cần ảnh PNG hoặc JPEG tối đa 20 MB", tenantcli.ErrTerminalUpstreamFailure)
		}
		data, err := io.ReadAll(io.LimitReader(file, media.Size+1))
		if err != nil || int64(len(data)) != media.Size {
			return nil, fmt.Errorf("%w: Không đọc được ảnh khung đầu Veo", tenantcli.ErrTerminalUpstreamFailure)
		}
		instance["image"] = veoImage{MIMEType: media.MIME, Bytes: data}
	}
	parameters := map[string]any{"durationSeconds": input.Seconds, "sampleCount": 1, "generateAudio": false}
	if input.AspectRatio != "" {
		parameters["aspectRatio"] = input.AspectRatio
	}
	if input.Resolution != "" {
		parameters["resolution"] = input.Resolution
	}
	return json.Marshal(map[string]any{"instances": []any{instance}, "parameters": parameters})
}

type veoOperation struct {
	Name  string `json:"name"`
	Done  bool   `json:"done"`
	Error *struct {
		Code int `json:"code"`
	} `json:"error"`
	Response struct {
		Videos []struct {
			Bytes []byte `json:"bytesBase64Encoded"`
		} `json:"videos"`
		Filtered int `json:"raiMediaFilteredCount"`
	} `json:"response"`
}

type veoTarget struct {
	project  string
	location string
	model    string
}

func (t veoTarget) publisherModel() string {
	return "projects/" + t.project + "/locations/" + t.location + "/publishers/google/models/" + t.model
}

func (t veoTarget) url(action string) string {
	return "https://" + t.location + "-aiplatform.googleapis.com/v1/" + t.publisherModel() + ":" + action
}

func (t veoTarget) operationModel(name string) (string, bool) {
	parts := strings.Split(name, "/")
	if len(parts) != 10 || parts[0] != "projects" ||
		(parts[1] != t.project && !veoProjectNumber.MatchString(parts[1])) ||
		parts[2] != "locations" || parts[3] != t.location || parts[4] != "publishers" ||
		parts[5] != "google" || parts[6] != "models" || !isVeoModel(parts[7]) ||
		(t.model != "" && parts[7] != t.model) || parts[8] != "operations" ||
		!veoResourceID.MatchString(parts[9]) {
		return "", false
	}
	return parts[7], true
}

type veoClient struct {
	http    *http.Client
	prepare func(*http.Request) error
}

func (v veoClient) operation(ctx context.Context, target veoTarget, action string, payload []byte) (veoOperation, error) {
	var result veoOperation
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.url(action), bytes.NewReader(payload))
	if err != nil {
		return result, err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := v.prepare(req); err != nil {
		if action == "predictLongRunning" {
			return result, fmt.Errorf("%w: Không lấy được quyền Vertex AI cho Veo", tenantcli.ErrTerminalUpstreamFailure)
		}
		return result, errors.New("Không lấy được quyền Vertex AI để theo dõi Veo")
	}
	client := *v.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		return result, errors.New("Kết nối Google Veo gián đoạn")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if action == "predictLongRunning" && response.StatusCode >= 400 && response.StatusCode < 500 &&
			response.StatusCode != http.StatusRequestTimeout {
			return result, fmt.Errorf("%w: Vertex AI từ chối yêu cầu Veo (HTTP %d). Kiểm tra quyền dự án, vùng và tham số video.",
				tenantcli.ErrTerminalUpstreamFailure, response.StatusCode)
		}
		return result, fmt.Errorf("Google Veo HTTP %d", response.StatusCode)
	}
	// Vertex returns inline Base64 for a single video when storageUri is omitted.
	limit := int64(128 * 1024)
	if action == "fetchPredictOperation" {
		limit += 4 * ((tenantcli.MaxMediaFileSize + 2) / 3)
	}
	body := &io.LimitedReader{R: response.Body, N: limit + 1}
	if response.ContentLength > limit || json.NewDecoder(body).Decode(&result) != nil || body.N <= 0 {
		return result, errors.New("Phản hồi tác vụ Veo không hợp lệ hoặc vượt giới hạn")
	}
	return result, nil
}

func (s *Server) executeTenantVeo(ctx context.Context, store *tenantcli.Store, job tenantcli.Job) (json.RawMessage, int64, string, error) {
	if s.handlers == nil || s.handlers.AuthManager == nil || job.PriceUnit != "request" {
		return nil, 0, job.UpstreamJobID, errors.New("Route Veo cần Vertex AI và giá mỗi yêu cầu")
	}
	manager := s.handlers.AuthManager
	var auth *coreauth.Auth
	var target veoTarget
	if job.UpstreamJobID == "" {
		found, excluded := s.veoCandidates(job.Snapshot.UpstreamModel)
		if found {
			auth, _ = manager.SelectAuthExcluding(ctx, "vertex", job.Snapshot.UpstreamModel, coreexecutor.Options{}, excluded)
		}
		var ok bool
		target, ok = veoCredentialTarget(auth)
		if !ok {
			return nil, 0, "", fmt.Errorf("%w: Không có tài khoản dịch vụ Vertex AI khả dụng cho Veo", tenantcli.ErrTerminalUpstreamFailure)
		}
		target.model = manager.ResolveExecutionModel(auth, job.Snapshot.UpstreamModel)
		if !isVeoModel(target.model) {
			return nil, 0, "", fmt.Errorf("%w: Không xác minh được model Veo", tenantcli.ErrTerminalUpstreamFailure)
		}
	} else {
		auth, _ = manager.GetByID(job.UpstreamAuthID)
		var ok bool
		target, ok = veoCredentialTarget(auth)
		if !ok {
			return nil, 0, job.UpstreamJobID, errors.New("Tài khoản Vertex AI gốc của tác vụ Veo không còn khả dụng")
		}
	}
	client := veoClient{
		http: helps.NewProxyAwareHTTPClient(ctx, s.getConfig(), auth, 90*time.Second),
		prepare: func(req *http.Request) error {
			return manager.PrepareHttpRequest(req.Context(), auth, req)
		},
	}
	return client.execute(ctx, store, job, target, auth.ID)
}

func (v veoClient) execute(ctx context.Context, store *tenantcli.Store, job tenantcli.Job, target veoTarget, authID string) (json.RawMessage, int64, string, error) {
	id := job.UpstreamJobID
	var result veoOperation
	if id == "" {
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(job.Input, &payload); err != nil {
			return nil, 0, "", fmt.Errorf("%w: Dữ liệu tác vụ Veo không hợp lệ", tenantcli.ErrTerminalUpstreamFailure)
		}
		input, err := parseVeoInput(payload)
		if err != nil {
			return nil, 0, "", fmt.Errorf("%w: %v", tenantcli.ErrTerminalUpstreamFailure, err)
		}
		body, err := buildVeoRequest(store, job, input)
		if err != nil {
			return nil, 0, "", err
		}
		result, err = v.operation(ctx, target, "predictLongRunning", body)
		if err != nil {
			return nil, 0, "", err
		}
		if _, ok := target.operationModel(result.Name); !ok {
			return nil, 0, "", errors.New("Google Veo không trả về mã tác vụ hợp lệ")
		}
		id = result.Name
		if err := store.SaveVideoReceipt(job.ID, id, authID); err != nil {
			return nil, 0, id, err
		}
	} else {
		var ok bool
		target.model, ok = target.operationModel(id)
		if !ok {
			return nil, 0, id, errors.New("Mã tác vụ Veo không khớp dự án hoặc vùng đã lưu")
		}
	}
	poll, err := json.Marshal(map[string]string{"operationName": id})
	if err != nil {
		return nil, 0, id, err
	}
	for {
		if result.Error != nil {
			return nil, 0, id, fmt.Errorf("%w: Google Veo báo tác vụ thất bại (mã %d)", tenantcli.ErrTerminalUpstreamFailure, result.Error.Code)
		}
		if result.Done {
			output := result.Response
			if len(output.Videos) == 0 {
				if output.Filtered > 0 {
					return nil, 0, id, fmt.Errorf("%w: Google Veo lọc kết quả", tenantcli.ErrTerminalUpstreamFailure)
				}
				return nil, 0, id, errors.New("Tác vụ Veo đã xong nhưng thiếu video đầu ra")
			}
			video := output.Videos[0].Bytes
			if len(video) < 12 || string(video[4:8]) != "ftyp" || int64(len(video)) > tenantcli.MaxMediaFileSize {
				return nil, 0, id, errors.New("Kết quả Veo không phải MP4 hợp lệ hoặc vượt giới hạn dung lượng")
			}
			media, err := store.PutMedia(job.UserID, job.KeyID, job.ID, bytes.NewReader(video), tenantcli.MaxMediaFileSize)
			if err != nil {
				return nil, 0, id, err
			}
			raw, err := json.Marshal(map[string]string{
				"status": "completed", "media_id": media.ID, "url": "/v1/tenant/media/" + media.ID,
			})
			return raw, 1, id, err
		}
		operation, err := v.operation(ctx, target, "fetchPredictOperation", poll)
		if err != nil {
			return nil, 0, id, err
		}
		if operation.Name != "" && operation.Name != id {
			return nil, 0, id, errors.New("Google Veo trả về tác vụ không khớp")
		}
		result = operation
		if !result.Done && result.Error == nil {
			select {
			case <-ctx.Done():
				return nil, 0, id, ctx.Err()
			case <-time.After(5 * time.Second):
			}
		}
	}
}
