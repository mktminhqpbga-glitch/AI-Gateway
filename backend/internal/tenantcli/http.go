package tenantcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
)

type Executor func(context.Context, Job) (json.RawMessage, int64, string, error)

var ErrTerminalUpstreamFailure = errors.New("upstream job failed")

type API struct {
	Store                  *Store
	Executor               Executor
	MediaEnabled           func(Model, string) bool
	VoiceAvailable         func() bool
	VideoReferencesEnabled func(Model) bool
	mu                     sync.Mutex
	workers                map[string]struct{}
	schedulingPaused       bool
	rate                   map[string][]time.Time
	stopOnce               sync.Once
	stopCh                 chan struct{}
}

func NewAPI(store *Store, exec Executor) *API {
	return &API{Store: store, Executor: exec, workers: make(map[string]struct{}), rate: make(map[string][]time.Time), stopCh: make(chan struct{})}
}
func sendError(c *gin.Context, err error) {
	code := http.StatusInternalServerError
	message := "Lỗi nội bộ dịch vụ"
	switch {
	case errors.Is(err, ErrUnauthorized):
		code = http.StatusUnauthorized
		message = err.Error()
	case errors.Is(err, ErrForbidden):
		code = http.StatusForbidden
		message = err.Error()
	case errors.Is(err, errChatRequestTooLarge), errors.Is(err, errTextRequestTooLarge):
		code = http.StatusRequestEntityTooLarge
		message = err.Error()
	case errors.Is(err, ErrInvalid):
		code = http.StatusBadRequest
		message = err.Error()
	case errors.Is(err, ErrNotFound):
		code = http.StatusNotFound
		message = err.Error()
	case errors.Is(err, ErrStorageCapacity):
		code = http.StatusInsufficientStorage
		message = err.Error()
	case errors.Is(err, ErrQuota):
		code = http.StatusTooManyRequests
		message = err.Error()
	case errors.Is(err, ErrConflict):
		code = http.StatusConflict
		message = err.Error()
	}
	c.Header("Cache-Control", "no-store")
	c.AbortWithStatusJSON(code, gin.H{"error": gin.H{"message": message}})
}

const maxTenantJSONBytes = defaultRequestBytes
const MaxTenantVideoChatJSONBytes = maxChatRequestBytes

func bodyJSON(c *gin.Context, target any) bool {
	return boundedBodyJSON(c, target, defaultRequestBytes)
}
func boundedBodyJSON(c *gin.Context, target any, limit int64) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	if c.Request.ContentLength > limit {
		sendError(c, ErrInvalid)
		return false
	}
	if err := c.ShouldBindJSON(target); err != nil {
		sendError(c, ErrInvalid)
		return false
	}
	return true
}
func clientSecret(c *gin.Context) string {
	header := strings.TrimSpace(c.GetHeader("Authorization"))
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}
func (a *API) clientAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, e := a.Store.Authenticate(clientSecret(c))
		if e != nil {
			sendError(c, ErrUnauthorized)
			return
		}
		c.Set("tenant-identity", identity)
		c.Next()
	}
}

// StandardAPIKeyGuard prevents tenant credentials from reaching the legacy
// authentication and execution pipeline with unmetered permissions.
// Ordinary legacy credentials continue through the existing middleware.
func (a *API) StandardAPIKeyGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		secret := clientSecret(c)
		if !strings.HasPrefix(secret, "agw_") || !a.Store.HasIssuedKey(secret) {
			c.Next()
			return
		}
		start := time.Now().UTC()
		requestID := start.Format("20060102T150405.000000000") + "-" + id()
		c.Header("X-Request-Id", requestID)
		c.Header("Cache-Control", "no-store")
		var userID, keyID string
		defer func() {
			code := c.Writer.Status()
			if code == 0 {
				code = http.StatusInternalServerError
			}
			path := c.FullPath()
			if path == "" {
				path = "unmatched"
			}
			errCode := ""
			if code >= 400 {
				errCode = fmt.Sprintf("http_%d", code)
			}
			_ = a.Store.RecordRequest(RequestLog{ID: requestID, At: start.Format(time.RFC3339Nano),
				UserID: userID, KeyID: keyID, Method: c.Request.Method, Path: path,
				Status: code, DurationMS: time.Since(start).Milliseconds(), ErrorCode: errCode,
				ModelID: c.GetString("tenant-model-id"), JobID: c.GetString("tenant-job-id")})
		}()
		identity, err := a.Store.Authenticate(secret)
		if err != nil {
			sendError(c, ErrUnauthorized)
			return
		}
		userID, keyID = identity.User.ID, identity.Key.ID
		if c.Request.Method == http.MethodPost && c.FullPath() == "/v1/chat/completions" {
			c.Set("tenant-identity", identity)
			c.Abort()
			a.standardChat(c, identity)
			return
		}
		modelList := c.FullPath() == "/v1/models"
		modelDetail := c.FullPath() == "/v1/models/*model"
		if c.Request.Method != http.MethodGet || (!modelList && !modelDetail) {
			c.AbortWithStatusJSON(http.StatusNotImplemented, gin.H{
				"error": gin.H{
					"code":    "tenant_standard_route_not_available",
					"message": "Khóa tenant chưa hỗ trợ endpoint chuẩn này. Sử dụng /v1/tenant để kiểm tra quyền và quota; yêu cầu chưa được gửi upstream.",
				},
			})
			return
		}
		models, err := a.Store.AllowedForKey(identity.Key)
		if err != nil {
			sendError(c, err)
			return
		}
		if modelDetail {
			requested := strings.TrimPrefix(c.Param("model"), "/")
			for _, m := range models {
				if requested != "" && m.ID == requested {
					c.AbortWithStatusJSON(http.StatusOK, gin.H{"id": m.ID, "object": "model", "owned_by": m.Provider})
					return
				}
			}
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": gin.H{"code": "model_not_found", "message": "Model không tồn tại hoặc chưa được cấp quyền cho API Key này."}})
			return
		}
		data := make([]gin.H, 0, len(models))
		for _, m := range models {
			data = append(data, gin.H{"id": m.ID, "object": "model", "owned_by": m.Provider})
		}
		c.Header("Cache-Control", "no-store")
		c.AbortWithStatusJSON(http.StatusOK, gin.H{"object": "list", "data": data})
	}
}
func (a *API) id(c *gin.Context) *Identity {
	value, _ := c.Get("tenant-identity")
	if v, ok := value.(*Identity); ok {
		return v
	}
	return nil
}
func (a *API) rateLimit(c *gin.Context) bool {
	identity := a.id(c)
	if identity == nil {
		sendError(c, ErrUnauthorized)
		return false
	}
	if a.allowRequest(identity) {
		return true
	}
	c.Header("Retry-After", "60")
	sendError(c, ErrQuota)
	return false
}
func (a *API) allowRequest(identity *Identity) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	// Bound rate bucket accumulation to a fixed 60-second sliding window.
	times := a.rate[identity.Key.ID]
	filtered := times[:0]
	for _, t := range times {
		if now.Sub(t) < time.Minute {
			filtered = append(filtered, t)
		}
	}
	if int64(len(filtered)) >= identity.Key.RequestsPerMinute {
		a.rate[identity.Key.ID] = filtered
		return false
	}
	a.rate[identity.Key.ID] = append(filtered, now)
	return true
}
func (a *API) AdminRoutes(g *gin.RouterGroup) {
	g.GET("/task-storage", func(c *gin.Context) {
		status, err := a.Store.TaskStorage()
		if err != nil {
			sendError(c, err)
			return
		}
		c.JSON(http.StatusOK, status)
	})
	g.PUT("/users/:user", func(c *gin.Context) {
		var body struct {
			Name    string `json:"name"`
			AppName string `json:"app_name"`
			Notes   string `json:"notes"`
		}
		if !bodyJSON(c, &body) {
			return
		}
		if err := a.Store.UpdateUser(c.Param("user"), body.Name, body.AppName, body.Notes); err != nil {
			sendError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	g.POST("/keys/:key/quota", func(c *gin.Context) {
		var body struct {
			MonthlyLimit int64 `json:"monthly_limit"`
		}
		if !bodyJSON(c, &body) {
			return
		}
		if err := a.Store.SetKeyQuota(c.Param("key"), body.MonthlyLimit); err != nil {
			sendError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	g.GET("/stats", func(c *gin.Context) {
		var from, to time.Time
		now := time.Now().UTC()
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		switch c.DefaultQuery("range", "all") {
		case "all":
		case "today":
			from, to = today, today.AddDate(0, 0, 1)
		case "yesterday":
			from, to = today.AddDate(0, 0, -1), today
		case "7d":
			from = today.AddDate(0, 0, -6)
		case "30d":
			from = today.AddDate(0, 0, -29)
		case "custom":
			var err error
			from, err = time.Parse(time.RFC3339, c.Query("from"))
			if err != nil {
				sendError(c, ErrInvalid)
				return
			}
			to, err = time.Parse(time.RFC3339, c.Query("to"))
			if err != nil || !to.After(from) {
				sendError(c, ErrInvalid)
				return
			}
		default:
			sendError(c, ErrInvalid)
			return
		}
		stats, err := a.Store.Stats(from, to)
		if err != nil {
			sendError(c, err)
			return
		}
		c.JSON(http.StatusOK, stats)
	})
	g.GET("/request-logs", func(c *gin.Context) {
		limit, err := strconv.Atoi(c.DefaultQuery("limit", "100"))
		if err != nil {
			sendError(c, ErrInvalid)
			return
		}
		offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
		if err != nil {
			sendError(c, ErrInvalid)
			return
		}
		status := 0
		if raw := c.Query("status"); raw != "" {
			status, err = strconv.Atoi(raw)
			if err != nil || status < 100 || status > 599 {
				sendError(c, ErrInvalid)
				return
			}
		}
		filter := RequestLogFilter{Limit: limit, Offset: offset,
			UserID: c.Query("user_id"), KeyID: c.Query("key_id"), Status: status,
			ErrorsOnly: c.Query("errors_only") == "true"}
		if raw := c.Query("from"); raw != "" {
			filter.From, err = time.Parse(time.RFC3339, raw)
			if err != nil {
				sendError(c, ErrInvalid)
				return
			}
		}
		if raw := c.Query("to"); raw != "" {
			filter.To, err = time.Parse(time.RFC3339, raw)
			if err != nil || !filter.From.IsZero() && !filter.To.After(filter.From) {
				sendError(c, ErrInvalid)
				return
			}
		}
		items, total, err := a.Store.FilterRequestLogs(filter)
		if err != nil {
			sendError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": items, "total": total, "limit": limit, "offset": offset})
	})
	g.GET("/capabilities", func(c *gin.Context) {
		voiceReady := a.VoiceAvailable != nil && a.VoiceAvailable()
		c.JSON(http.StatusOK, gin.H{"data": gin.H{
			"text_generate": true, "image_generate": true,
			"image_edit": a.MediaEnabled != nil, "video_generate": a.MediaEnabled != nil,
			"voice_generate":   voiceReady,
			"reference_upload": a.MediaEnabled != nil, "audio_input": false, "document_input": false,
			"note": "Voice dùng model Gemini API TTS hoặc xAI TTS đã cấu hình. Media lưu riêng theo API Key.",
		}})
	})
	g.DELETE("/users/:user", func(c *gin.Context) {
		if err := a.Store.DeleteUser(c.Param("user")); err != nil {
			sendError(c, err)
			return
		}
		c.JSON(200, gin.H{"ok": true, "deleted": true})
	})
	g.POST("/users/:user/quota", func(c *gin.Context) {
		var b struct {
			MonthlyLimit int64 `json:"monthly_limit"`
		}
		if !bodyJSON(c, &b) {
			return
		}
		if e := a.Store.SetUserQuota(c.Param("user"), b.MonthlyLimit, false); e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"ok": true})
	})
	g.POST("/users/:user/quota/unlimited", func(c *gin.Context) {
		if err := a.Store.SetUserQuota(c.Param("user"), 0, true); err != nil {
			sendError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	g.GET("/users", func(c *gin.Context) {
		items, e := a.Store.Users()
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"data": items})
	})
	g.POST("/users", func(c *gin.Context) {
		var body struct {
			Name         string `json:"name"`
			MonthlyLimit int64  `json:"monthly_limit"`
			AppName      string `json:"app_name"`
			Notes        string `json:"notes"`
		}
		if !bodyJSON(c, &body) {
			return
		}
		u, e := a.Store.CreateUser(body.Name, body.MonthlyLimit, body.AppName, body.Notes)
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(201, u)
	})
	g.POST("/users/:user/status", func(c *gin.Context) {
		var body struct {
			Status string `json:"status"`
		}
		if !bodyJSON(c, &body) {
			return
		}
		if e := a.Store.SetUserStatus(c.Param("user"), body.Status); e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"ok": true})
	})
	g.GET("/accounts/:user/key-secrets", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		secrets, err := a.Store.AccountKeySecrets(c.Param("user"))
		if err != nil {
			sendError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": secrets})
	})
	g.POST("/users/:user/keys", func(c *gin.Context) {
		var body struct {
			MonthlyLimit      int64 `json:"monthly_limit"`
			RequestsPerMinute int64 `json:"requests_per_minute"`
		}
		if !bodyJSON(c, &body) {
			return
		}
		if body.RequestsPerMinute == 0 {
			body.RequestsPerMinute = 60
		}
		k, secret, e := a.Store.IssueKey(c.Param("user"), body.MonthlyLimit, body.RequestsPerMinute)
		if e != nil {
			sendError(c, e)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(201, gin.H{"id": k.ID, "user_id": k.UserID, "prefix": k.Prefix, "api_key": secret, "requests_per_minute": k.RequestsPerMinute})
	})
	g.POST("/users/:user/keys/scoped", func(c *gin.Context) {
		var body struct {
			Name              string `json:"name"`
			MonthlyLimit      int64  `json:"monthly_limit"`
			RequestsPerMinute int64  `json:"requests_per_minute"`
			ExpiresAt         string `json:"expires_at"`
		}
		if !bodyJSON(c, &body) {
			return
		}
		if body.RequestsPerMinute == 0 {
			body.RequestsPerMinute = 60
		}
		key, secret, e := a.Store.IssueScopedKey(c.Param("user"), body.Name, body.MonthlyLimit, body.RequestsPerMinute, body.ExpiresAt)
		if e != nil {
			sendError(c, e)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusCreated, gin.H{"id": key.ID, "user_id": key.UserID, "name": key.Name,
			"prefix": key.Prefix, "scoped": true, "expires_at": key.ExpiresAt,
			"api_key": secret, "requests_per_minute": key.RequestsPerMinute})
	})
	g.GET("/keys/:key/grants", func(c *gin.Context) {
		items, e := a.Store.KeyGrants(c.Param("key"))
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": items})
	})
	g.POST("/keys/:key/grants", func(c *gin.Context) {
		var body struct {
			RouteID string `json:"route_id"`
			Enabled bool   `json:"enabled"`
		}
		if !bodyJSON(c, &body) {
			return
		}
		if e := a.Store.GrantKey(c.Param("key"), body.RouteID, body.Enabled); e != nil {
			sendError(c, e)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	g.GET("/keys/:key/defaults", func(c *gin.Context) {
		items, e := a.Store.KeyDefaults(c.Param("key"))
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": items})
	})
	g.POST("/keys/:key/defaults", func(c *gin.Context) {
		var body struct {
			Kind    string `json:"kind"`
			RouteID string `json:"route_id"`
		}
		if !bodyJSON(c, &body) {
			return
		}
		if e := a.Store.SetKeyDefault(c.Param("key"), body.Kind, body.RouteID); e != nil {
			sendError(c, e)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	g.DELETE("/keys/:key/defaults/:kind", func(c *gin.Context) {
		if err := a.Store.ClearKeyDefault(c.Param("key"), c.Param("kind")); err != nil {
			sendError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	g.GET("/keys", func(c *gin.Context) {
		items, e := a.Store.Keys()
		if e != nil {
			sendError(c, e)
			return
		}
		public := make([]gin.H, 0, len(items))
		for _, k := range items {
			// The hash is persisted for authentication, never sent in admin JSON.
			public = append(public, gin.H{"id": k.ID, "user_id": k.UserID, "prefix": k.Prefix,
				"status": k.Status, "monthly_limit": k.MonthlyLimit, "requests_per_minute": k.RequestsPerMinute,
				"scoped": k.Scoped, "name": k.Name, "expires_at": k.ExpiresAt})
		}
		c.JSON(200, gin.H{"data": public})
	})
	g.POST("/keys/:key/revoke", func(c *gin.Context) {
		if e := a.Store.RevokeKey(c.Param("key")); e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"ok": true})
	})
	g.GET("/models", func(c *gin.Context) {
		items, e := a.Store.Models()
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"data": items})
	})
	g.POST("/models", func(c *gin.Context) {
		var model Model
		if !bodyJSON(c, &model) {
			return
		}
		if model.PricingUnit == "" {
			model.PricingUnit = "request"
		}
		if model.MaxUnits == 0 {
			model.MaxUnits = 1
		}
		if model.PoolID == "" {
			model.PoolID = model.Provider
		}
		if model.Enabled && (model.Kind == "video" || model.Kind == "voice") &&
			(a.MediaEnabled == nil || !a.MediaEnabled(model, "generate")) {
			message := "model Voice chưa có adapter TTS và nguồn cung cấp được xác minh"
			if model.Kind == "video" {
				message = "model video chưa hỗ trợ tạo video bằng khóa khách hàng trong chế độ Gateway đang chạy"
			}
			sendError(c, fmt.Errorf("%w: %s", ErrInvalid, message))
			return
		}
		if e := a.Store.UpsertModel(model); e != nil {
			sendError(c, e)
			return
		}
		c.JSON(201, model)
	})
	g.GET("/grants", func(c *gin.Context) {
		items, e := a.Store.Grants()
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"data": items})
	})
	g.POST("/grants", func(c *gin.Context) {
		var body Grant
		if !bodyJSON(c, &body) {
			return
		}
		if e := a.Store.Grant(body.UserID, body.RouteID, body.Enabled); e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, body)
	})
	g.GET("/defaults", func(c *gin.Context) {
		items, e := a.Store.Defaults()
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"data": items})
	})
	g.POST("/defaults", func(c *gin.Context) {
		var body Default
		if !bodyJSON(c, &body) {
			return
		}
		if e := a.Store.SetDefault(body.UserID, body.Kind, body.RouteID); e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, body)
	})
	g.GET("/prices", func(c *gin.Context) {
		items, e := a.Store.Prices()
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"data": items})
	})
	g.POST("/prices", func(c *gin.Context) {
		var body struct {
			UserID    string `json:"user_id"`
			RouteID   string `json:"route_id"`
			UnitPrice *int64 `json:"unit_price"`
		}
		if !bodyJSON(c, &body) {
			return
		}
		if e := a.Store.SetPrice(body.UserID, body.RouteID, body.UnitPrice); e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"ok": true})
	})
	g.GET("/jobs", func(c *gin.Context) {
		items, e := a.Store.Jobs("")
		if e != nil {
			sendError(c, e)
			return
		}
		data := make([]gin.H, 0, len(items))
		for _, job := range items {
			item := publicJob(job)
			delete(item, "output")
			item["user_id"] = job.UserID
			item["key_id"] = job.KeyID
			item["provider"] = job.Snapshot.Provider
			item["upstream_task_id"] = job.UpstreamJobID
			data = append(data, item)
		}
		c.JSON(200, gin.H{"data": data})
	})
	g.GET("/jobs/:job", func(c *gin.Context) {
		job, err := a.Store.GetJob("", c.Param("job"))
		if err != nil {
			sendError(c, err)
			return
		}
		result := publicJob(job)
		result["user_id"] = job.UserID
		result["key_id"] = job.KeyID
		result["provider"] = job.Snapshot.Provider
		result["upstream_task_id"] = job.UpstreamJobID
		result["timeline"] = job.Timeline
		result["dispatches"] = job.Dispatches
		result["upstream_model"] = job.Snapshot.UpstreamModel
		result["archive_expired"] = job.ArchiveExpired
		// The original submitted body is visible only on the authenticated admin
		// detail endpoint, never on customer responses or task list responses.
		result["input"] = json.RawMessage(job.Input)
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, result)
	})
	g.POST("/jobs/:job/resume", func(c *gin.Context) {
		if err := a.Store.RequeueVideoReconcile(c.Param("job")); err != nil {
			sendError(c, err)
			return
		}
		a.Schedule()
		c.JSON(http.StatusAccepted, gin.H{"job_id": c.Param("job"), "status": "resuming"})
	})
	g.GET("/plugins", func(c *gin.Context) {
		items, e := a.Store.Plugins()
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"data": items})
	})
	g.POST("/plugins", func(c *gin.Context) {
		var manifest PluginManifest
		if !bodyJSON(c, &manifest) {
			return
		}
		p, e := a.Store.RegisterPlugin(manifest)
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(201, p)
	})
	g.POST("/plugins/:plugin/approve", func(c *gin.Context) {
		p, e := a.Store.ApprovePlugin(c.Param("plugin"))
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, p)
	})
	g.POST("/plugins/:plugin/disable", func(c *gin.Context) {
		p, e := a.Store.DisablePlugin(c.Param("plugin"))
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, p)
	})
	g.GET("/usage", func(c *gin.Context) {
		users, _ := a.Store.Users()
		keys, _ := a.Store.Keys()
		usage := make([]gin.H, 0, len(users))
		keyUsage := make([]gin.H, 0, len(keys))
		for _, u := range users {
			usage = append(usage, gin.H{"user_id": u.ID, "name": u.Name, "spent_or_reserved_credits": a.Store.Usage(u.ID, ""), "limit": u.MonthlyLimit})
		}
		for _, k := range keys {
			keyUsage = append(keyUsage, gin.H{"key_id": k.ID, "user_id": k.UserID, "spent_or_reserved_credits": a.Store.Usage(k.UserID, k.ID), "limit": k.MonthlyLimit})
		}
		c.JSON(200, gin.H{"data": usage, "keys": keyUsage})
	})
	g.GET("/billing", func(c *gin.Context) {
		events, e := a.Store.Billing()
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"data": events})
	})
	g.POST("/jobs/:job/reconcile", func(c *gin.Context) {
		var b struct {
			Action string `json:"action"`
			Units  int64  `json:"units"`
		}
		if !bodyJSON(c, &b) {
			return
		}
		job, e := a.Store.Reconcile(c.Param("job"), b.Action, b.Units)
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, publicJob(job))
	})
	g.POST("/keys/:key/rate", func(c *gin.Context) {
		var b struct {
			Rate int64 `json:"requests_per_minute"`
		}
		if !bodyJSON(c, &b) {
			return
		}
		if e := a.Store.SetKeyRate(c.Param("key"), b.Rate); e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, gin.H{"ok": true})
	})
	g.GET("/overview", func(c *gin.Context) {
		users, _ := a.Store.Users()
		keys, _ := a.Store.Keys()
		models, _ := a.Store.Models()
		jobs, _ := a.Store.Jobs("")
		queued, running := 0, 0
		for _, j := range jobs {
			if j.Status == "queued" {
				queued++
			}
			if j.Status == "running" {
				running++
			}
		}
		c.JSON(200, gin.H{"users": len(users), "keys": len(keys), "models": len(models), "queued": queued, "running": running, "mode": "native-cli"})
	})
}
func (a *API) videoReferencesEnabled(model Model) bool {
	return model.Kind == "video" && (a.VideoReferencesEnabled == nil || a.VideoReferencesEnabled(model))
}

func (a *API) ClientRoutes(g *gin.RouterGroup) {
	g.Use(a.clientAudit(), a.clientAuth())
	a.projectRoutes(g)
	a.toolRoutes(g)
	a.chatRoutes(g)
}

func (a *API) chatRoutes(g *gin.RouterGroup) {
	a.teamRoutes(g)
	a.conversationRoutes(g)
	g.POST("/media", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxMediaReferenceBytes+1024*1024)
		file, header, err := c.Request.FormFile("file")
		if err != nil {
			sendError(c, ErrInvalid)
			return
		}
		defer file.Close()
		identity := a.id(c)
		var item Media
		if a.Store.HasMuseKey(identity.Key.ID) && c.Query("purpose") == "document" {
			item, err = a.Store.PutDocument(identity.User.ID, identity.Key.ID, "", header.Filename, file)
		} else {
			item, err = a.Store.putMedia(identity.User.ID, identity.Key.ID, "", file, MaxMediaReferenceBytes, a.Store.HasMuseKey(identity.Key.ID) && c.Query("purpose") == "video-source")
		}
		if err != nil {
			sendError(c, err)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusCreated, gin.H{"id": item.ID, "mime": item.MIME, "size": item.Size})
	})
	g.GET("/media/:media", func(c *gin.Context) {
		identity := a.id(c)
		item, file, err := a.Store.GetMedia(identity.User.ID, identity.Key.ID, c.Param("media"))
		if err != nil {
			sendError(c, err)
			return
		}
		defer file.Close()
		c.Header("Cache-Control", "private, no-store")
		c.Header("Content-Type", item.MIME)
		c.Header("Content-Disposition", "attachment")
		c.Header("Content-Length", strconv.FormatInt(item.Size, 10))
		c.Status(http.StatusOK)
		_, _ = io.Copy(c.Writer, file)
	})
	g.GET("/capabilities", func(c *gin.Context) {
		identity := a.id(c)
		models, err := a.Store.AllowedForKey(identity.Key)
		if err != nil {
			sendError(c, err)
			return
		}
		data := make([]gin.H, 0, len(models))
		for _, m := range models {
			if m.Provider == MuseProvider && !a.Store.HasMuseKey(identity.Key.ID) {
				continue
			}
			mediaReady := a.MediaEnabled != nil && a.MediaEnabled(m, "generate")
			editReady := a.MediaEnabled != nil && a.MediaEnabled(m, "edit")
			entry := gin.H{"model": m.ID, "type": m.Kind,
				"generate": m.Kind == "text" || m.Kind == "image" || mediaReady,
				"edit":     editReady, "references": editReady || mediaReady && a.videoReferencesEnabled(m)}
			if m.Kind == "voice" && mediaReady {
				entry["audio_formats"] = voiceAudioFormats(m.Provider)
			}
			data = append(data, entry)
		}
		c.JSON(http.StatusOK, gin.H{"data": data})
	})
	g.GET("/models", func(c *gin.Context) {
		i := a.id(c)
		models, e := a.Store.AllowedForKey(i.Key)
		if e != nil {
			sendError(c, e)
			return
		}
		defaults, _ := a.Store.Defaults()
		keyDefaults, _ := a.Store.KeyDefaults(i.Key.ID)
		data := make([]gin.H, 0, len(models))
		for _, m := range models {
			if m.Provider == MuseProvider && !a.Store.HasMuseKey(i.Key.ID) {
				continue
			}
			isDefault := false
			if i.Key.Scoped {
				for _, d := range keyDefaults {
					if d.Kind == m.Kind && d.RouteID == m.ID {
						isDefault = true
					}
				}
			} else {
				for _, d := range defaults {
					if d.UserID == i.User.ID && d.Kind == m.Kind && d.RouteID == m.ID {
						isDefault = true
					}
				}
			}
			mediaReady := a.MediaEnabled != nil && a.MediaEnabled(m, "generate")
			generationAvailable := m.Kind == "text" || m.Kind == "image" || mediaReady
			if c.Query("available") == "true" && !generationAvailable {
				continue
			}
			editReady := a.MediaEnabled != nil && a.MediaEnabled(m, "edit")
			entry := gin.H{"id": m.ID, "object": "model", "type": m.Kind, "provider": m.Provider, "price_credits": m.PriceCredits, "pricing_unit": m.PricingUnit, "default": isDefault,
				"tenant_generation_available": generationAvailable, "reference_upload_available": editReady || mediaReady && a.videoReferencesEnabled(m)}
			if i.Key.ID == workspaceKey {
				entry["label"] = m.Label
			}
			if config := tenantMediaModelInfo(m); generationAvailable && config != nil {
				entry["modelInfo"] = config
			}
			if m.Provider == MuseProvider {
				entry["muse_operation"] = m.UpstreamModel
			}
			data = append(data, entry)
		}
		c.JSON(200, gin.H{"object": "list", "data": data})
	})
	g.GET("/jobs/:job", func(c *gin.Context) {
		job, e := a.Store.GetJobForKey(a.id(c).User.ID, a.id(c).Key.ID, c.Param("job"))
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, publicJob(job))
	})
	g.POST("/jobs/:job/cancel", func(c *gin.Context) {
		job, e := a.Store.CancelQueuedForKey(a.id(c).User.ID, a.id(c).Key.ID, c.Param("job"))
		if e != nil {
			sendError(c, e)
			return
		}
		c.JSON(200, publicJob(job))
	})
	g.GET("/jobs", func(c *gin.Context) {
		items, err := a.Store.JobsForKey(a.id(c).User.ID, a.id(c).Key.ID)
		if err != nil {
			sendError(c, err)
			return
		}
		data := publicJobs(items)
		for n, item := range data {
			if items[n].EmployeeID != "" {
				item["employee_id"] = items[n].EmployeeID
				item["project"] = items[n].Project
			}
			delete(item, "output")
		}
		c.JSON(http.StatusOK, gin.H{"data": data})
	})
	g.GET("/usage", func(c *gin.Context) {
		identity := a.id(c)
		c.JSON(http.StatusOK, gin.H{"user_id": identity.User.ID, "key_id": identity.Key.ID,
			"monthly_used_or_reserved_credits": a.Store.Usage(identity.User.ID, identity.Key.ID)})
	})
	g.GET("/quota", func(c *gin.Context) {
		identity := a.id(c)
		c.JSON(http.StatusOK, gin.H{"user_limit": identity.User.MonthlyLimit, "key_limit": identity.Key.MonthlyLimit,
			"key_requests_per_minute": identity.Key.RequestsPerMinute, "month_utc": time.Now().UTC().Format("2006-01"),
			"user_used_or_reserved": a.Store.Usage(identity.User.ID, ""),
			"key_used_or_reserved":  a.Store.Usage(identity.User.ID, identity.Key.ID)})
	})
	g.POST("/models/:model/:kind/:action", func(c *gin.Context) {
		a.submit(c, c.Param("model"), c.Param("kind"), c.Param("action"))
	})
	g.POST("/default/:kind/:action", func(c *gin.Context) {
		identity := a.id(c)
		model, e := a.Store.DefaultModelForKey(identity.Key, c.Param("kind"))
		if e != nil {
			sendError(c, e)
			return
		}
		a.submit(c, model.ID, model.Kind, c.Param("action"))
	})
}
func (a *API) submit(c *gin.Context, modelID, kind, action string) {
	if modelID == kind+"-default" {
		model, err := a.Store.DefaultModelForKey(a.id(c).Key, kind)
		if err != nil {
			sendError(c, err)
			return
		}
		modelID = model.ID
	}
	c.Set("tenant-model-id", modelID)
	if !a.rateLimit(c) {
		return
	}
	if kind == "video" || kind == "voice" || action == "edit" {
		var models []Model
		var err error
		if a.id(c).Key.ID == workspaceKey {
			models, err = a.Store.AllowedForKey(a.id(c).Key)
		} else {
			models, err = a.Store.Models()
		}
		if err != nil {
			sendError(c, err)
			return
		}
		for _, m := range models {
			if m.ID != modelID || m.Kind != kind {
				continue
			}
			if a.MediaEnabled == nil || !a.MediaEnabled(m, action) {
				c.AbortWithStatusJSON(http.StatusNotImplemented, gin.H{"error": gin.H{"code": "upstream_adapter_not_verified", "message": "Model chưa hỗ trợ tác vụ này trong danh mục của khóa khách hàng. Yêu cầu chưa được gửi tới nhà cung cấp."}})
				return
			}
			break
		}
	}
	if e := a.Store.ValidatePluginRoute(modelID, kind, action); e != nil {
		sendError(c, e)
		return
	}
	var body map[string]json.RawMessage
	var bodyOK bool
	if kind == "text" {
		bodyOK = readChatJSON(c, &body)
	} else {
		bodyOK = bodyJSON(c, &body)
	}
	if !bodyOK {
		return
	}
	thread := c.Query("conversation")
	var brief string
	if thread != "" {
		if json.Unmarshal(body["prompt"], &brief) != nil || len(thread) != 32 {
			sendError(c, ErrInvalid)
			return
		}
		if raw, ok := body["conversation_context"]; ok {
			var context string
			if kind != "text" || json.Unmarshal(raw, &context) != nil || len(context) > 14000 || len(context)+len(brief) > 16000 {
				sendError(c, ErrInvalid)
				return
			}
			delete(body, "conversation_context")
			body["prompt"], _ = json.Marshal(context + brief)
		}
	}
	payload, e := json.Marshal(body)
	if e != nil {
		sendError(c, ErrInvalid)
		return
	}
	var job Job
	requestKey := c.GetHeader("Idempotency-Key")
	if thread != "" {
		if len(requestKey) < 8 || len(requestKey) > 128 {
			sendError(c, ErrInvalid)
			return
		}
		job, e = a.Store.submitBound(a.id(c), modelID, kind, action, hashed("room:"+thread+":"+requestKey), payload, c.Query("employee"), bindThread(thread, brief))
		if e == nil && job.Thread != thread {
			e = ErrConflict
		}
	} else {
		job, e = a.Store.submitFor(a.id(c), modelID, kind, action, requestKey, payload, c.Query("employee"))
	}
	if e != nil {
		sendError(c, e)
		return
	}
	c.Set("tenant-job-id", job.ID)
	a.Schedule()
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusAccepted, gin.H{"job_id": job.ID, "status": job.Status, "model": job.ModelID, "poll": "/v1/tenant/jobs/" + job.ID})
}

func (a *API) clientAudit() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now().UTC()
		requestID := start.Format("20060102T150405.000000000") + "-" + id()
		c.Header("X-Request-Id", requestID)
		c.Next()
		var userID, keyID string
		if identity := a.id(c); identity != nil {
			userID, keyID = identity.User.ID, identity.Key.ID
		}
		path := c.FullPath()
		if path == "" {
			path = "unmatched"
		}
		errorCode := c.GetString("tenant-error-code")
		if errorCode == "" && c.Writer.Status() >= 400 {
			errorCode = fmt.Sprintf("http_%d", c.Writer.Status())
		}
		_ = a.Store.RecordRequest(RequestLog{
			ID: requestID, At: start.Format(time.RFC3339Nano),
			UserID: userID, KeyID: keyID,
			Method: c.Request.Method, Path: path, Status: c.Writer.Status(),
			DurationMS: time.Since(start).Milliseconds(),
			JobID:      c.GetString("tenant-job-id"), ModelID: c.GetString("tenant-model-id"), ErrorCode: errorCode,
		})
	}
}

type Result struct {
	Data          json.RawMessage
	Units         int64
	UpstreamJobID string
}

// PauseSchedulingIfIdle prevents new claims while the core is replaced.
func (a *API) PauseSchedulingIfIdle() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.schedulingPaused || len(a.workers) > 0 {
		return false
	}
	a.schedulingPaused = true
	return true
}

func (a *API) ResumeScheduling() {
	a.mu.Lock()
	a.schedulingPaused = false
	a.mu.Unlock()
	a.Schedule()
}

const tenantExecutionTimeout = 10 * time.Minute

func (a *API) Schedule() {
	if a.Executor == nil {
		return
	}
	for n := 0; n < 32; n++ {
		select {
		case <-a.stopCh:
			return
		default:
		}
		a.mu.Lock()
		if a.schedulingPaused {
			a.mu.Unlock()
			return
		}
		job, e := a.Store.Claim()
		if e != nil || job == nil {
			a.mu.Unlock()
			return
		}
		a.workers[job.ID] = struct{}{}
		a.mu.Unlock()
		go func(j Job) {
			defer func() { a.mu.Lock(); delete(a.workers, j.ID); a.mu.Unlock(); a.Schedule() }()
			ctx, cancel := context.WithTimeout(context.Background(), jobTimeout(j))
			defer cancel()
			raw, units, upstreamID, e := a.Executor(ctx, j)
			if e != nil {
				if errors.Is(e, ErrTerminalUpstreamFailure) {
					_ = a.Store.Finish(j.ID, "failed", nil, 0, upstreamID, e.Error())
					return
				}
				_ = a.Store.Finish(j.ID, "unknown", nil, 0, upstreamID, "Không xác định được kết quả upstream; cần đối soát.")
				return
			}
			if units < 1 {
				_ = a.Store.Finish(j.ID, "unknown", raw, 0, upstreamID, "Upstream không cung cấp usage hợp lệ.")
				return
			}
			_ = a.Store.Finish(j.ID, "completed", raw, units, upstreamID, "")
		}(*job)
	}
}
func (a *API) Start() {
	_ = a.Store.RestoreInterrupted()
	cleanup := func() {
		if err := a.Store.PruneTasks(time.Now().UTC(), TaskStorageLimit); err != nil {
			log.WithError(err).Warn("tenant task cleanup failed")
		}
		if err := a.Store.PruneMedia(time.Now().UTC(), MediaStorageLimit); err != nil {
			log.WithError(err).Warn("tenant media cleanup failed")
		}
	}
	cleanup()
	go func() {
		ticker := time.NewTicker(time.Millisecond * 300)
		defer ticker.Stop()
		projectTicker := time.NewTicker(2 * time.Second)
		defer projectTicker.Stop()
		retentionTicker := time.NewTicker(time.Minute)
		defer retentionTicker.Stop()
		for {
			select {
			case <-a.stopCh:
				return
			case now := <-projectTicker.C:
				a.tickProjects(now.UTC())
			case <-retentionTicker.C:
				cleanup()
			case <-ticker.C:
				a.Schedule()
			}
		}
	}()
}

// Stop stops the scheduler without cancelling or re-submitting in-flight upstream jobs.
// Their persisted state is reconciled safely during the next startup.
func (a *API) Stop() {
	a.stopOnce.Do(func() { close(a.stopCh) })
}
func publicJob(j Job) gin.H {
	// Do not expose raw prompt, provider credentials, snapshot or idempotency hash.
	return gin.H{"id": j.ID, "model": j.ModelID, "type": j.Kind, "action": j.Action, "status": j.Status,
		"archive_expired": j.ArchiveExpired, "created_at": j.CreatedAt, "updated_at": j.UpdatedAt, "output": json.RawMessage(j.Output), "error": j.Error,
		"reserved_credits": j.Reserved, "charged_credits": j.Charged, "pricing_unit": j.PriceUnit, "billed_units": j.BilledUnits}
}
func publicJobs(js []Job) []gin.H {
	result := make([]gin.H, 0, len(js))
	for _, j := range js {
		result = append(result, publicJob(j))
	}
	return result
}
func (a *API) Health() gin.H { return gin.H{"status": "ok", "mode": "native-cli", "api": "/v1/tenant"} }
func (a *API) ExecPlaceholder(ctx context.Context, j Job) (json.RawMessage, int64, string, error) {
	return nil, 0, "", fmt.Errorf("no upstream executor installed")
}
