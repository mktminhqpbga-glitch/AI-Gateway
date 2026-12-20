// Package musedirect runs the embedded Muse client once per claimed tenant job.
// The child has no listener, inherited Gateway environment or persistent profile.
package musedirect

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
)

//go:embed worker/*.ts worker/gateway/*.ts worker/LICENSE
var scripts embed.FS

type account struct {
	ID       string `json:"id"`
	KeyID    string `json:"key_id"`
	Cookie   string `json:"cookie"`
	Proxy    string `json:"proxy"`
	Daily    int    `json:"daily_limit"`
	Disabled bool   `json:"disabled"`
}
type Client struct {
	bun      string
	accounts map[string]account
}
type attachment struct {
	Path string `json:"path"`
	MIME string `json:"mime"`
}
type request struct {
	Cookie  string       `json:"cookie"`
	Proxy   string       `json:"proxy"`
	Session string       `json:"session"`
	Fresh   bool         `json:"fresh"`
	Kind    string       `json:"kind"`
	Prompt  string       `json:"prompt"`
	Files   []attachment `json:"files"`
}
type result struct {
	State string `json:"state"`
	Text  string `json:"text"`
}

var invalidConfig = errors.New("cấu hình Muse HTTP không hợp lệ")
var accountID = regexp.MustCompile("^[a-z][a-z0-9-]{1,63}$")
var keyID = regexp.MustCompile("^[0-9a-f]{32}$")

func Load(path string, store *tenantcli.Store) (*Client, error) {
	if path == "" {
		return nil, nil
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 1<<20 {
		return nil, invalidConfig
	}
	raw, err := os.ReadFile(path)
	var accounts []account
	if err != nil || json.Unmarshal(raw, &accounts) != nil || len(accounts) > 64 {
		return nil, invalidConfig
	}
	bun, err := exec.LookPath("bun")
	if err != nil || !filepath.IsAbs(bun) {
		return nil, errors.New("thiếu Bun trong PATH")
	}
	c := &Client{bun: bun, accounts: map[string]account{}}
	var public []tenantcli.MuseAccount
	cookies := map[string]bool{}
	for _, a := range accounts {
		if a.Disabled {
			continue
		}
		if !accountID.MatchString(a.ID) || !keyID.MatchString(a.KeyID) || a.Daily < 1 || a.Daily > 1000000 || a.Cookie == "" || strings.ContainsAny(a.Cookie, "\r\n") || cookies[a.Cookie] || c.accounts[a.ID].ID != "" {
			return nil, invalidConfig
		}
		if a.Proxy != "" {
			u, err := url.Parse(a.Proxy)
			if err != nil || u.Scheme != "http" || u.Hostname() == "" || u.Port() == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
				return nil, invalidConfig
			}
		}
		cookies[a.Cookie] = true
		c.accounts[a.ID] = a
		public = append(public, tenantcli.MuseAccount{ID: a.ID, KeyID: a.KeyID, Daily: a.Daily, ProxyEnabled: a.Proxy != ""})
	}
	store.MuseAccounts = public
	return c, nil
}

func (c *Client) invoke(ctx context.Context, dir string, req request) (result, error) {
	var r result
	tree, err := fs.Sub(scripts, "worker")
	if err != nil {
		return r, err
	}
	if err = os.CopyFS(dir, tree); err != nil {
		return r, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return r, err
	}
	cmd := exec.CommandContext(ctx, c.bun, "--no-env-file", "run.ts")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "BUN_CONFIG_NO_INSTALL=1"}
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.Output()
	if err != nil || len(out) > 10<<20 || json.Unmarshal(out, &r) != nil {
		return result{}, errors.New("Muse HTTP chưa xác định kết quả")
	}
	return r, nil
}

func promptFor(j tenantcli.Job) (string, []string, error) {
	var p struct {
		Prompt     string                           `json:"prompt"`
		Messages   []struct{ Role, Content string } `json:"messages"`
		References []string                         `json:"references"`
		Source     string                           `json:"source_media_id"`
		Seconds    any                              `json:"seconds"`
		Aspect     string                           `json:"aspect_ratio"`
		Resolution string                           `json:"resolution"`
	}
	if json.Unmarshal(j.Input, &p) != nil {
		return "", nil, tenantcli.ErrInvalid
	}
	prompt := strings.TrimSpace(p.Prompt)
	if j.Kind == "text" {
		for _, m := range p.Messages {
			prompt += m.Role + ": " + m.Content + "\n"
		}
		return strings.TrimSpace(prompt), nil, nil
	}
	instruction := "Tạo một ảnh mới"
	if j.Action == "edit" {
		instruction = "Chỉnh sửa ảnh tham chiếu 1"
	}
	switch j.Snapshot.UpstreamModel {
	case "muse-http-video":
		instruction = "Tạo một video MP4 mới"
	case "muse-http-video-edit":
		instruction = "Chỉnh sửa video MP4 đính kèm, xuất video hoàn chỉnh"
	case "muse-http-video-extend":
		instruction = "Kéo dài video MP4 đính kèm, giữ phần gốc và nối tiếp chuyển động, xuất video hoàn chỉnh"
	}
	instruction += ". Chỉ dùng tệp của lượt này. Trả về tệp kết quả. "
	for i := range p.References {
		instruction += fmt.Sprintf("Ảnh tham chiếu %d là ảnh đính kèm thứ %d. ", i+1, i+1)
	}
	if p.Source != "" {
		p.References = append(p.References, p.Source)
	}
	if p.Seconds != nil {
		instruction += fmt.Sprintf("Thời lượng yêu cầu %v giây. ", p.Seconds)
	}
	if p.Aspect != "" {
		instruction += "Tỷ lệ " + p.Aspect + ". "
	}
	if p.Resolution != "" {
		instruction += "Độ phân giải " + p.Resolution + ". "
	}
	return instruction + "\n" + prompt, p.References, nil
}

func (c *Client) Execute(ctx context.Context, s *tenantcli.Store, j tenantcli.Job) (json.RawMessage, int64, string, error) {
	id := j.UpstreamJobID
	unknown := errors.New("cần đối soát phiên Muse")
	if c == nil || id == "" {
		return nil, 0, id, unknown
	}
	a, ok := c.accounts[j.UpstreamAuthID]
	if !ok || j.KeyID != a.KeyID {
		return nil, 0, id, unknown
	}
	prompt, refs, err := promptFor(j)
	if err != nil {
		return nil, 0, id, err
	}
	req := request{a.Cookie, a.Proxy, id, j.MuseNewTurn, j.Kind, prompt, []attachment{}}
	if j.MuseNewTurn {
		for _, ref := range refs {
			m, f, err := s.GetMedia(j.UserID, j.KeyID, ref)
			if err != nil {
				return nil, 0, id, fmt.Errorf("%w: thiếu tệp tham chiếu", tenantcli.ErrTerminalUpstreamFailure)
			}
			path, err := filepath.Abs(f.Name())
			f.Close()
			if err != nil {
				return nil, 0, id, err
			}
			req.Files = append(req.Files, attachment{path, m.MIME})
		}
	}
	dir, err := os.MkdirTemp("", "gateway-muse-*")
	if err != nil {
		return nil, 0, id, err
	}
	defer os.RemoveAll(dir)
	r, err := c.invoke(ctx, dir, req)
	if err != nil {
		return nil, 0, id, err
	}
	switch r.State {
	case "not_sent", "failed", "no_media":
		return nil, 0, id, fmt.Errorf("%w: Muse %s", tenantcli.ErrTerminalUpstreamFailure, r.State)
	case "completed":
	default:
		return nil, 0, id, unknown
	}
	var data any
	if j.Kind == "text" {
		if r.Text == "" {
			return nil, 0, id, unknown
		}
		data = map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": r.Text}}}}
	} else {
		f, err := os.Open(filepath.Join(dir, "output"))
		if err != nil {
			return nil, 0, id, err
		}
		defer f.Close()
		media, err := s.PutMedia(j.UserID, j.KeyID, j.ID, f, tenantcli.MaxMediaFileSize)
		if err != nil || !strings.HasPrefix(media.MIME, j.Kind+"/") {
			return nil, 0, id, unknown
		}
		out := map[string]string{"media_id": media.ID, "url": "/v1/tenant/media/" + media.ID, "status": "completed"}
		data = out
		if j.Kind == "image" {
			data = map[string]any{"data": []any{out}, "media_id": media.ID, "url": out["url"]}
		}
	}
	raw, err := json.Marshal(data)
	return raw, 1, id, err
}
