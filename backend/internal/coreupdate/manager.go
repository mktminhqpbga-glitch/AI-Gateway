// Package coreupdate manages a private, official CLIProxyAPI process.
package coreupdate

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"gopkg.in/yaml.v3"
)

var (
	ErrBusy        = errors.New("a core update is already in progress")
	ErrUnavailable = errors.New("the requested stable release is unavailable")
	stableTag      = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
)

type Options struct {
	Address, Key     string
	ConfigPath       string
	ReleaseDirectory string
	Installer        string
	InitialTag       string
	LocalModels      bool
}

type Status struct {
	Current string `json:"current"`
	Latest  string `json:"latest"`
	State   string `json:"state"`
	Reason  string `json:"reason,omitempty"`
}

type Manager struct {
	options Options
	lock    *flock.Flock
	marker  string
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	status  Status
	child   *process
	closed  bool
	wg      sync.WaitGroup
}

// Start uses the last verified release for this configuration, or InitialTag on the first run.
func Start(ctx context.Context, options Options) (*Manager, error) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return nil, errors.New("official core updates are supported on Linux and macOS")
	}
	for _, value := range []*string{&options.ConfigPath, &options.ReleaseDirectory, &options.Installer} {
		if *value == "" {
			return nil, errors.New("core config, release directory and installer are required")
		}
		absolute, err := filepath.Abs(*value)
		if err != nil {
			return nil, err
		}
		*value = absolute
	}
	resolved, err := filepath.EvalSymlinks(options.ConfigPath)
	if err != nil {
		return nil, err
	}
	options.ConfigPath = resolved
	if options.Key == "" || strings.HasPrefix(options.Key, "agw_") || strings.ContainsAny(options.Key, " \t\r\n") {
		return nil, errors.New("a dedicated CLIProxyAPI key is required")
	}
	if err := validateConfig(options); err != nil {
		return nil, err
	}
	lock := flock.New(options.ConfigPath+".gateway-lock", flock.SetPermissions(0600))
	locked, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !locked {
		return nil, errors.New("another Gateway is managing this CLIProxyAPI configuration")
	}
	parent, cancel := context.WithCancel(ctx)
	m := &Manager{options: options, lock: lock, marker: options.ConfigPath + ".gateway-release", ctx: parent, cancel: cancel}
	version := options.InitialTag
	active, err := os.ReadFile(m.marker)
	switch {
	case err == nil:
		version = strings.TrimSpace(string(active))
	case !errors.Is(err, os.ErrNotExist):
		m.Close()
		return nil, err
	}
	binary, err := m.binary(version)
	if err != nil {
		m.Close()
		return nil, err
	}
	u, _ := url.Parse(options.Address)
	if conn, err := net.DialTimeout("tcp4", u.Host, 200*time.Millisecond); err == nil {
		conn.Close()
		m.Close()
		return nil, errors.New("the private CLIProxyAPI port is already in use")
	}
	m.child, err = launch(binary, options.ConfigPath, options.LocalModels)
	if err == nil {
		err = m.child.ready(m.ctx, options.Address, options.Key)
	}
	if err == nil {
		err = m.saveVersion(version)
	}
	if err != nil {
		m.Close()
		return nil, err
	}
	m.status = Status{Current: version, State: "idle"}
	return m, nil
}

// validateConfig handles the v8 listen fields before launch. The core itself
// owns provider configuration and authentication state.
func validateConfig(options Options) error {
	u, err := url.Parse(options.Address)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("the managed core address must have the form http://127.0.0.1:<port>")
	}
	raw, err := os.ReadFile(options.ConfigPath)
	if err != nil {
		return err
	}
	var cfg struct {
		Version int `yaml:"config-version"`
		Server  struct {
			Host string `yaml:"host"`
			Port int    `yaml:"port"`
			TLS  struct {
				Enable bool `yaml:"enable"`
			} `yaml:"tls"`
		} `yaml:"server"`
	}
	if yaml.Unmarshal(raw, &cfg) != nil || cfg.Version != 8 || cfg.Server.Host != "127.0.0.1" ||
		cfg.Server.Port <= 0 || cfg.Server.Port > 65535 || strconv.Itoa(cfg.Server.Port) != u.Port() || cfg.Server.TLS.Enable {
		return errors.New("the managed core needs a matching loopback HTTP listener in its v8 config")
	}
	return nil
}

func (m *Manager) binary(tag string) (string, error) {
	if !stableTag.MatchString(tag) {
		return "", errors.New("a stable CLIProxyAPI tag such as v8.1.15 is required")
	}
	arch := runtime.GOARCH
	if arch == "arm64" {
		arch = "aarch64"
	}
	path := filepath.Join(m.options.ReleaseDirectory, tag, runtime.GOOS+"-"+arch, "cli-proxy-api")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0100 == 0 {
		return "", fmt.Errorf("install official CLIProxyAPI %s before starting the managed core", tag)
	}
	return path, nil
}

func (m *Manager) saveVersion(tag string) error {
	tmp, err := os.CreateTemp(filepath.Dir(m.marker), ".gateway-release-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(tag + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), m.marker)
}

func (m *Manager) Snapshot() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

func (m *Manager) Check(req context.Context) (Status, error) {
	ctx, cancel := context.WithTimeout(req, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", m.options.Installer, "--latest-tag")
	raw, err := cmd.Output()
	tag := strings.TrimSpace(string(raw))
	if err != nil || !stableTag.MatchString(tag) {
		return m.Snapshot(), ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.Latest = tag
	return m.status, nil
}

func newer(candidate, current string) bool {
	left, right := stableTag.FindStringSubmatch(candidate), stableTag.FindStringSubmatch(current)
	if left == nil || right == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		l, _ := strconv.Atoi(left[i])
		r, _ := strconv.Atoi(right[i])
		if l != r {
			return l > r
		}
	}
	return false
}

// Apply stages the advertised release, then acquires exclusive access to the
// private core for the switch. It never schedules a downgrade.
func (m *Manager) Apply(tag string, tryExclusive func() (release func(), ok bool)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.status.State == "staging" || m.status.State == "restarting" {
		return ErrBusy
	}
	if tag != m.status.Latest || !newer(tag, m.status.Current) {
		return ErrUnavailable
	}
	m.status.State, m.status.Reason = "staging", ""
	m.wg.Add(1)
	go func(previous string) {
		defer m.wg.Done()
		m.update(previous, tag, tryExclusive)
	}(m.status.Current)
	return nil
}

func (m *Manager) update(previous, target string, tryExclusive func() (func(), bool)) {
	ctx, cancel := context.WithTimeout(m.ctx, 3*time.Minute)
	defer cancel()
	setFailed := func(reason string) {
		m.mu.Lock()
		m.status.State, m.status.Reason = "failed", reason
		m.mu.Unlock()
	}
	install := exec.CommandContext(ctx, "python3", m.options.Installer, "--directory", m.options.ReleaseDirectory, "--tag", target)
	if err := install.Run(); err != nil {
		setFailed("install_failed")
		return
	}
	binary, err := m.binary(target)
	if err != nil || preflight(ctx, binary) != nil {
		setFailed("preflight_failed")
		return
	}
	if err := validateConfig(m.options); err != nil {
		setFailed("config_changed")
		return
	}
	previousBinary, err := m.binary(previous)
	if err != nil {
		setFailed("rollback_unavailable")
		return
	}
	release, ok := tryExclusive()
	if !ok {
		setFailed("core_busy")
		return
	}
	defer release()

	m.mu.Lock()
	m.status.State = "restarting"
	m.mu.Unlock()
	m.child.stop()
	m.child, err = launch(binary, m.options.ConfigPath, m.options.LocalModels)
	if err == nil {
		err = m.child.ready(m.ctx, m.options.Address, m.options.Key)
	}
	if err == nil {
		err = m.saveVersion(target)
	}
	if err == nil {
		m.mu.Lock()
		m.status.Current, m.status.State = target, "idle"
		m.mu.Unlock()
		return
	}

	m.child.stop()
	if m.ctx.Err() != nil {
		return
	}
	m.child, err = launch(previousBinary, m.options.ConfigPath, m.options.LocalModels)
	if err == nil {
		err = m.child.ready(m.ctx, m.options.Address, m.options.Key)
	}
	if err != nil {
		m.child.stop()
		setFailed("rollback_failed")
		return
	}
	setFailed("rolled_back")
}

func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	m.child.stop()
	_ = m.lock.Close()
}
