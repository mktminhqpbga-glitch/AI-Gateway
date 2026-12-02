package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers/openai"
)

func tenantHandlerCall(ctx context.Context, method, path string, body []byte, run func(*gin.Context), params gin.Params, idempotency string) ([]byte, int) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request, _ = http.NewRequestWithContext(ctx, method, path, bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if idempotency != "" {
		c.Request.Header.Set("Idempotency-Key", idempotency)
	}
	c.Params = params
	c.Set("userApiKey", "tenant-native-media")
	c.Set("accessProvider", "tenant-native")
	run(c)
	return append([]byte(nil), rec.Body.Bytes()...), rec.Code
}

func tenantReferenceData(store *tenantcli.Store, job tenantcli.Job, payload map[string]any) error {
	value, ok := payload["references"]
	if !ok {
		return nil
	}
	delete(payload, "references")
	ids, ok := value.([]any)
	if !ok || len(ids) == 0 || len(ids) > 20 {
		return tenantcli.ErrInvalid
	}
	refs := make([]any, 0, len(ids))
	var total int64
	for _, raw := range ids {
		id, ok := raw.(string)
		if !ok {
			return tenantcli.ErrInvalid
		}
		media, file, err := store.GetMedia(job.UserID, job.KeyID, id)
		if err != nil {
			return err
		}
		total += media.Size
		if !strings.HasPrefix(media.MIME, "image/") || total > tenantcli.MaxMediaReferenceBytes {
			file.Close()
			return tenantcli.ErrInvalid
		}
		data, err := io.ReadAll(io.LimitReader(file, media.Size+1))
		file.Close()
		if err != nil || int64(len(data)) != media.Size {
			return tenantcli.ErrInvalid
		}
		refs = append(refs, "data:"+media.MIME+";base64,"+base64.StdEncoding.EncodeToString(data))
	}
	if job.Kind == "video" {
		payload["reference_images"] = refs
	} else if job.Action == "edit" {
		images := make([]any, 0, len(refs))
		for _, ref := range refs {
			images = append(images, map[string]any{"image_url": ref})
		}
		payload["images"] = images
	} else {
		return tenantcli.ErrInvalid
	}
	return nil
}

func tenantSaveImageOutput(store *tenantcli.Store, job tenantcli.Job, raw []byte) ([]byte, int64, error) {
	var response map[string]any
	if json.Unmarshal(raw, &response) != nil {
		return nil, 0, errors.New("invalid image response")
	}
	data, ok := response["data"].([]any)
	if !ok || len(data) == 0 {
		return nil, 0, errors.New("empty image response")
	}
	for _, entry := range data {
		image, ok := entry.(map[string]any)
		if !ok {
			return nil, 0, errors.New("invalid image entry")
		}
		encoded, ok := image["b64_json"].(string)
		if !ok || encoded == "" {
			return nil, 0, errors.New("image bytes are unavailable")
		}
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, 0, err
		}
		item, err := store.PutMedia(job.UserID, job.KeyID, job.ID, bytes.NewReader(decoded), tenantcli.MaxMediaFileSize)
		if err != nil {
			return nil, 0, err
		}
		delete(image, "b64_json")
		image["url"] = "/v1/tenant/media/" + item.ID
		image["media_id"] = item.ID
	}
	out, err := json.Marshal(response)
	return out, int64(len(data)), err
}

type limitedMediaWriter struct {
	header  http.Header
	status  int
	file    *os.File
	written int64
	failed  bool
}

func (w *limitedMediaWriter) Header() http.Header { return w.header }
func (w *limitedMediaWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *limitedMediaWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.written+int64(len(p)) > tenantcli.MaxMediaFileSize {
		w.failed = true
		return 0, tenantcli.ErrStorageCapacity
	}
	n, err := w.file.Write(p)
	w.written += int64(n)
	if err != nil {
		w.failed = true
	}
	return n, err
}

func tenantDownloadVideo(ctx context.Context, handler *openai.OpenAIAPIHandler, store *tenantcli.Store, job tenantcli.Job, upstreamID string) (tenantcli.Media, error) {
	tmp, err := os.CreateTemp("", "ai-gateway-video-*")
	if err != nil {
		return tenantcli.Media{}, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	w := &limitedMediaWriter{header: make(http.Header), file: tmp}
	c, _ := gin.CreateTestContext(w)
	c.Request, _ = http.NewRequestWithContext(ctx, http.MethodGet, "/openai/v1/videos/"+upstreamID+"/content", nil)
	c.Params = gin.Params{{Key: "video_id", Value: upstreamID}}
	c.Set("userApiKey", "tenant-native-media")
	handler.VideosContent(c)
	if _, failed := c.Get("video-download-error"); failed || w.failed {
		return tenantcli.Media{}, errors.New("video download incomplete")
	}
	if w.status < 200 || w.status >= 300 || w.written == 0 {
		return tenantcli.Media{}, fmt.Errorf("video download HTTP %d", w.status)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return tenantcli.Media{}, err
	}
	return store.PutMedia(job.UserID, job.KeyID, job.ID, tmp, tenantcli.MaxMediaFileSize)
}

func executeTenantVideo(ctx context.Context, handler *openai.OpenAIAPIHandler, store *tenantcli.Store, job tenantcli.Job, payload map[string]any) (json.RawMessage, int64, string, error) {
	upstreamID := job.UpstreamJobID
	if upstreamID == "" {
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, "", err
		}
		if len(body) > 30_000_000 {
			return nil, 0, "", tenantcli.ErrInvalid
		}
		raw, status := tenantHandlerCall(store.TraceContext(ctx, job.ID), http.MethodPost, "/openai/v1/videos", body, handler.VideosCreate, nil, job.ID)
		if status < 200 || status >= 300 {
			return nil, 0, "", fmt.Errorf("video create HTTP %d", status)
		}
		var created struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &created) != nil || created.ID == "" {
			return nil, 0, "", errors.New("video receipt missing ID")
		}
		authID, _, ok := handler.VideoAuthBinding(created.ID)
		if !ok {
			return nil, 0, created.ID, errors.New("video selected credential unavailable")
		}
		if err := store.SaveVideoReceipt(job.ID, created.ID, authID); err != nil {
			return nil, 0, created.ID, err
		}
		upstreamID = created.ID
	} else {
		handler.RestoreVideoAuthBinding(upstreamID, job.UpstreamAuthID, job.Snapshot.UpstreamModel)
	}
	for {
		select {
		case <-ctx.Done():
			return nil, 0, upstreamID, ctx.Err()
		default:
		}
		raw, status := tenantHandlerCall(store.TraceContext(ctx, job.ID), http.MethodGet, "/openai/v1/videos/"+upstreamID, nil, handler.VideosRetrieve, gin.Params{{Key: "video_id", Value: upstreamID}}, "")
		if status < 200 || status >= 300 {
			return nil, 0, upstreamID, fmt.Errorf("video poll HTTP %d", status)
		}
		var current struct {
			Status  string `json:"status"`
			Seconds any    `json:"seconds"`
			Error   any    `json:"error"`
		}
		if json.Unmarshal(raw, &current) != nil {
			return nil, 0, upstreamID, errors.New("invalid video status")
		}
		switch current.Status {
		case "completed":
			media, err := tenantDownloadVideo(store.TraceContext(ctx, job.ID), handler, store, job, upstreamID)
			if err != nil {
				return nil, 0, upstreamID, err
			}
			units := int64(1)
			if job.PriceUnit == "video_second" {
				units = 0
				switch v := current.Seconds.(type) {
				case string:
					units, _ = strconv.ParseInt(v, 10, 64)
				case float64:
					units = int64(v)
				}
				if units <= 0 {
					return nil, 0, upstreamID, errors.New("video duration unavailable")
				}
			}
			out, _ := json.Marshal(map[string]any{"id": upstreamID, "status": "completed", "media_id": media.ID, "url": "/v1/tenant/media/" + media.ID, "seconds": current.Seconds})
			return out, units, upstreamID, nil
		case "failed":
			return nil, 0, upstreamID, fmt.Errorf("%w: video failed: %v", tenantcli.ErrTerminalUpstreamFailure, current.Error)
		case "queued", "in_progress", "processing":
		default:
			return nil, 0, upstreamID, errors.New("unknown video status")
		}
		select {
		case <-ctx.Done():
			return nil, 0, upstreamID, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}
