package api

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/musedirect"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
)

// Keep session imports on a local management connection. The client must
// transmit the file directly, without copying its content into app state.
func (s *Server) importMuseAccounts(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	origin := c.GetHeader("Origin")
	u, parseErr := url.Parse(origin)
	if err != nil || !net.ParseIP(host).IsLoopback() || c.GetHeader("X-Forwarded-For") != "" || c.GetHeader("Forwarded") != "" ||
		(origin != "" && (parseErr != nil || !strings.EqualFold(u.Host, c.Request.Host))) ||
		c.ContentType() != "application/json" || s.museDirect == nil {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, musedirect.MaxBytes))
	if err != nil {
		c.AbortWithStatus(http.StatusRequestEntityTooLarge)
		return
	}
	count, err := s.museDirect.Import(s.tenantAPI.Store, c.Param("key"), body)
	switch {
	case errors.Is(err, tenantcli.ErrConflict):
		c.AbortWithStatus(409)
	case errors.Is(err, tenantcli.ErrForbidden):
		c.AbortWithStatus(403)
	case err != nil:
		c.JSON(400, gin.H{"error": err.Error()})
	default:
		c.JSON(201, gin.H{"imported": count})
	}
}
