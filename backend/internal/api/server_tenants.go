package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/musedirect"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers/openai"
	log "github.com/sirupsen/logrus"
)

// setupTenantClientRoutes installs the tenant system inside the SAME CLIProxyAPI process.
// No sidecar, new browser, extra TCP port or legacy API key migration is required.
func (s *Server) setupTenantClientRoutes() error {
	if s == nil || s.engine == nil {
		return nil
	}
	dbPath := filepath.Join(filepath.Dir(s.configFilePath), "tenant-platform", "tenants.db")
	store, err := tenantcli.Open(dbPath)
	if err != nil {
		log.WithError(err).Error("tenant platform unavailable; keeping legacy routes unchanged")
		return err
	}
	if s.gatewayCore != nil {
		models, err := store.Models()
		if err != nil {
			_ = store.Close()
			return err
		}
		for _, model := range models {
			if model.Enabled && model.Kind == "video" && model.Provider != tenantcli.MuseProvider && (model.Provider != museVideoProvider || model.UpstreamModel != museVideoModel) {
				_ = store.Close()
				return fmt.Errorf("tenant video route %q needs the integrated deployment", model.ID)
			}
		}
	}
	file := os.Getenv("MUSE_HTTP_ACCOUNTS_FILE")
	if file == "" {
		file = filepath.Join(filepath.Dir(dbPath), "muse-accounts.json")
	}
	direct, loadErr := musedirect.Load(file, store)
	s.museDirect = direct
	if loadErr != nil {
		log.WithError(loadErr).Warn("Muse HTTP tắt, giữ các provider đang có")
	}
	store.ValidateJobInput = func(model tenantcli.Model, keyID string, payload map[string]json.RawMessage) error {
		if err := validateMuseConversation(model, keyID, payload); err != nil {
			return err
		}
		if isTenantVeoModel(model) {
			_, err := parseVeoInput(payload)
			return err
		}
		if isTenantGeminiVoice(model) {
			_, err := parseGeminiVoiceInput(payload)
			return err
		}
		return nil
	}
	handler := openai.NewOpenAIAPIHandler(s.handlers)
	executor := func(ctx context.Context, job tenantcli.Job) (json.RawMessage, int64, string, error) {
		if job.Snapshot.Provider == tenantcli.MuseProvider {
			return direct.Execute(ctx, store, job)
		}
		if isTenantGeminiVoice(job.Snapshot) {
			return s.executeTenantGeminiVoice(ctx, store, job)
		}
		var payload map[string]any
		if err := json.Unmarshal(job.Input, &payload); err != nil {
			return nil, 0, "", err
		}
		payload["model"] = job.Snapshot.UpstreamModel
		payload["stream"] = false
		if job.Kind == "video" && job.Snapshot.Provider == museVideoProvider && job.Snapshot.UpstreamModel == museVideoModel {
			return executeTenantMuseVideo(ctx, s.museWorkerForJob(ctx), store, job, payload)
		}
		if job.Kind == "video" {
			if s.gatewayCore != nil {
				// A native upstream receipt cannot safely restore its selected credential
				// over the public HTTP API. Preserve the job for manual reconciliation.
				return nil, 0, job.UpstreamJobID, fmt.Errorf("native video receipt is unavailable in Gateway mode")
			}
			if isTenantVeoModel(job.Snapshot) {
				if !s.useLegacyVeoAdapter(ctx, job) {
					return s.executeTenantVeo(ctx, store, job)
				}
				if job.UpstreamJobID != "" {
					// Polling an existing operation does not need the original upload.
					delete(payload, "references")
				} else if err := tenantReferenceData(store, job, payload); err != nil {
					return nil, 0, "", err
				}
				return s.executeTenantVertexVeo(ctx, store, job, payload)
			}
		}
		if err := tenantReferenceData(store, job, payload); err != nil {
			return nil, 0, "", err
		}
		if job.Kind == "video" {
			return executeTenantVideo(ctx, handler, store, job, payload)
		}
		var path string
		if job.Kind == "text" {
			path = "/v1/chat/completions"
			if _, ok := payload["messages"]; !ok {
				payload["messages"] = []any{map[string]any{"role": "user", "content": payload["prompt"]}}
			}
		} else if job.Kind == "image" {
			path = "/v1/images/generations"
			if job.Action == "edit" {
				path = "/v1/images/edits"
			}
			payload["response_format"] = "b64_json"
		} else if job.Kind == "voice" && tenantVoiceRouteAvailable(job.Snapshot.Provider, job.Snapshot.UpstreamModel) {
			path = "/v1/audio/speech"
			if _, ok := payload["input"]; !ok {
				if text, found := payload["text"]; found {
					payload["input"] = text
				} else {
					payload["input"] = payload["prompt"]
				}
			}
			delete(payload, "prompt")
			delete(payload, "task")
			if _, found := payload["response_format"]; !found {
				payload["response_format"] = "mp3"
			}
		} else {
			return nil, 0, "", fmt.Errorf("unsupported tenant model kind")
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, "", err
		}
		maxBody := 1024 * 1024
		if job.Kind == "text" && job.Action == "generate" {
			// Store.Submit validates and bounds chat attachments before queueing.
			maxBody = tenantcli.MaxTenantVideoChatJSONBytes + 64*1024
		} else if job.Action == "edit" {
			maxBody = 30 * 1024 * 1024
		}
		// Large chat inputs have already been bounded and validated by Store.Submit.
		if len(body) > maxBody && job.InputBlobBytes == 0 {
			return nil, 0, "", fmt.Errorf("request too large")
		}
		var raw []byte
		var status int
		traceCtx := store.TraceContext(ctx, job.ID)
		if s.gatewayCore != nil {
			raw, status, err = s.gatewayCore.execute(traceCtx, http.MethodPost, path, body)
			if err != nil {
				return nil, 0, "", err
			}
		} else {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			req, err := http.NewRequestWithContext(traceCtx, http.MethodPost, path, bytes.NewReader(body))
			if err != nil {
				return nil, 0, "", err
			}
			req.Header.Set("Content-Type", "application/json")
			c.Request = req
			c.Set("userApiKey", "tenant:"+job.KeyID)
			c.Set("accessProvider", "tenant-native")
			if job.Kind == "text" {
				handler.ChatCompletions(c)
			} else if job.Kind == "voice" {
				handler.AudioSpeech(c)
			} else if job.Action == "edit" {
				handler.ImagesEdits(c)
			} else {
				handler.ImagesGenerations(c)
			}
			if rec.Body.Len() > gatewayResponseLimit {
				return nil, 0, "", fmt.Errorf("upstream response too large")
			}
			raw, status = rec.Body.Bytes(), rec.Code
		}
		if status < 200 || status >= 300 {
			if job.Kind == "text" && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
				return nil, 0, "", fmt.Errorf("nhà cung cấp từ chối xác thực (HTTP %d): %w", status, tenantcli.ErrTerminalUpstreamFailure)
			}
			return nil, 0, "", fmt.Errorf("upstream HTTP %d", status)
		}
		if job.Kind == "voice" {
			return saveTenantVoiceOutput(store, job, raw)
		}
		var response map[string]json.RawMessage
		if err := json.Unmarshal(raw, &response); err != nil {
			return nil, 0, "", err
		}
		var usage int64
		if job.Kind == "text" {
			var u struct {
				TotalTokens int64 `json:"total_tokens"`
			}
			_ = json.Unmarshal(response["usage"], &u)
			if job.PriceUnit == "request" {
				usage = 1
			} else {
				usage = u.TotalTokens
			}
		} else {
			stored, imageCount, err := tenantSaveImageOutput(store, job, raw)
			if err != nil {
				return nil, 0, "", err
			}
			raw = stored
			if job.PriceUnit == "request" {
				usage = 1
			} else {
				usage = imageCount
			}
		}
		return raw, usage, "", nil
	}
	a := tenantcli.NewAPI(store, executor)
	a.VoiceAvailable = func() bool {
		catalog, err := s.tenantCoreCatalog(context.Background())
		if err != nil {
			return false
		}
		for _, entry := range catalog {
			if s.tenantCatalogVoiceAvailable(entry) {
				return true
			}
		}
		return false
	}
	a.MediaEnabled = func(m tenantcli.Model, action string) bool {
		if m.Provider == tenantcli.MuseProvider {
			return len(store.MuseSnapshot()) > 0 && tenantcli.MuseKind(m.UpstreamModel) == m.Kind && (action == "generate" || m.Kind == "image" && action == "edit")
		}
		if m.Kind == "voice" {
			return action == "generate" && m.PricingUnit == "request" && s.tenantVoiceModelReady(m.Provider, m.UpstreamModel)
		}
		if m.Kind == "video" {
			return action == "generate" && s.tenantVideoAvailable(context.Background(), m)
		}
		return m.Kind == "image" && action == "edit" && tenantImageEndpointSupportsModel(m.UpstreamModel)
	}
	s.tenantAPI = a
	clients := s.engine.Group("/v1/tenant")
	a.ClientRoutes(clients)
	s.engine.GET("/management/tenants", func(c *gin.Context) {
		c.Redirect(http.StatusTemporaryRedirect, "/management/tenants/")
	})
	s.engine.GET("/management/tenants/*filepath", func(c *gin.Context) {
		cfg := s.getConfig()
		if cfg == nil || cfg.Home.Enabled || cfg.RemoteManagement.DisableControlPanel {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		a.ServeUI(c)
	})
	a.Start()
	return nil
}

// tenantVoiceRouteAvailable identifies the legacy xAI speech routes.
func tenantVoiceRouteAvailable(provider, model string) bool {
	if provider != "xai" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "grok-tts", "grok-voice-tts-1.0":
		return true
	default:
		return false
	}
}

func (s *Server) tenantVoiceModelReady(provider, model string) bool {
	catalog, err := s.tenantCoreCatalog(context.Background())
	if err != nil {
		return false
	}
	for _, entry := range catalog {
		id, _ := entry["id"].(string)
		owner, _ := entry["owned_by"].(string)
		if id == model && owner == provider {
			return s.tenantCatalogVoiceAvailable(entry)
		}
	}
	return false
}

// addTenantAdminRoutes uses the same Management API authentication middleware.
// Routes are attached only after management availability and secret configuration.
func (s *Server) addTenantAdminRoutes(mgmt *gin.RouterGroup) {
	if s == nil || s.tenantAPI == nil {
		return
	}
	group := mgmt.Group("/tenants")
	s.tenantAPI.AdminRoutes(group)
	s.tenantAPI.WorkspaceRoutes(group.Group("/workspace"), s.workspaceModels)
	if mgmt.BasePath() == "/v8/management" {
		group.POST("/muse-http/accounts/import/:key", s.importMuseAccounts)
		group.PUT("/muse-http/accounts/:id", func(c *gin.Context) {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
			var req struct {
				Paused *bool `json:"paused"`
				Limit  *int  `json:"limit"`
			}
			if c.ShouldBindJSON(&req) != nil || req.Paused == nil || req.Limit == nil {
				c.AbortWithStatus(400)
				return
			}
			if e := s.tenantAPI.Store.SetMusePolicy(c.Param("id"), tenantcli.MusePolicy{Paused: *req.Paused, Limit: *req.Limit}); e != nil {
				c.AbortWithStatus(400)
				return
			}
			c.JSON(200, gin.H{"ok": true})
		})
	}
	group.GET("/muse-http/accounts", func(c *gin.Context) {
		rows, err := s.tenantAPI.Store.MuseReport()
		if err != nil {
			c.AbortWithStatus(500)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"data": rows})
	})
	group.GET("/jobs/:job/media/:media", func(c *gin.Context) {
		job, err := s.tenantAPI.Store.GetJob("", c.Param("job"))
		if err != nil {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		item, file, err := s.tenantAPI.Store.GetMedia(job.UserID, job.KeyID, c.Param("media"))
		if err != nil || item.JobID != job.ID {
			if file != nil {
				file.Close()
			}
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		defer file.Close()
		c.Header("Cache-Control", "private, no-store")
		c.Header("Content-Type", item.MIME)
		c.Header("Content-Disposition", "attachment")
		c.Header("Content-Length", fmt.Sprint(item.Size))
		c.Status(http.StatusOK)
		_, _ = io.Copy(c.Writer, file)
	})
	group.POST("/accounts", func(c *gin.Context) {
		var request tenantcli.AccountCreateRequest
		if err := c.ShouldBindJSON(&request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Dữ liệu tạo tài khoản không hợp lệ"})
			return
		}
		catalog, err := s.tenantCoreCatalog(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Chưa thể xác minh model từ CLI"})
			return
		}
		providers := make(map[string]string, len(catalog))
		voiceModels := make(map[string]bool)
		for _, entry := range catalog {
			modelID, _ := entry["id"].(string)
			provider, _ := entry["owned_by"].(string)
			if modelID != "" {
				providers[modelID] = provider
				voiceModels[modelID] = s.tenantCatalogVoiceAvailable(entry)
			}
		}
		for i := range request.Models {
			if kind := tenantcli.MuseKind(request.Models[i].UpstreamModel); kind != "" {
				if request.Models[i].Kind != kind || s.museDirect == nil {
					c.JSON(400, gin.H{"error": "Kiểm tra loại model và cấu hình Muse HTTP"})
					return
				}
				request.Models[i].Provider = tenantcli.MuseProvider
				continue
			}
			if request.Models[i].UpstreamModel == museVideoModel {
				if request.Models[i].Kind != "video" || s.tenantMuseVideoPlugin() == nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "Model Muse Web cần plugin Muse Video đã cấu hình."})
					return
				}
				request.Models[i].Provider = museVideoProvider
				continue
			}
			provider, ok := providers[request.Models[i].UpstreamModel]
			if !ok {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Model không có trong danh mục CLI hiện tại: " + request.Models[i].UpstreamModel})
				return
			}
			// The /v1/models catalog includes text, image and video IDs together.
			// Presence in the catalog alone does not prove that ImagesGenerations
			// accepts a model. Prevent creating enabled, chargeable image routes
			// that are guaranteed to fail local handler validation.
			if request.Models[i].Kind == "image" && !tenantImageEndpointSupportsModel(request.Models[i].UpstreamModel) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Model này không hỗ trợ endpoint tạo ảnh hiện tại; hãy chọn model ảnh đã xác minh."})
				return
			}
			if request.Models[i].Kind == "voice" && !voiceModels[request.Models[i].UpstreamModel] {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Model Voice này chưa có adapter tạo giọng nói TTS được xác minh cho API khách hàng."})
				return
			}
			if request.Models[i].Kind == "video" {
				model := tenantcli.Model{Kind: "video", Provider: provider, UpstreamModel: request.Models[i].UpstreamModel, PricingUnit: "request"}
				if !s.tenantVideoAvailable(c.Request.Context(), model) {
					message := "Model này chưa hỗ trợ tạo video bằng khóa khách hàng. Hãy chọn Grok Imagine Video, Muse Video hoặc Veo đã cấu hình Vertex AI."
					if s.gatewayCore != nil {
						message = "Chế độ Gateway tách riêng chỉ hỗ trợ tạo video qua plugin Muse Video đã cấu hình."
					} else if isTenantVeoModel(model) && tenantcli.IsVertexVeoModel(model.UpstreamModel) {
						message = "Veo cần tài khoản dịch vụ Vertex AI đã đăng ký model video này."
					}
					c.JSON(http.StatusBadRequest, gin.H{"error": message})
					return
				}
				if isTenantVeoModel(model) {
					provider = "vertex"
				}
			}
			request.Models[i].Provider = provider
		}
		created, err := s.tenantAPI.Store.CreateAccount(request)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusCreated, created)
	})
	group.GET("/accounts/:user/overview", func(c *gin.Context) {
		userID := c.Param("user")
		exists, err := s.tenantAPI.Store.CustomerExists(userID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được tài khoản"})
			return
		}
		if !exists {
			c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy tài khoản"})
			return
		}
		stats, err := s.tenantAPI.Store.TaskOverview(userID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được thống kê tài khoản"})
			return
		}
		c.JSON(http.StatusOK, stats)
	})
	group.GET("/task-summary", func(c *gin.Context) {
		stats, err := s.tenantAPI.Store.TaskOverview("")
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được thống kê tác vụ"})
			return
		}
		c.JSON(http.StatusOK, stats)
	})
	group.GET("/tasks", func(c *gin.Context) {
		var filter struct {
			UserID string `form:"user_id"`
			KeyID  string `form:"key_id"`
			Kind   string `form:"kind"`
			Status string `form:"status"`
			Order  string `form:"order"`
			Query  string `form:"query"`
			Limit  int    `form:"limit"`
			Offset int    `form:"offset"`
		}
		if err := c.ShouldBindQuery(&filter); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Bộ lọc không hợp lệ"})
			return
		}
		if filter.Limit == 0 {
			filter.Limit = 25
		}
		items, total, err := s.tenantAPI.Store.QueryTasks(tenantcli.TaskFilter{
			UserID: filter.UserID, KeyID: filter.KeyID, Kind: filter.Kind,
			Order: filter.Order, Status: filter.Status, Query: filter.Query, Limit: filter.Limit, Offset: filter.Offset,
		})
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		rows := make([]gin.H, 0, len(items))
		for _, job := range items {
			rows = append(rows, gin.H{
				"id": job.ID, "user_id": job.UserID, "key_id": job.KeyID,
				"model": job.ModelID, "type": job.Kind, "action": job.Action,
				"provider": job.Snapshot.Provider, "status": job.Status,
				"created_at": job.CreatedAt, "updated_at": job.UpdatedAt,
				"reserved_credits": job.Reserved, "charged_credits": job.Charged,
				"upstream_task_id": job.UpstreamJobID, "error": job.Error,
			})
		}
		c.JSON(http.StatusOK, gin.H{"data": rows, "total": total, "offset": filter.Offset, "limit": filter.Limit})
	})
	// Read the CLI's existing live model catalog, without forwarding a paid request.
	// Catalog entries are discovery-only: admins must explicitly configure
	// tenant kind, pool, price and enable status before granting access.
	group.GET("/catalog", func(c *gin.Context) {
		all, err := s.tenantCoreCatalog(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Danh mục CLI chưa sẵn sàng"})
			return
		}
		items := make([]gin.H, 0, len(all))
		seen := map[string]bool{}
		for _, item := range all {
			id, _ := item["id"].(string)
			if id == "" || id == museVideoModel || tenantcli.MuseKind(id) != "" || seen[id] {
				continue
			}
			seen[id] = true
			provider, _ := item["owned_by"].(string)
			video := tenantcli.Model{Kind: "video", Provider: provider, UpstreamModel: id, PricingUnit: "request"}
			availableVideo := s.tenantVideoAvailable(c.Request.Context(), video)
			if tenantcli.IsVertexVeoModel(id) && !availableVideo {
				continue
			}
			if availableVideo && isTenantVeoModel(video) {
				provider = "vertex"
			}
			items = append(items, gin.H{"id": id, "provider": provider, "image_generation": tenantImageEndpointSupportsModel(id),
				"video_generation":        availableVideo,
				"tenant_video_generation": availableVideo,
				"tenant_voice_generation": s.tenantCatalogVoiceAvailable(item)})
		}
		if s.museDirect != nil && (len(s.tenantAPI.Store.MuseSnapshot()) > 0 || c.Query("include_muse") == "true") {
			for _, id := range []string{"muse-http-chat", "muse-http-image", "muse-http-video", "muse-http-video-edit", "muse-http-video-extend"} {
				kind := tenantcli.MuseKind(id)
				items = append(items, gin.H{"id": id, "provider": tenantcli.MuseProvider, "image_generation": kind == "image", "video_generation": kind == "video", "tenant_video_generation": kind == "video"})
			}
		}
		if s.tenantMuseVideoPlugin() != nil {
			items = append(items, gin.H{"id": museVideoModel, "provider": museVideoProvider,
				"video_generation": true, "tenant_video_generation": true})
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"data": items, "note": "Chỉ danh mục có sẵn, chưa xác nhận khả năng tạo ảnh/video của từng model"})
	})
}

// tenantManagementLink is shown alongside the existing management panel.
func tenantManagementLink() string {
	return strings.TrimSpace("/management/tenants/")
}

// workspaceModels derives executable routes from the live CLI catalog. Keep
// direct Muse sessions scoped to their owner, even in the management UI.
func (s *Server) workspaceModels(ctx context.Context) ([]tenantcli.Model, error) {
	entries, err := s.tenantCoreCatalog(ctx)
	if err != nil {
		return nil, err
	}
	models := make([]tenantcli.Model, 0, len(entries))
	for _, entry := range entries {
		id, _ := entry["id"].(string)
		provider, _ := entry["owned_by"].(string)
		if id == "" || id == museVideoModel || tenantcli.MuseKind(id) != "" || provider == tenantcli.MuseProvider {
			continue
		}
		if provider == "" {
			provider = "CLI"
		}
		m := tenantcli.Model{UpstreamModel: id, Provider: provider, Kind: "video", PricingUnit: "request"}
		switch {
		case s.tenantCatalogVoiceAvailable(entry):
			m.Kind = "voice"
		case tenantImageEndpointSupportsModel(id):
			m.Kind = "image"
		case s.tenantVideoAvailable(ctx, m):
			if isTenantVeoModel(m) {
				m.Provider = "vertex"
			}
		case tenantcli.IsVertexVeoModel(id) || tenantVideoEndpointSupportsModel(provider, id) || tenantVoiceRouteAvailable(provider, id):
			continue
		default:
			m.Kind = "text"
		}
		models = append(models, m)
	}
	if s.tenantMuseVideoPlugin() != nil {
		models = append(models, tenantcli.Model{UpstreamModel: museVideoModel, Provider: museVideoProvider, Kind: "video"})
	}
	if s.museDirect != nil {
		for _, id := range []string{"muse-http-chat", "muse-http-image", "muse-http-video", "muse-http-video-edit", "muse-http-video-extend"} {
			models = append(models, tenantcli.Model{UpstreamModel: id, Provider: tenantcli.MuseProvider, Kind: tenantcli.MuseKind(id)})
		}
	}
	return models, nil
}
