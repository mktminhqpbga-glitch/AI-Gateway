package coreupdate

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestCoreUpdateChecksBusyRunsPreflightAndRollsBack(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("managed core updates require Linux or macOS")
	}
	const initial = "v8.1.14"
	const broken = "v8.1.15"
	const working = "v8.1.16"
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	original := fmt.Sprintf("config-version: 8\nserver:\n  host: 127.0.0.1\n  port: %d\n", port)
	if err := os.WriteFile(configPath, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}

	releases := filepath.Join(dir, "releases")
	buildCoreFixture(t, releases, initial, false)
	buildCoreFixture(t, releases, broken, true)
	buildCoreFixture(t, releases, working, false)
	installer := filepath.Join(dir, "installer.py")
	latest := filepath.Join(dir, "latest")
	if err := os.WriteFile(installer, []byte("from pathlib import Path\nimport sys\nif '--latest-tag' in sys.argv:\n print(Path(__file__).with_name('latest').read_text().strip())\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	options := Options{
		Address: fmt.Sprintf("http://127.0.0.1:%d", port), Key: "local-core-key",
		ConfigPath: configPath, ReleaseDirectory: releases, Installer: installer, InitialTag: initial,
	}
	manager, err := Start(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	duplicate, err := Start(ctx, options)
	if duplicate != nil {
		duplicate.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "another Gateway") {
		t.Fatalf("duplicate owner was not rejected: %v", err)
	}
	setLatest := func(tag string) {
		t.Helper()
		if err := os.WriteFile(latest, []byte(tag), 0600); err != nil {
			t.Fatal(err)
		}
		status, err := manager.Check(ctx)
		if err != nil || status.Latest != tag {
			t.Fatalf("latest = %q, error %v", status.Latest, err)
		}
	}
	assertMarker := func(tag string) {
		t.Helper()
		raw, err := os.ReadFile(configPath + ".gateway-release")
		if err != nil || string(raw) != tag+"\n" {
			t.Fatalf("active marker = %q, error %v", raw, err)
		}
	}

	setLatest(broken)
	if err := manager.Apply(broken, func() (func(), bool) { return nil, false }); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, manager, initial, "failed", "core_busy")
	assertMarker(initial)

	var admissions atomic.Int32
	tryExclusive := func() (func(), bool) {
		admissions.Add(1)
		return func() { admissions.Add(-1) }, true
	}
	if err := manager.Apply(broken, tryExclusive); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, manager, initial, "failed", "rolled_back")
	assertMarker(initial)
	if !checkModels(ctx, http.DefaultClient, options.Address, options.Key) {
		t.Fatal("previous core is not serving after rollback")
	}

	setLatest(working)
	if err := manager.Apply(working, tryExclusive); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, manager, working, "idle", "")
	assertMarker(working)
	if config, err := os.ReadFile(configPath); err != nil || string(config) != original {
		t.Fatal("updater changed runtime config")
	}

	setLatest(initial)
	if err := manager.Apply(initial, tryExclusive); err != ErrUnavailable {
		t.Fatalf("downgrade should be rejected, got %v", err)
	}
	manager.Close()
	manager, err = Start(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if got := manager.Snapshot().Current; got != working {
		t.Fatalf("restart selected %s instead of %s", got, working)
	}
	if admissions.Load() != 0 {
		t.Fatal("core admission remained paused")
	}
}

func waitStatus(t *testing.T, manager *Manager, current, state, reason string) {
	t.Helper()
	for end := time.Now().Add(7 * time.Second); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
		got := manager.Snapshot()
		if got.Current == current && got.State == state && got.Reason == reason {
			return
		}
	}
	t.Fatalf("unexpected update status: %+v", manager.Snapshot())
}

func buildCoreFixture(t *testing.T, directory, tag string, failLive bool) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	arch := runtime.GOARCH
	if arch == "arm64" {
		arch = "aarch64"
	}
	path := filepath.Join(directory, tag, runtime.GOOS+"-"+arch)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	// The fixture uses the test binary as a tiny stand-in for the official core.
	script := fmt.Sprintf("#!/bin/sh\nexport GATEWAY_TEST_CORE_FIXTURE=%t\nexec '%s' -test.run '^TestCoreProcessFixture$' -- \"$@\"\n",
		failLive, strings.ReplaceAll(binary, "'", "'\"'\"'"))
	if err := os.WriteFile(filepath.Join(path, "cli-proxy-api"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestCoreProcessFixture(t *testing.T) {
	testMode := os.Getenv("GATEWAY_TEST_CORE_FIXTURE")
	if testMode == "" {
		return
	}
	var configPath string
	for i, item := range os.Args {
		if item == "-config" && i+1 < len(os.Args) {
			configPath = os.Args[i+1]
		}
	}
	if testMode == "true" && !strings.HasPrefix(filepath.Base(filepath.Dir(configPath)), "ai-gateway-core-probe-") {
		os.Exit(1)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Server struct {
			Port int `yaml:"port"`
		} `yaml:"server"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	handler := http.NewServeMux()
	handler.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
	})
	t.Fatal(http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", cfg.Server.Port), handler))
}
