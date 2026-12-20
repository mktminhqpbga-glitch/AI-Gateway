package tenantcli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// An administrator pins endpoints, credentials, tool names and the tenant key.
// Neither arbitrary URLs nor commands can come from a task or a client.
type mcpTarget struct {
	ID       string   `json:"id"`
	Key      string   `json:"key_id"`
	Endpoint string   `json:"endpoint"`
	Token    string   `json:"token"`
	Allow    []string `json:"allow"`
}

func targetsFor(k string) ([]mcpTarget, error) {
	path := os.Getenv("GATEWAY_MCP_FILE")
	if path == "" {
		return nil, nil
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 512000 {
		return nil, ErrForbidden
	}
	data, err := os.ReadFile(path)
	var all []mcpTarget
	if err != nil || json.Unmarshal(data, &all) != nil || len(all) > 100 {
		return nil, ErrInvalid
	}
	var result []mcpTarget
	seen := map[string]bool{}
	for _, t := range all {
		if t.Key != k {
			continue
		}
		u, err := url.Parse(t.Endpoint)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || !validSlug(t.ID) || seen[t.ID] || len(t.Allow) == 0 || len(t.Allow) > 100 {
			return nil, ErrInvalid
		}
		if u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()) {
			return nil, ErrForbidden
		}
		seen[t.ID] = true
		result = append(result, t)
	}
	return result, nil
}

type mcpTransport struct{ t mcpTarget }
type limitedResponse struct {
	io.Reader
	io.Closer
}

func (rt mcpTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.String() != rt.t.Endpoint {
		return nil, ErrForbidden
	}
	r := req.Clone(req.Context())
	if rt.t.Token != "" {
		r.Header.Set("Authorization", "Bearer "+rt.t.Token)
	}
	resp, e := http.DefaultTransport.RoundTrip(r)
	if e == nil {
		resp.Body = limitedResponse{io.LimitReader(resp.Body, 2<<20), resp.Body}
	}
	return resp, e
}
func useMCP(ctx context.Context, t mcpTarget, tool string, args map[string]any) (any, error) {
	if tool != "" && !slices.Contains(t.Allow, tool) {
		return nil, ErrForbidden
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "AI-Gateway", Version: "1.0"}, nil)
	httpClient := &http.Client{Transport: mcpTransport{t}, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: t.Endpoint, HTTPClient: httpClient, MaxRetries: -1, DisableStandaloneSSE: true, MaxEventSize: 1 << 20}, nil)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	if tool == "" {
		items := []gin.H{}
		for item, e := range session.Tools(ctx, nil) {
			if e != nil {
				return nil, e
			}
			if slices.Contains(t.Allow, item.Name) {
				items = append(items, gin.H{"name": item.Name, "description": item.Description, "schema": item.InputSchema})
			}
			if len(items) >= 100 {
				break
			}
		}
		return items, nil
	}
	out, e := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if e != nil {
		return nil, e
	}
	parts := []string{}
	for _, part := range out.Content {
		if v, ok := part.(*mcp.TextContent); ok {
			parts = append(parts, v.Text)
		}
	}
	return gin.H{"failed": out.IsError, "text": strings.Join(parts, "\n"), "structured": out.StructuredContent}, nil
}
func (a *API) toolRoutes(g *gin.RouterGroup) {
	g.GET("/mcp", func(c *gin.Context) {
		targets, e := targetsFor(a.id(c).Key.ID)
		if e != nil {
			sendError(c, e)
			return
		}
		ids := []string{}
		for _, t := range targets {
			ids = append(ids, t.ID)
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"data": ids})
	})
	g.POST("/mcp/:server", func(c *gin.Context) {
		if !a.rateLimit(c) {
			return
		}
		var body struct {
			Tool      string         `json:"tool"`
			Arguments map[string]any `json:"arguments"`
			Approved  bool           `json:"approved"`
		}
		if !boundedBodyJSON(c, &body, 64000) {
			return
		}
		if body.Tool != "" && (!body.Approved || body.Arguments == nil) {
			sendError(c, ErrForbidden)
			return
		}
		targets, e := targetsFor(a.id(c).Key.ID)
		if e != nil {
			sendError(c, e)
			return
		}
		for _, t := range targets {
			if t.ID != c.Param("server") {
				continue
			}
			ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
			defer cancel()
			out, err := useMCP(ctx, t, body.Tool, body.Arguments)
			if errors.Is(err, ErrForbidden) {
				sendError(c, ErrForbidden)
				return
			}
			if err != nil {
				c.JSON(502, gin.H{"error": "MCP không phản hồi. Kiểm tra trước khi thử lại."})
				return
			}
			c.Header("Cache-Control", "no-store")
			c.JSON(200, gin.H{"data": out})
			return
		}
		sendError(c, ErrNotFound)
	})
}
