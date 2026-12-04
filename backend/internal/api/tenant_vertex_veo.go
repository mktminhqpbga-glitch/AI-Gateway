package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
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
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

var vertexVeoPathPart = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
var vertexVeoProjectNumber = regexp.MustCompile(`^[0-9]{1,24}$`)
var vertexVeoOperationID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)

func vertexVeoEndpoint(credential *coreauth.Auth, model string) (endpoint, resource string) {
	if credential == nil || credential.Provider != "vertex" || credential.Disabled ||
		credential.Status == coreauth.StatusDisabled || credential.Attributes["api_key"] != "" ||
		!tenantcli.IsVertexVeoModel(model) {
		return "", ""
	}
	if sa, ok := credential.Metadata["service_account"].(map[string]any); !ok || len(sa) == 0 {
		return "", ""
	}
	project, _ := credential.Metadata["project_id"].(string)
	if strings.TrimSpace(project) == "" {
		project, _ = credential.Metadata["project"].(string)
	}
	location, _ := credential.Metadata["location"].(string)
	project, location = strings.TrimSpace(project), strings.TrimSpace(location)
	if location == "" {
		location = "global"
	}
	if !vertexVeoPathPart.MatchString(project) || !vertexVeoPathPart.MatchString(location) {
		return "", ""
	}
	host := "aiplatform.googleapis.com"
	switch location {
	case "global":
	case "us", "eu":
		host = "aiplatform." + location + ".rep.googleapis.com"
	default:
		host = location + "-aiplatform.googleapis.com"
	}
	resource = "projects/" + project + "/locations/" + location + "/publishers/google/models/" + model
	return "https://" + host + "/v1/" + resource, resource
}

func (s *Server) vertexVeoCredential(ctx context.Context, model, pinnedID string) *coreauth.Auth {
	if s.gatewayCore != nil || !tenantcli.IsVertexVeoModel(model) || s.handlers == nil || s.handlers.AuthManager == nil {
		return nil
	}
	manager := s.handlers.AuthManager
	if pinnedID != "" {
		credential, _ := manager.GetByID(pinnedID)
		if endpoint, _ := vertexVeoEndpoint(credential, model); endpoint != "" {
			// In-flight jobs must use the original Vertex service account.
			return credential
		}
		return nil
	}
	var candidates []*coreauth.Auth
	for _, credential := range manager.List() {
		if endpoint, _ := vertexVeoEndpoint(credential, model); endpoint == "" {
			continue
		}
		for _, registered := range registry.GetGlobalRegistry().GetModelsForClient(credential.ID) {
			if registered.ID == model && (registered.MetadataModelID == "" || registered.MetadataModelID == model) {
				candidates = append(candidates, credential)
				break
			}
		}
	}
	selector := &coreauth.FillFirstSelector{}
	selected, _ := selector.Pick(ctx, "vertex", model, coreexecutor.Options{}, candidates)
	return selected
}

type vertexVeoOperation struct {
	Name     string          `json:"name"`
	Done     bool            `json:"done"`
	Error    json.RawMessage `json:"error"`
	Response struct {
		Videos []struct {
			Base64 string `json:"bytesBase64Encoded"`
		} `json:"videos"`
		Filtered int `json:"raiMediaFilteredCount"`
	} `json:"response"`
}

type vertexVeoHTTPError int

func (e vertexVeoHTTPError) Error() string {
	return fmt.Sprintf("Vertex Veo HTTP %d", int(e))
}

type vertexVeoClient struct {
	endpoint string
	resource string
	send     func(*http.Request) (*http.Response, error)
}

func (s *Server) newVertexVeoClient(ctx context.Context, credential *coreauth.Auth, model string) vertexVeoClient {
	endpoint, resource := vertexVeoEndpoint(credential, model)
	httpClient := helps.NewProxyAwareHTTPClient(ctx, s.getConfig(), credential, 90*time.Second)
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return vertexVeoClient{endpoint: endpoint, resource: resource, send: func(request *http.Request) (*http.Response, error) {
		if err := s.handlers.AuthManager.PrepareHttpRequest(request.Context(), credential, request); err != nil {
			return nil, err
		}
		return httpClient.Do(request)
	}}
}

func (client vertexVeoClient) call(ctx context.Context, method string, payload any, maxBytes int64) (vertexVeoOperation, error) {
	var operation vertexVeoOperation
	body, err := json.Marshal(payload)
	if err != nil {
		return operation, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, client.endpoint+":"+method, bytes.NewReader(body))
	if err != nil {
		return operation, err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := client.send(req)
	if err != nil {
		return operation, errors.New("Vertex Veo request did not complete")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return operation, vertexVeoHTTPError(response.StatusCode)
	}
	limited := &io.LimitedReader{R: response.Body, N: maxBytes + 1}
	decoder := json.NewDecoder(limited)
	if err := decoder.Decode(&operation); err != nil {
		return operation, errors.New("invalid Vertex Veo operation response")
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) || limited.N == 0 {
		return operation, errors.New("invalid or oversized Vertex Veo response")
	}
	return operation, nil
}

func (client vertexVeoClient) validOperation(name string) bool {
	// Google can return the numeric project reference even when the request
	// uses the project ID. The poll URL still targets the configured project.
	project, resource, ok := strings.Cut(strings.TrimPrefix(name, "projects/"), "/")
	expectedProject, expectedResource, _ := strings.Cut(strings.TrimPrefix(client.resource, "projects/"), "/")
	id, matches := strings.CutPrefix(resource, expectedResource+"/operations/")
	return strings.HasPrefix(name, "projects/") && ok && matches &&
		(project == expectedProject || vertexVeoProjectNumber.MatchString(project)) && vertexVeoOperationID.MatchString(id)
}

func (client vertexVeoClient) await(ctx context.Context, operation vertexVeoOperation) (string, error) {
	if !client.validOperation(operation.Name) {
		return "", errors.New("Vertex Veo returned an invalid operation name")
	}
	name := operation.Name
	for {
		if operation.Done {
			if len(operation.Error) > 0 && string(operation.Error) != "null" || operation.Response.Filtered > 0 {
				return "", fmt.Errorf("%w: Vertex Veo returned no usable video", tenantcli.ErrTerminalUpstreamFailure)
			}
			if len(operation.Response.Videos) != 1 || operation.Response.Videos[0].Base64 == "" {
				return "", errors.New("Vertex Veo omitted the inline video")
			}
			return operation.Response.Videos[0].Base64, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(5 * time.Second):
		}
		var err error
		operation, err = client.call(ctx, "fetchPredictOperation", map[string]string{"operationName": name},
			int64(base64.StdEncoding.EncodedLen(int(tenantcli.MaxMediaFileSize)))+1_000_000)
		if err != nil {
			return "", err
		}
		if operation.Name != name {
			return "", errors.New("Vertex Veo returned a mismatched operation")
		}
	}
}

func vertexVeoPayload(payload map[string]any) (map[string]any, int64, error) {
	for k := range payload {
		switch k {
		case "model", "stream", "prompt", "seconds", "aspect_ratio", "resolution", "reference_images":
		default:
			return nil, 0, fmt.Errorf("Vertex Veo does not support field %q", k)
		}
	}
	prompt, _ := payload["prompt"].(string)
	if strings.TrimSpace(prompt) == "" {
		return nil, 0, errors.New("Vertex Veo requires a prompt")
	}
	seconds := int64(8)
	if v, exists := payload["seconds"]; exists {
		parsed, err := strconv.ParseInt(fmt.Sprint(v), 10, 64)
		if err != nil || parsed != 4 && parsed != 6 && parsed != 8 {
			return nil, 0, errors.New("Vertex Veo accepts 4, 6 or 8 seconds")
		}
		seconds = parsed
	}
	ratio, resolution := "16:9", "720p"
	if v, exists := payload["aspect_ratio"]; exists {
		ratio, _ = v.(string)
	}
	if v, exists := payload["resolution"]; exists {
		resolution, _ = v.(string)
	}
	if (ratio != "16:9" && ratio != "9:16") || (resolution != "720p" && resolution != "1080p") || resolution == "1080p" && seconds != 8 {
		return nil, 0, errors.New("Vertex Veo requires 16:9 or 9:16 and 720p or 1080p; 1080p requires 8 seconds")
	}
	instance := map[string]any{"prompt": prompt}
	if raw, exists := payload["reference_images"]; exists {
		refs, ok := raw.([]any)
		if !ok || len(refs) != 1 {
			return nil, 0, errors.New("Vertex Veo accepts one input image")
		}
		ref, _ := refs[0].(string)
		media, data, hasData := strings.Cut(ref, ";base64,")
		mime, hasMIME := strings.CutPrefix(media, "data:")
		if !hasData || !hasMIME || data == "" || (mime != "image/png" && mime != "image/jpeg") {
			return nil, 0, errors.New("Vertex Veo accepts a PNG or JPEG input image")
		}
		instance["image"] = map[string]string{"mimeType": mime, "bytesBase64Encoded": data}
	}
	return map[string]any{
		"instances": []any{instance},
		"parameters": map[string]any{"sampleCount": 1, "durationSeconds": seconds,
			"aspectRatio": ratio, "resolution": resolution, "generateAudio": true},
	}, seconds, nil
}

func (s *Server) executeTenantVertexVeo(ctx context.Context, store *tenantcli.Store, job tenantcli.Job, payload map[string]any) (json.RawMessage, int64, string, error) {
	operation := vertexVeoOperation{Name: job.UpstreamJobID}
	body, seconds, err := vertexVeoPayload(payload)
	if err != nil {
		return nil, 0, operation.Name, fmt.Errorf("%w: %v", tenantcli.ErrTerminalUpstreamFailure, err)
	}
	units := int64(1)
	if job.PriceUnit == "video_second" {
		units = seconds
		if units > job.MaxUnits {
			return nil, 0, operation.Name, fmt.Errorf("%w: video exceeds the configured duration limit", tenantcli.ErrTerminalUpstreamFailure)
		}
	}
	credential := s.vertexVeoCredential(ctx, job.Snapshot.UpstreamModel, job.UpstreamAuthID)
	if credential == nil {
		err := errors.New("no eligible Vertex AI service account for Veo")
		if operation.Name == "" {
			err = fmt.Errorf("%w: %v", tenantcli.ErrTerminalUpstreamFailure, err)
		}
		return nil, 0, operation.Name, err
	}
	client := s.newVertexVeoClient(ctx, credential, job.Snapshot.UpstreamModel)
	if operation.Name == "" {
		operation, err = client.call(ctx, "predictLongRunning", body, 1_000_000)
		if err != nil {
			var status vertexVeoHTTPError
			if errors.As(err, &status) {
				switch int(status) {
				case 400, 401, 403, 404, 429:
					err = fmt.Errorf("%w: %v", tenantcli.ErrTerminalUpstreamFailure, err)
				}
			}
			return nil, 0, "", err
		}
		if !client.validOperation(operation.Name) {
			return nil, 0, "", errors.New("Vertex Veo did not return a usable operation ID")
		}
		if err := store.SaveVideoReceipt(job.ID, operation.Name, credential.ID); err != nil {
			return nil, 0, operation.Name, err
		}
	}
	encoded, err := client.await(ctx, operation)
	if err != nil {
		return nil, 0, operation.Name, err
	}
	if len(encoded) > base64.StdEncoding.EncodedLen(int(tenantcli.MaxMediaFileSize)) {
		return nil, 0, operation.Name, tenantcli.ErrStorageCapacity
	}
	video := bufio.NewReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)))
	header, err := video.Peek(12)
	if err != nil || string(header[4:8]) != "ftyp" {
		return nil, 0, operation.Name, errors.New("Vertex Veo returned an invalid MP4")
	}
	media, err := store.PutMedia(job.UserID, job.KeyID, job.ID, video, tenantcli.MaxMediaFileSize)
	if err != nil {
		return nil, 0, operation.Name, err
	}
	out, err := json.Marshal(map[string]any{"id": operation.Name, "status": "completed", "seconds": seconds,
		"media_id": media.ID, "url": "/v1/tenant/media/" + media.ID})
	return out, units, operation.Name, err
}
