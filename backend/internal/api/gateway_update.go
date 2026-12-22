package api

import (
	"embed"
	"errors"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/coreupdate"
)

const (
	officialUpdateAPI  = "/v8/management/server/official-update"
	officialUpdatePage = "/management/core-update"
)

var errCoreRestarting = errors.New("CLIProxyAPI đang khởi động lại")

//go:embed gateway_update/index.html gateway_update/update.js
var officialUpdateAssets embed.FS

type coreActivity struct {
	mu        sync.Mutex
	requests  int
	exclusive bool
}

func (a *coreActivity) enter() (func(), bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.exclusive {
		return nil, false
	}
	a.requests++
	return func() {
		a.mu.Lock()
		a.requests--
		a.mu.Unlock()
	}, true
}

func (s *Server) tryCoreReplacement() (func(), bool) {
	activity := &s.gatewayCore.activity
	if !s.tenantAPI.PauseSchedulingIfIdle() {
		return nil, false
	}
	activity.mu.Lock()
	if activity.exclusive || activity.requests != 0 {
		activity.mu.Unlock()
		s.tenantAPI.ResumeScheduling()
		return nil, false
	}
	activity.exclusive = true
	activity.mu.Unlock()
	s.gatewayCore.transport.CloseIdleConnections()
	return func() {
		activity.mu.Lock()
		activity.exclusive = false
		activity.mu.Unlock()
		s.tenantAPI.ResumeScheduling()
	}, true
}

func (s *Server) registerOfficialUpdate(admin *gin.RouterGroup, manager *coreupdate.Manager) {
	admin.GET("/server/official-update", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if c.Query("refresh") == "1" {
			status, err := manager.Check(c.Request.Context())
			if err != nil {
				c.JSON(http.StatusBadGateway, gin.H{"error": "Chưa kiểm tra được bản phát hành chính thức trên GitHub"})
				return
			}
			c.JSON(http.StatusOK, status)
			return
		}
		c.JSON(http.StatusOK, manager.Snapshot())
	})
	admin.POST("/server/official-update", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
		var request struct {
			Tag string `json:"tag"`
		}
		if c.ShouldBindJSON(&request) != nil || request.Tag == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Phiên bản cập nhật không hợp lệ"})
			return
		}
		if err := manager.Apply(request.Tag, s.tryCoreReplacement); err != nil {
			if errors.Is(err, coreupdate.ErrBusy) {
				c.JSON(http.StatusConflict, gin.H{"error": "Một tác vụ cập nhật khác đang chạy"})
			} else {
				c.JSON(http.StatusConflict, gin.H{"error": "Hãy kiểm tra bản phát hành mới trước khi cập nhật"})
			}
			return
		}
		c.JSON(http.StatusAccepted, manager.Snapshot())
	})

	s.engine.GET(officialUpdatePage+"/theme.css", serveGatewayMuse("muse.css", "text/css; charset=utf-8"))
	s.engine.GET(officialUpdatePage, func(c *gin.Context) {
		c.Redirect(http.StatusTemporaryRedirect, officialUpdatePage+"/")
	})
	for _, asset := range []struct{ path, file, contentType string }{
		{"/", "index.html", "text/html; charset=utf-8"},
		{"/update.js", "update.js", "text/javascript; charset=utf-8"},
	} {
		s.engine.GET(officialUpdatePage+asset.path, func(c *gin.Context) {
			body, err := officialUpdateAssets.ReadFile("gateway_update/" + asset.file)
			if err != nil {
				c.Status(http.StatusNotFound)
				return
			}
			c.Header("Cache-Control", "no-store")
			c.Header("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
			c.Header("X-Content-Type-Options", "nosniff")
			c.Header("Referrer-Policy", "no-referrer")
			c.Data(http.StatusOK, asset.contentType, body)
		})
	}
}
