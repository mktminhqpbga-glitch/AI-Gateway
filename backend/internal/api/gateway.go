package api

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/coreupdate"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers/openai"
)

const gatewayResponseLimit = 32 * 1024 * 1024

//go:embed gateway_muse/index.html gateway_muse/muse.css gateway_muse/muse.js
var gatewayMuseAssets embed.FS

// Gateway serves the AI-Gateway extensions with a separate CLIProxyAPI core.
type Gateway struct {
	http.Handler
	server *Server
}

type GatewayOptions struct {
	CoreAddress     string
	CoreKey         string
	StateConfigPath string
	MuseVideo       bool
	ConnectionTest  bool
	OfficialUpdates *coreupdate.Manager
}

func NewGateway(options GatewayOptions) (*Gateway, error) {
	core, err := newGatewayCore(options.CoreAddress, options.CoreKey)
	if err != nil {
		return nil, err
	}
	if options.StateConfigPath == "" {
		return nil, errors.New("the Gateway state config path is required")
	}

	if _, err := core.models(context.Background()); err != nil {
		core.transport.CloseIdleConnections()
		return nil, fmt.Errorf("verify CLIProxyAPI before opening tenant state: %w", err)
	}
	core.museVideo = options.MuseVideo

	engine := gin.New()
	engine.Use(gin.Recovery())
	_ = engine.SetTrustedProxies(nil)
	engine.RedirectTrailingSlash = false
	s := &Server{engine: engine, cfg: &config.Config{}, gatewayCore: core, configFilePath: options.StateConfigPath}
	if err := s.setupTenantClientRoutes(); err != nil {
		core.transport.CloseIdleConnections()
		return nil, fmt.Errorf("start Gateway tenant platform: %w", err)
	}
	for _, prefix := range []string{"/v8/management", "/v0/management"} {
		group := engine.Group(prefix, core.requireManagement)
		s.addTenantAdminRoutes(group)
	}
	v8 := engine.Group("/v8/management", core.requireManagement)
	if options.MuseVideo {
		v8.GET("/oauth/muse-video", s.museVideoLogin)
		v8.POST("/oauth/muse-video", s.museVideoLogin)
		v8.GET("/credentials/models", s.museVideoCredentialModels)
		engine.GET("/management/muse", func(c *gin.Context) {
			c.Redirect(http.StatusTemporaryRedirect, "/management/muse/")
		})
		for file, contentType := range map[string]string{
			"":         "text/html; charset=utf-8",
			"muse.css": "text/css; charset=utf-8",
			"muse.js":  "text/javascript; charset=utf-8",
		} {
			engine.GET("/management/muse/"+file, serveGatewayMuse(file, contentType))
		}
	}
	if options.ConnectionTest {
		v8.POST("/server/connection-test", func(c *gin.Context) {
			release, ok := core.activity.enter()
			if !ok {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": errCoreRestarting.Error()})
				return
			}
			defer release()
			s.TestAIConnection(c)
		})
	}
	if options.OfficialUpdates != nil {
		s.registerOfficialUpdate(v8, options.OfficialUpdates)
	}

	proxy := &httputil.ReverseProxy{
		Transport: core.transport,
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(core.address)
			request.SetXForwarded()
			s.prepareMuseCredentialProxy(request)
		},
		ModifyResponse: s.completeMuseCredentialProxy,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"error":{"message":"CLIProxyAPI chưa sẵn sàng"}}`)
		},
	}
	invalidTenantKey := func(c *gin.Context) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "Khóa khách hàng không hợp lệ"}})
	}
	v1 := engine.Group("/v1", s.tenantAPI.StandardAPIKeyGuard())
	v1.GET("/models", invalidTenantKey)
	v1.GET("/models/*model", invalidTenantKey)
	v1.POST("/chat/completions", invalidTenantKey)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestPath := r.URL.Path
		if isManagementPath(path.Clean(requestPath)) && !requestIsLoopback(r) {
			http.Error(w, "Management is available on localhost", http.StatusForbidden)
			return
		}
		if hasRoutePrefix(requestPath, "/v1/tenant") {
			engine.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(bearerSecret(r.Header.Get("Authorization")), "agw_") {
			switch {
			case r.Method == http.MethodGet && hasRoutePrefix(requestPath, "/v1/models"),
				r.Method == http.MethodPost && requestPath == "/v1/chat/completions":
				engine.ServeHTTP(w, r)
			default:
				http.Error(w, "This route is unavailable to tenant keys", http.StatusNotImplemented)
			}
			return
		}

		if hasRoutePrefix(requestPath, "/management/tenants") ||
			hasRoutePrefix(requestPath, "/v8/management/tenants") ||
			hasRoutePrefix(requestPath, "/v0/management/tenants") ||
			options.MuseVideo && (requestPath == "/v8/management/oauth/muse-video" || hasRoutePrefix(requestPath, "/management/muse")) ||
			options.MuseVideo && r.Method == http.MethodGet && requestPath == "/v8/management/credentials/models" && strings.TrimSpace(r.URL.Query().Get("name")) == museVideoCredentialName ||
			options.ConnectionTest && requestPath == "/v8/management/server/connection-test" ||
			options.OfficialUpdates != nil && (requestPath == officialUpdateAPI || hasRoutePrefix(requestPath, officialUpdatePage)) {
			engine.ServeHTTP(w, r)
			return
		}
		release, ok := core.activity.enter()
		if !ok {
			w.Header().Set("Retry-After", "3")
			http.Error(w, "CLIProxyAPI đang khởi động lại", http.StatusServiceUnavailable)
			return
		}
		defer release()
		proxy.ServeHTTP(w, r)
	})
	if options.MuseVideo {
		s.resumeMuseWorker()
	}
	return &Gateway{Handler: handler, server: s}, nil
}

func serveGatewayMuse(file, contentType string) gin.HandlerFunc {
	if file == "" {
		file = "index.html"
	}
	return func(c *gin.Context) {
		data, err := gatewayMuseAssets.ReadFile("gateway_muse/" + file)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.Header("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Referrer-Policy", "no-referrer")
		c.Data(http.StatusOK, contentType, data)
	}
}

func (g *Gateway) Close() error {
	g.server.tenantAPI.Stop()
	g.server.gatewayCore.transport.CloseIdleConnections()
	return g.server.tenantAPI.Store.Close()
}

func hasRoutePrefix(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

func isManagementPath(p string) bool {
	p = strings.ToLower(p)
	return p == "/management.html" || hasRoutePrefix(p, "/management") ||
		hasRoutePrefix(p, "/v0/management") || hasRoutePrefix(p, "/v8/management") ||
		hasRoutePrefix(p, "/v0/resource") || hasRoutePrefix(p, "/v8/resource")
}

func requestIsLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && net.ParseIP(host).IsLoopback()
}

func bearerSecret(header string) string {
	scheme, token, ok := strings.Cut(strings.TrimSpace(header), " ")
	if ok && strings.EqualFold(scheme, "Bearer") {
		return strings.TrimSpace(token)
	}
	return ""
}

type gatewayCore struct {
	activity  coreActivity
	museVideo bool
	address   *url.URL
	key       string
	transport *http.Transport
	client    *http.Client
}

func newGatewayCore(address, key string) (*gatewayCore, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("the CLIProxyAPI address must be http://127.0.0.1:<port>")
	}
	if port, err := strconv.ParseUint(u.Port(), 10, 16); err != nil || port == 0 {
		return nil, errors.New("the CLIProxyAPI port is invalid")
	}
	if key == "" || strings.HasPrefix(key, "agw_") || strings.ContainsAny(key, " \t\r\n") {
		return nil, errors.New("a dedicated CLIProxyAPI bearer key is required")
	}
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   16,
		ExpectContinueTimeout: time.Second,
	}
	return &gatewayCore{
		address: u, key: key, transport: transport,
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (g *gatewayCore) request(ctx context.Context, method, route string, body io.Reader, headers http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, g.address.ResolveReference(&url.URL{Path: route}).String(), body)
	if err != nil {
		return nil, err
	}
	req.Header = headers.Clone()
	return g.client.Do(req)
}

func (g *gatewayCore) execute(ctx context.Context, method, route string, body []byte) ([]byte, int, error) {
	release, ok := g.activity.enter()
	if !ok {
		return nil, http.StatusServiceUnavailable, errCoreRestarting
	}
	defer release()
	headers := http.Header{"Authorization": {"Bearer " + g.key}, "Content-Type": {"application/json"}}
	res, err := g.request(ctx, method, route, bytes.NewReader(body), headers)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, gatewayResponseLimit+1))
	if err != nil {
		return nil, 0, err
	}
	if len(raw) > gatewayResponseLimit {
		return nil, 0, errors.New("CLIProxyAPI response exceeded the Gateway limit")
	}
	return raw, res.StatusCode, nil
}

func (g *gatewayCore) requireManagement(c *gin.Context) {
	release, ok := g.activity.enter()
	if !ok {
		c.Header("Retry-After", "3")
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": errCoreRestarting.Error()})
		return
	}
	defer release()
	headers := make(http.Header)
	for _, name := range []string{"Authorization", "X-Management-Key"} {
		if value := c.GetHeader(name); value != "" {
			headers.Set(name, value)
		}
	}
	if len(headers) == 0 {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Cần khóa quản trị"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	res, err := g.request(ctx, http.MethodGet, "/v8/management/server/server-id", nil, headers)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{"error": "CLIProxyAPI chưa sẵn sàng"})
		return
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		c.AbortWithStatusJSON(res.StatusCode, gin.H{"error": "CLIProxyAPI chưa cấp quyền quản trị"})
	}
}

func (g *gatewayCore) models(ctx context.Context) ([]map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, status, err := g.execute(ctx, http.MethodGet, "/v1/models", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("CLIProxyAPI model catalog HTTP %d", status)
	}
	var models struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &models); err != nil {
		return nil, err
	}
	return models.Data, nil
}

// Methods serve the existing probe interface using only public core routes.
func (g *gatewayCore) ChatCompletions(c *gin.Context) {
	g.forwardProbe(c, "/v1/chat/completions")
}
func (g *gatewayCore) ImagesGenerations(c *gin.Context) {
	g.forwardProbe(c, "/v1/images/generations")
}
func (g *gatewayCore) VideosCreate(c *gin.Context) {
	g.forwardProbe(c, "/openai/v1/videos")
}
func (g *gatewayCore) VideosRetrieve(c *gin.Context) {
	id := c.Param("video_id")
	if id == "" || strings.ContainsAny(id, "/%\\?#") || id == "." || id == ".." {
		c.Status(http.StatusBadGateway)
		return
	}
	g.forwardProbe(c, "/openai/v1/videos/"+id)
}
func (g *gatewayCore) forwardProbe(c *gin.Context, route string) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	raw, status, err := g.execute(c.Request.Context(), c.Request.Method, route, body)
	if err != nil {
		c.Status(http.StatusBadGateway)
		return
	}
	c.Data(status, "application/json", raw)
}

func (s *Server) tenantCoreCatalog(ctx context.Context) ([]map[string]any, error) {
	if s.gatewayCore != nil {
		return s.gatewayCore.models(ctx)
	}
	if s.handlers == nil {
		return nil, errors.New("the CLI model catalog is unavailable")
	}
	return openai.NewOpenAIAPIHandler(s.handlers).Models(), nil
}

func (s *Server) tenantMuseVideoPlugin() *museVideoPlugin {
	if s.gatewayCore != nil && !s.gatewayCore.museVideo {
		return nil
	}
	return s.configuredMuseVideoPlugin()
}
