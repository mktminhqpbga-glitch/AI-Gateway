package api

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
)

const museVideoModel = "muse-web-video"
const museVideoProvider = "muse-web"
const museVideoLocalURL = "http://127.0.0.1:8765"

var museVideoJobID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var museVideoLocalToken = regexp.MustCompile(`^[a-f0-9]{64}$`)

var museThreadID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$")

type museVideoPlugin struct {
	url   string
	token string
	http  *http.Client
}

func (s *Server) configuredMuseVideoPlugin() *museVideoPlugin {
	address := strings.TrimSpace(os.Getenv("MUSE_VIDEO_PLUGIN_URL"))
	token := os.Getenv("MUSE_VIDEO_PLUGIN_TOKEN")
	if address == "" && token == "" && s.configFilePath != "" {
		state := s.museWorkerStateDir()
		path := filepath.Join(state, "plugin.token")
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 65 {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		token = strings.TrimSpace(string(raw))
		if !museVideoLocalToken.MatchString(token) {
			return nil
		}
		address = museVideoLocalURL
		if port := museWorkerPort(state); port != "" {
			address = "http://127.0.0.1:" + port
		}
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || len(token) < 24 {
		return nil
	}
	return &museVideoPlugin{
		url: "http://" + u.Host, token: token,
		http: &http.Client{
			Transport: &http.Transport{},
			Timeout:   60 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (p *museVideoPlugin) request(ctx context.Context, method, path string, data []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, p.url+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := p.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Muse Video plugin request failed: %w", err)
	}
	return response, nil
}

type museVideoReceipt struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type museWorkerHTTPError int

func (code museWorkerHTTPError) Error() string {
	return fmt.Sprintf("Muse Video plugin HTTP %d", int(code))
}

func (p *museVideoPlugin) job(ctx context.Context, method, id, suffix string, data []byte) (museVideoReceipt, error) {
	var result museVideoReceipt
	response, err := p.request(ctx, method, "/jobs/"+id+suffix, data)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusAccepted {
		return result, museWorkerHTTPError(response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 65_537))
	if err != nil || len(raw) > 65_536 || json.Unmarshal(raw, &result) != nil || result.ID != id {
		return museVideoReceipt{}, errors.New("invalid Muse Video plugin receipt")
	}
	return result, nil
}

func museThreadFromURL(value string) string {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || u.Scheme != "https" || (u.Host != "muse.ai" && u.Host != "www.muse.ai") ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" {
		return ""
	}
	id, ok := strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), "/thread/")
	if !ok || !museThreadID.MatchString(id) || strings.EqualFold(id, "new") {
		return ""
	}
	return id
}

func resolveMuseConversation(mode, keyID string) (string, error) {
	if mode == "new" {
		return "", nil
	}
	if mode != "existing" {
		return "", fmt.Errorf("%w: muse_conversation phải là new hoặc existing", tenantcli.ErrInvalid)
	}
	var threads map[string]string
	if json.Unmarshal([]byte(os.Getenv("MUSE_VIDEO_PLUGIN_THREADS")), &threads) == nil {
		if id := museThreadFromURL(threads[keyID]); id != "" {
			for otherKey, link := range threads {
				if otherKey != keyID && museThreadFromURL(link) == id {
					return "", fmt.Errorf("%w: Cuộc trò chuyện Muse chỉ được gán cho một khóa khách hàng", tenantcli.ErrForbidden)
				}
			}
			return id, nil
		}
	}
	return "", fmt.Errorf("%w: Chưa gán cuộc trò chuyện Muse hợp lệ cho khóa khách hàng này", tenantcli.ErrForbidden)
}

func validateMuseConversation(model tenantcli.Model, keyID string, payload map[string]json.RawMessage) error {
	raw, ok := payload["muse_conversation"]
	if !ok {
		return nil
	}
	if model.Kind != "video" || model.Provider != museVideoProvider || model.UpstreamModel != museVideoModel {
		return fmt.Errorf("%w: muse_conversation chỉ áp dụng với Muse Video", tenantcli.ErrInvalid)
	}
	var mode string
	if err := json.Unmarshal(raw, &mode); err != nil {
		return tenantcli.ErrInvalid
	}
	_, err := resolveMuseConversation(mode, keyID)
	return err
}

func museVideoPrompt(payload map[string]any) (string, error) {
	prompt, _ := payload["prompt"].(string)
	if strings.TrimSpace(prompt) == "" || len(prompt) > 16_000 {
		return "", errors.New("Muse Video requires a text prompt of up to 16,000 bytes")
	}
	options := []string{}
	for _, name := range []string{"seconds", "aspect_ratio", "resolution"} {
		value, ok := payload[name]
		if !ok {
			continue
		}
		text := fmt.Sprint(value)
		switch name {
		case "seconds":
			seconds, err := strconv.Atoi(text)
			if err != nil || seconds < 1 || seconds > 15 {
				return "", errors.New("invalid Muse Video duration")
			}
		case "aspect_ratio":
			if text != "16:9" && text != "9:16" && text != "1:1" {
				return "", errors.New("invalid Muse Video aspect ratio")
			}
		case "resolution":
			if text != "480p" && text != "720p" && text != "1080p" {
				return "", errors.New("invalid Muse Video resolution")
			}
		}
		options = append(options, name+"="+text)
	}
	for key := range payload {
		switch key {
		case "model", "stream", "prompt", "seconds", "aspect_ratio", "resolution", "reference_images", "muse_conversation":
		default:
			return "", errors.New("Muse Video supports a text prompt and uploaded image references")
		}
	}
	if len(options) != 0 {
		prompt = "Requested video settings: " + strings.Join(options, ", ") + ".\n\n" + prompt
	}
	reuse := payload["muse_conversation"] == "existing"
	if refs, _ := payload["reference_images"].([]any); len(refs) != 0 {
		var labels []string
		for i := range refs {
			labels = append(labels, fmt.Sprintf("[image%d] is attachment %d.", i+1, i+1))
		}
		opening := "Use the first attached image as the opening frame unless the description specifies another. Use the remaining images as references."
		imageScope := "Use only the images attached to this request. "
		if reuse {
			imageScope = "Use assets from earlier in this conversation only if the description asks for them. "
		}
		return "Create a video from the attached images and the description below. " + imageScope +
			strings.Join(labels, " ") + " " + opening + "\n\n" + prompt, nil
	}
	if reuse {
		return "Create a new video from the description below. Use earlier context from this conversation when relevant. Return the generated video.\n\n" + prompt, nil
	}
	return "Create a new video from the following text description. Return the generated video.\n\n" + prompt, nil
}

func executeTenantMuseVideo(ctx context.Context, p *museVideoPlugin, store *tenantcli.Store, job tenantcli.Job, payload map[string]any) (json.RawMessage, int64, string, error) {
	if p == nil || job.PriceUnit != "request" {
		err := errors.New("Muse Video plugin is unavailable or the route is not priced per request")
		if job.UpstreamJobID == "" {
			err = fmt.Errorf("%w: %v", tenantcli.ErrTerminalUpstreamFailure, err)
		}
		return nil, 0, job.UpstreamJobID, err
	}
	defer p.http.CloseIdleConnections()
	if !museVideoJobID.MatchString(job.ID) {
		return nil, 0, job.UpstreamJobID, tenantcli.ErrInvalid
	}

	id := job.UpstreamJobID
	var result museVideoReceipt
	var err error
	if id == "" {
		mode := "new"
		if value, present := payload["muse_conversation"]; present {
			mode, _ = value.(string)
		}
		thread, threadErr := resolveMuseConversation(mode, job.KeyID)
		if threadErr != nil {
			return nil, 0, "", fmt.Errorf("%w: %v", tenantcli.ErrTerminalUpstreamFailure, threadErr)
		}
		refs, _ := payload["references"].([]any)
		if payload["references"] == nil || refs != nil && len(refs) == 0 {
			delete(payload, "references")
		}
		if err := tenantReferenceData(store, job, payload); err != nil {
			return nil, 0, "", fmt.Errorf("%w: Muse could not read the uploaded reference images", tenantcli.ErrTerminalUpstreamFailure)
		}
		prompt, promptErr := museVideoPrompt(payload)
		if promptErr != nil {
			return nil, 0, "", fmt.Errorf("%w: %v", tenantcli.ErrTerminalUpstreamFailure, promptErr)
		}
		request := map[string]any{"prompt": prompt, "references": payload["reference_images"]}
		path := ""
		if thread != "" {
			request["thread_id"] = thread
			// Older workers reject this path instead of silently starting a new conversation.
			path = "/thread"
		}
		body, marshalErr := json.Marshal(request)
		if marshalErr != nil {
			return nil, 0, "", fmt.Errorf("%w: invalid Muse request", tenantcli.ErrTerminalUpstreamFailure)
		}
		result, err = p.job(ctx, http.MethodPost, job.ID, path, body)
		if err != nil {
			var status museWorkerHTTPError
			if errors.As(err, &status) && int(status) >= 400 && int(status) < 500 && int(status) != http.StatusRequestTimeout {
				return nil, 0, "", fmt.Errorf("%w: %v", tenantcli.ErrTerminalUpstreamFailure, err)
			}
			// The POST may already have reached the worker. Recover its receipt
			// with GET; don't submit a second request.
			result, err = p.job(ctx, http.MethodGet, job.ID, "", nil)
			if err != nil {
				return nil, 0, "", err
			}
		}
		id = result.ID
		if err := store.SaveVideoReceipt(job.ID, id, p.url); err != nil {
			return nil, 0, id, err
		}
	} else {
		if id != job.ID || job.UpstreamAuthID != p.url {
			return nil, 0, id, errors.New("the original Muse Video plugin is unavailable")
		}
		result, err = p.job(ctx, http.MethodGet, id, "", nil)
		if err != nil {
			return nil, 0, id, err
		}
	}

	for {
		switch result.Status {
		case "completed":
			media, downloadErr := p.download(ctx, store, job, id)
			if downloadErr != nil {
				return nil, 0, id, downloadErr
			}
			out, marshalErr := json.Marshal(map[string]string{"id": id, "status": "completed", "media_id": media.ID,
				"url": "/v1/tenant/media/" + media.ID})
			return out, 1, id, marshalErr
		case "failed":
			return nil, 0, id, fmt.Errorf("%w: Muse composer could not submit the video request", tenantcli.ErrTerminalUpstreamFailure)
		case "needs_login":
			return nil, 0, id, fmt.Errorf("%w: sign in to Muse again in the management panel", tenantcli.ErrTerminalUpstreamFailure)
		case "proxy_failed":
			return nil, 0, id, fmt.Errorf("%w: Muse could not connect through the configured browser proxy", tenantcli.ErrTerminalUpstreamFailure)
		case "session_unverified":
			return nil, 0, id, fmt.Errorf("%w: Muse could not verify the browser session or workspace", tenantcli.ErrTerminalUpstreamFailure)
		case "queued", "preparing", "submitting":
		default:
			return nil, 0, id, errors.New("Muse Video result is unknown; check the browser session before retrying")
		}
		select {
		case <-ctx.Done():
			return nil, 0, id, ctx.Err()
		case <-time.After(2 * time.Second):
		}
		result, err = p.job(ctx, http.MethodGet, id, "", nil)
		if err != nil {
			return nil, 0, id, err
		}
	}
}

func (p *museVideoPlugin) download(ctx context.Context, store *tenantcli.Store, job tenantcli.Job, id string) (tenantcli.Media, error) {
	response, err := p.request(ctx, http.MethodGet, "/jobs/"+id+"/video", nil)
	if err != nil {
		return tenantcli.Media{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.ContentLength > tenantcli.MaxMediaFileSize {
		return tenantcli.Media{}, errors.New("Muse Video download unavailable or oversized")
	}
	video := bufio.NewReader(response.Body)
	header, err := video.Peek(12)
	if err != nil || string(header[4:8]) != "ftyp" {
		return tenantcli.Media{}, errors.New("Muse Video plugin did not return an MP4")
	}
	return store.PutMedia(job.UserID, job.KeyID, job.ID, video, tenantcli.MaxMediaFileSize)
}

// museVideoLogin only opens a window on the machine running the local worker.
func (s *Server) museVideoLogin(c *gin.Context) {
	if !requestIsLoopback(c.Request) {
		c.JSON(http.StatusForbidden, gin.H{"state": "local_only"})
		return
	}
	c.Header("Cache-Control", "no-store")
	wantsLogin := c.Request.Method == http.MethodPost
	starting, failed := s.museWorker.progress(wantsLogin)
	if starting {
		c.JSON(http.StatusAccepted, museLoginStatus{State: "worker_starting"})
		return
	}
	plugin := s.configuredMuseVideoPlugin()
	if status, code, ok := requestMuseLogin(c.Request.Context(), plugin, c.Request.Method); ok {
		c.JSON(code, status)
		return
	}
	launcher := s.museWorkerLauncher()
	canStartWorker := launcher != "" && museWorkerHasDesktop()
	if wantsLogin && canStartWorker {
		s.startMuseWorker(launcher, true)
		c.JSON(http.StatusAccepted, museLoginStatus{State: "worker_starting"})
		return
	}
	state := "unconfigured"
	if plugin != nil {
		state = "unavailable"
	}
	if failed {
		state = "worker_start_failed"
	}
	if wantsLogin {
		c.JSON(http.StatusServiceUnavailable, museLoginStatus{State: state})
		return
	}
	c.JSON(http.StatusOK, museLoginStatus{State: state, CanStartWorker: canStartWorker, SetupConfigPath: s.configFilePath})
}

type museLoginStatus struct {
	State            string `json:"state"`
	DesktopAvailable *bool  `json:"desktop_available,omitempty"`
	CanStartWorker   bool   `json:"can_start_worker,omitempty"`
	SetupConfigPath  string `json:"setup_config_path,omitempty"`
}

func requestMuseLogin(ctx context.Context, plugin *museVideoPlugin, method string) (museLoginStatus, int, bool) {
	if plugin == nil {
		return museLoginStatus{}, 0, false
	}
	defer plugin.http.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	response, err := plugin.request(ctx, method, "/login", nil)
	if err == nil {
		defer response.Body.Close()
		if response.StatusCode == http.StatusOK || response.StatusCode == http.StatusAccepted || response.StatusCode == http.StatusConflict {
			var status museLoginStatus
			if json.NewDecoder(io.LimitReader(response.Body, 2048)).Decode(&status) == nil {
				switch status.State {
				case "idle", "queued", "opening", "open", "closed", "failed", "verifying", "ready", "needs_login", "proxy_failed", "session_unverified", "desktop_required":
					return museLoginStatus{State: status.State, DesktopAvailable: status.DesktopAvailable}, response.StatusCode, true
				}
			}
		}
	}
	return museLoginStatus{}, 0, false
}
