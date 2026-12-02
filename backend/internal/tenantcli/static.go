package tenantcli

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
)

//go:embed static/index.html static/assets/* static/docs/*
var webAssets embed.FS

func (a *API) ServeUI(c *gin.Context) {
	reqPath := strings.TrimPrefix(c.Param("filepath"), "/")
	if reqPath == "" {
		reqPath = "index.html"
	}
	clean := path.Clean(reqPath)
	if clean == "." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "\\") || strings.Contains(clean, "%") {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if clean != "index.html" && !strings.HasPrefix(clean, "assets/") && !strings.HasPrefix(clean, "docs/") {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	bytes, err := fs.ReadFile(webAssets, "static/"+clean)
	if err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	contentType := mime.TypeByExtension(path.Ext(clean))
	if clean == "index.html" {
		contentType = "text/html; charset=utf-8"
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; font-src 'self'; object-src 'none'; frame-ancestors 'none'")
	c.Data(http.StatusOK, contentType, bytes)
}
