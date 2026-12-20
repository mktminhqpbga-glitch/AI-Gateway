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
	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/musedirect"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers/openai"
	log "github.com/sirupsen/logrus"
)

// setupTenantClientRoutes installs the tenant system inside the SAME CLIProxyAPI process.
// No sidecar, new browser, extra TCP port or legacy API key migration is required.
func (s *Server) setupTenantClientRoutes() {
	if s == nil || s.engine == nil {
		return
	}
	dbPath := filepath.Join(filepath.Dir(s.configFilePath), "tenant-platform", "tenants.db")
	store, err := tenantcli.Open(dbPath)
	if err != nil {
		log.WithError(err).Error("tenant platform unavailable; keeping legacy routes unchanged")
		return
	}
	direct, loadErr := musedirect.Load(os.Getenv("MUSE_HTTP_ACCOUNTS_FILE"), store)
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
		return validateTenantChatVideo(model, payload["messages"])
	}
	handler := openai.NewOpenAIAPIHandler(s.handlers)
	executor := func(ctx context.Context, job tenantcli.Job) (json.RawMessage, int64, string, error) {
		if job.Snapshot.Provider == tenantcli.MuseProvider {
			return direct.Execute(ctx, store, job)
		}
		if isTenantVeoModel(job.Snapshot) {
			return s.executeTenantVeo(ctx, store, job)
		}
		var payload map[string]any
		if err := json.Unmarshal(job.Input, &payload); err != nil {
			return nil, 0, "", err
		}
		payload["model"] = job.Snapshot.UpstreamModel
		payload["stream"] = false
		if job.Kind == "video" && job.Snapshot.Provider == museVideoProvider && job.Snapshot.UpstreamModel == museVideoModel {
			return executeTenantMuseVideo(ctx, configuredMuseVideoPlugin(), store, job, payload)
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
		} else {
			return nil, 0, "", fmt.Errorf("unsupported tenant model kind")
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, "", err
		}
		maxBody := 1024 * 1024
		if job.Kind == "text" && job.Action == "generate" {
			// The tenant submission handler validates inline video before queueing.
			maxBody = tenantcli.MaxTenantVideoChatJSONBytes + 64*1024
		} else if job.Action == "edit" {
			maxBody = 30 * 1024 * 1024
		}
		if len(body) > maxBody {
			return nil, 0, "", fmt.Errorf("request too large")
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		traceCtx := store.TraceContext(ctx, job.ID)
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
		} else if job.Action == "edit" {
			handler.ImagesEdits(c)
		} else {
			handler.ImagesGenerations(c)
		}
		if rec.Code < 200 || rec.Code >= 300 {
			if job.Kind == "text" && (rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden) {
				return nil, 0, "", fmt.Errorf("nhà cung cấp từ chối xác thực (HTTP %d): %w", rec.Code, tenantcli.ErrTerminalUpstreamFailure)
			}
			return nil, 0, "", fmt.Errorf("upstream HTTP %d", rec.Code)
		}
		if rec.Body.Len() > 32*1024*1024 {
			return nil, 0, "", fmt.Errorf("upstream response too large")
		}
		raw := append([]byte(nil), rec.Body.Bytes()...)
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
	a.MediaEnabled = func(m tenantcli.Model, action string) bool {
		if m.Provider == tenantcli.MuseProvider {
			return len(store.MuseAccounts) > 0 && tenantcli.MuseKind(m.UpstreamModel) == m.Kind && (action == "generate" || m.Kind == "image" && action == "edit")
		}
		if m.Kind == "video" {
			return action == "generate" && s.tenantVideoAvailable(m)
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
}

func validateTenantChatVideo(model tenantcli.Model, messages json.RawMessage) error {
	isGPT := model.Provider == "openai" && strings.HasPrefix(strings.ToLower(model.UpstreamModel), "gpt-")
	if model.Kind != "text" || (model.Provider != "codex" && !isGPT) {
		return nil
	}
	for _, message := range ojson.ParseBytes(messages).Array() {
		for _, part := range message.Get("content").Array() {
			if part.Get("type").String() == "video_url" {
				return fmt.Errorf("%w. Model GPT/Codex này không đọc video trực tiếp. Chọn một model Gemini hỗ trợ đầu vào video.", tenantcli.ErrInvalid)
			}
		}
	}
	return nil
}

func (s *Server) tenantVideoAvailable(model tenantcli.Model) bool {
	if isTenantVeoModel(model) {
		if model.PricingUnit != "request" {
			return false
		}
		found, _ := s.veoCandidates(model.UpstreamModel)
		return found
	}
	if model.Provider == museVideoProvider && model.UpstreamModel == museVideoModel {
		return model.PricingUnit == "request" && configuredMuseVideoPlugin() != nil
	}
	if strings.EqualFold(model.Provider, "xai") {
		switch strings.ToLower(strings.TrimSpace(model.UpstreamModel)) {
		case "grok-imagine-video", "grok-imagine-video-1.5", "grok-imagine-video-1.5-lite", "grok-imagine-video-1.5-preview", "sora-2":
			return true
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
		if s.handlers == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Chưa thể xác minh model từ CLI"})
			return
		}
		catalog := openai.NewOpenAIAPIHandler(s.handlers).Models()
		providers := make(map[string]string, len(catalog))
		for _, entry := range catalog {
			modelID, _ := entry["id"].(string)
			provider, _ := entry["owned_by"].(string)
			if modelID != "" {
				providers[modelID] = provider
			}
		}
		for i := range request.Models {
			if kind := tenantcli.MuseKind(request.Models[i].UpstreamModel); kind != "" {
				if request.Models[i].Kind != kind || len(s.tenantAPI.Store.MuseAccounts) == 0 {
					c.JSON(400, gin.H{"error": "Kiểm tra loại model và cấu hình Muse HTTP"})
					return
				}
				request.Models[i].Provider = tenantcli.MuseProvider
				continue
			}
			if request.Models[i].UpstreamModel == museVideoModel {
				if request.Models[i].Kind != "video" || configuredMuseVideoPlugin() == nil {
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
			if request.Models[i].Kind == "video" {
				model := tenantcli.Model{Kind: "video", Provider: provider, UpstreamModel: request.Models[i].UpstreamModel, PricingUnit: "request"}
				if !s.tenantVideoAvailable(model) {
					c.JSON(http.StatusBadRequest, gin.H{"error": "Model này chưa có route tạo video khả dụng. Với Veo, khai báo model trong tài khoản dịch vụ Vertex AI."})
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
		if s.handlers == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Danh mục CLI chưa sẵn sàng"})
			return
		}
		all := openai.NewOpenAIAPIHandler(s.handlers).Models()
		items := make([]gin.H, 0, len(all))
		seen := map[string]bool{}
		for _, item := range all {
			id, _ := item["id"].(string)
			if id == "" || id == museVideoModel || tenantcli.MuseKind(id) != "" || seen[id] {
				continue
			}
			seen[id] = true
			provider, _ := item["owned_by"].(string)
			model := tenantcli.Model{Kind: "video", Provider: provider, UpstreamModel: id, PricingUnit: "request"}
			items = append(items, gin.H{"id": id, "provider": provider, "image_generation": tenantImageEndpointSupportsModel(id),
				"video_generation": s.tenantVideoAvailable(model)})
		}
		if len(s.tenantAPI.Store.MuseAccounts) > 0 {
			for _, id := range []string{"muse-http-chat", "muse-http-image", "muse-http-video", "muse-http-video-edit", "muse-http-video-extend"} {
				kind := tenantcli.MuseKind(id)
				items = append(items, gin.H{"id": id, "provider": tenantcli.MuseProvider, "image_generation": kind == "image", "video_generation": kind == "video"})
			}
		}
		if configuredMuseVideoPlugin() != nil {
			items = append(items, gin.H{"id": museVideoModel, "provider": museVideoProvider, "video_generation": true})
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"data": items, "note": "Chỉ danh mục có sẵn, chưa xác nhận khả năng tạo ảnh/video của từng model"})
	})
}

// tenantManagementLink is shown alongside the existing management panel.
func tenantManagementLink() string {
	return strings.TrimSpace("/management/tenants/")
}
