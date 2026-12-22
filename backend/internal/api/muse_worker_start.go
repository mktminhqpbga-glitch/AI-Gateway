package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

type museWorkerStartup struct {
	mu     sync.Mutex
	done   chan struct{}
	login  bool
	failed bool
}

func (a *museWorkerStartup) progress(login bool) (starting, failed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.done != nil && login {
		a.login = true
	}
	return a.done != nil, a.failed
}

func (a *museWorkerStartup) finish(failed bool) {
	close(a.done)
	a.done, a.login, a.failed = nil, false, failed
}

func (s *Server) museWorkerStateDir() string {
	config := s.configFilePath
	if resolved, err := filepath.EvalSymlinks(config); err == nil {
		config = resolved
	}
	return filepath.Join(filepath.Dir(config), "muse-video")
}

func museWorkerPort(state string) string {
	path := filepath.Join(state, "plugin.port")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 6 {
		return ""
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	value := strings.TrimSpace(string(contents))
	port, err := strconv.ParseUint(value, 10, 16)
	if err != nil || port == 0 {
		return ""
	}
	return strconv.FormatUint(port, 10)
}

func museWorkerHasDesktop() bool {
	return runtime.GOOS == "darwin" || os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func (s *Server) museWorkerLauncher() string {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" ||
		os.Getenv("MUSE_VIDEO_PLUGIN_URL") != "" || os.Getenv("MUSE_VIDEO_PLUGIN_TOKEN") != "" || s.configFilePath == "" {
		return ""
	}
	if info, err := os.Stat(s.configFilePath); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	const launcher = "plugins/muse-video/start.py"
	executable, _ := os.Executable()
	for _, root := range []string{filepath.Dir(executable), filepath.Dir(s.museWorkerStateDir()), s.currentPath} {
		if root == "" || root == "." {
			continue
		}
		absolute, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		for dir := absolute; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			path := filepath.Join(dir, launcher)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

func museWorkerPython() (string, error) {
	if runtime.GOOS == "darwin" {
		for _, path := range []string{
			"/Library/Frameworks/Python.framework/Versions/Current/bin/python3",
			"/opt/homebrew/bin/python3",
			"/usr/local/bin/python3",
		} {
			if executable, err := exec.LookPath(path); err == nil {
				return executable, nil
			}
		}
	}
	return exec.LookPath("python3")
}

func (s *Server) resumeMuseWorker() {
	if s.configFilePath == "" || museWorkerPort(s.museWorkerStateDir()) == "" {
		return
	}
	if launcher := s.museWorkerLauncher(); launcher != "" {
		s.startMuseWorker(launcher, false)
	}
}

func (s *Server) startMuseWorker(launcher string, login bool) <-chan struct{} {
	a := &s.museWorker
	a.mu.Lock()
	a.login = a.login || login
	if a.done != nil {
		done := a.done
		a.mu.Unlock()
		return done
	}
	done := make(chan struct{})
	a.done, a.failed = done, false
	a.mu.Unlock()
	go func() {
		if err := s.runMuseWorker(launcher); err != nil {
			log.WithError(err).Warn("Could not start the Muse Video worker; see muse-video/worker-start.log beside the Gateway config")
			a.mu.Lock()
			a.finish(true)
			a.mu.Unlock()
		}
	}()
	return done
}

func (s *Server) museWorkerForJob(ctx context.Context) *museVideoPlugin {
	plugin := s.tenantMuseVideoPlugin()
	if plugin == nil || museWorkerPort(s.museWorkerStateDir()) == "" {
		return plugin
	}
	launcher := s.museWorkerLauncher()
	if launcher == "" {
		return plugin
	}
	if _, _, ok := requestMuseLogin(ctx, plugin, http.MethodGet); ok {
		return plugin
	}
	select {
	case <-ctx.Done():
		return nil
	case <-s.startMuseWorker(launcher, false):
	}
	plugin = s.tenantMuseVideoPlugin()
	if _, _, ok := requestMuseLogin(ctx, plugin, http.MethodGet); !ok {
		return nil
	}
	return plugin
}

// completeMuseWorkerStart hands any requested login to the worker before making
// the regular management status visible again.
func (s *Server) completeMuseWorkerStart(ctx context.Context) (reachable, done bool) {
	plugin := s.configuredMuseVideoPlugin()
	status, _, ok := requestMuseLogin(ctx, plugin, http.MethodGet)
	if !ok {
		return false, false
	}
	a := &s.museWorker
	a.mu.Lock()
	if !a.login {
		a.finish(false)
		a.mu.Unlock()
		return true, true
	}
	a.mu.Unlock()
	if status.State == "verifying" {
		return true, false
	}
	status, _, ok = requestMuseLogin(ctx, plugin, http.MethodPost)
	if !ok || status.State == "verifying" {
		return true, false
	}
	a.mu.Lock()
	a.finish(false)
	a.mu.Unlock()
	return true, true
}

func (s *Server) runMuseWorker(launcher string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	reachable, done := s.completeMuseWorkerStart(ctx)
	if done {
		return nil
	}
	var cmd *exec.Cmd
	var exited <-chan error
	if !reachable {
		var err error
		cmd, exited, err = s.launchMuseWorker(launcher)
		if err != nil {
			return err
		}
	}
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if cmd != nil {
				_ = cmd.Process.Kill()
			}
			return ctx.Err()
		case err := <-exited:
			if _, complete := s.completeMuseWorkerStart(ctx); complete {
				return nil
			}
			if err == nil {
				err = errors.New("Muse Video worker exited before it was ready")
			}
			return err
		case <-ticker.C:
			if _, complete := s.completeMuseWorkerStart(ctx); complete {
				return nil
			}
		}
	}
}

func (s *Server) launchMuseWorker(launcher string) (*exec.Cmd, <-chan error, error) {
	python, err := museWorkerPython()
	if err != nil {
		return nil, nil, err
	}
	config, err := filepath.Abs(s.configFilePath)
	if err != nil {
		return nil, nil, err
	}
	state := s.museWorkerStateDir()
	if err := os.MkdirAll(state, 0700); err != nil {
		return nil, nil, err
	}
	output, err := os.OpenFile(filepath.Join(state, "worker-start.log"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.Command(python, "-B", launcher, config, "--managed")
	cmd.Stdout, cmd.Stderr = output, output
	err = cmd.Start()
	_ = output.Close()
	if err != nil {
		return nil, nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return cmd, exited, nil
}
