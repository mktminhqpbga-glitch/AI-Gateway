package coreupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

type process struct {
	command *exec.Cmd
	done    chan struct{}
}

func launch(binary, configPath string, localModels bool) (*process, error) {
	args := []string{"-config", configPath}
	if localModels {
		args = append(args, "-local-model")
	}
	cmd := exec.Command(binary, args...)
	cmd.Dir = filepath.Dir(configPath)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{command: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

func (p *process) stop() {
	if p == nil {
		return
	}
	select {
	case <-p.done:
		return
	default:
	}
	_ = p.command.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		_ = p.command.Process.Kill()
		<-p.done
	}
}

func (p *process) ready(ctx context.Context, address, key string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-p.done:
			return errors.New("CLIProxyAPI process exited")
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if checkModels(ctx, client, address, key) {
				select {
				case <-p.done:
					return errors.New("CLIProxyAPI process exited")
				default:
					return nil
				}
			}
		}
	}
}

func checkModels(ctx context.Context, client *http.Client, address, key string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/v1/models", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var body struct {
		Data []json.RawMessage `json:"data"`
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(&body) == nil && body.Data != nil
}

func preflight(ctx context.Context, binary string) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	dir, err := os.MkdirTemp("", "ai-gateway-core-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cfg := filepath.Join(dir, "config.yaml")
	const key = "gateway-isolated-probe-key"
	body := fmt.Sprintf("config-version: 8\nserver:\n  host: 127.0.0.1\n  port: %d\nmanagement:\n  disable-control-panel: true\noauth:\n  auth-dir: %q\naccess:\n  api-keys: [%q]\n", port, filepath.Join(dir, "auths"), key)
	if err := os.WriteFile(cfg, []byte(body), 0600); err != nil {
		return err
	}
	p, err := launch(binary, cfg, true)
	if err != nil {
		return err
	}
	defer p.stop()
	return p.ready(ctx, fmt.Sprintf("http://127.0.0.1:%d", port), key)
}
