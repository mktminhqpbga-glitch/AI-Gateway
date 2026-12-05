package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/api/handlers/management"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

const museVideoCredentialName = "muse-web-video"

func museVideoReady(ctx context.Context, plugin *museVideoPlugin) bool {
	status, code, ok := requestMuseLogin(ctx, plugin, http.MethodGet)
	return ok && code == http.StatusOK && status.State == "ready"
}

// The Chromium profile remains in the worker. The credential list exposes a
// read-only connection without putting an account in the text model scheduler.
func (s *Server) museVideoCredential(ctx context.Context) *coreauth.Auth {
	if !museVideoReady(ctx, s.tenantMuseVideoPlugin()) {
		return nil
	}
	return &coreauth.Auth{
		ID:         museVideoCredentialName,
		Provider:   museVideoProvider,
		Label:      "Muse Video",
		Status:     coreauth.StatusActive,
		Attributes: map[string]string{"runtime_only": "true"},
	}
}

func (s *Server) listCredentialsWithMuseVideo(c *gin.Context) {
	if name := strings.TrimSpace(c.Query("name")); name != "" && name != museVideoCredentialName {
		s.mgmt.ListAuthFiles(c)
		return
	}
	c.Header("Cache-Control", "no-store")
	s.mgmt.ListAuthFilesWithRuntime(c, s.museVideoCredential(c.Request.Context()))
}

func (s *Server) credentialModelsWithMuseVideo(c *gin.Context) {
	if strings.TrimSpace(c.Query("name")) != museVideoCredentialName {
		s.mgmt.GetAuthFileModels(c)
		return
	}
	s.museVideoCredentialModels(c)
}

func (s *Server) museVideoCredentialModels(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	models := []gin.H{}
	if museVideoReady(c.Request.Context(), s.tenantMuseVideoPlugin()) {
		models = append(models, gin.H{
			"id": museVideoModel, "display_name": "Muse Video", "owned_by": museVideoProvider, "type": "video",
		})
	}
	c.JSON(http.StatusOK, gin.H{"models": models})
}

type museCredentialListQuery struct{}

func (s *Server) prepareMuseCredentialProxy(req *httputil.ProxyRequest) {
	if req.In.Method != http.MethodGet || req.In.URL.Path != "/v8/management/credentials" ||
		s.tenantMuseVideoPlugin() == nil {
		return
	}
	query := req.In.URL.Query()
	if name := strings.TrimSpace(query.Get("name")); name != "" && name != museVideoCredentialName {
		return
	}
	if !management.UnpageCredentialListQuery(query) {
		return
	}
	req.Out.URL.RawQuery = query.Encode()
	req.Out.Header.Del("Accept-Encoding")
	ctx := context.WithValue(req.Out.Context(), museCredentialListQuery{}, req.In.URL.Query())
	req.Out = req.Out.WithContext(ctx)
}

func (s *Server) completeMuseCredentialProxy(resp *http.Response) error {
	if resp.StatusCode != http.StatusOK || resp.Request == nil {
		return nil
	}
	query, ok := resp.Request.Context().Value(museCredentialListQuery{}).(url.Values)
	if !ok {
		return nil
	}
	ctx := resp.Request.Context()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, gatewayResponseLimit+1))
	_ = resp.Body.Close()
	if err != nil {
		return err
	}
	if len(raw) > gatewayResponseLimit {
		return errors.New("CLIProxyAPI credential list exceeded the Gateway limit")
	}
	merged, err := management.MergeRuntimeCredentialList(raw, query, s.museVideoCredential(ctx))
	if err != nil {
		return err
	}
	resp.Body = io.NopCloser(bytes.NewReader(merged))
	resp.ContentLength = int64(len(merged))
	resp.Header.Del("Content-Length")
	resp.Header.Del("ETag")
	resp.Header.Set("Cache-Control", "no-store")
	return nil
}
