//go:build cgo && (linux || darwin || freebsd)

package pluginhost

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestIsolatedPluginRoundTripAndCrash(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("requires python3")
	}
	path := filepath.Join(t.TempDir(), "alpha"+testPluginLibraryExtension())
	buildReloadTestPlugin(t, 2, path)
	host := New()
	loader := isolatedLibraryLoader{}
	alpha, err := loader.Open(pluginFile{ID: "alpha", Path: path, Version: "2"}, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(alpha.Shutdown)
	beta, err := loader.Open(pluginFile{ID: "beta", Path: path, Version: "2"}, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(beta.Shutdown)

	ctx := context.Background()
	callback, err := alpha.Call(ctx, "test.callback", []byte(`{"level":"debug","message":"child callback"}`))
	if err != nil || len(callback) == 0 || isPluginErrorEnvelope(callback) {
		t.Fatalf("host callback returned %q, %v", callback, err)
	}
	if _, err := alpha.Call(ctx, "test.exit", nil); err == nil {
		t.Fatal("expected failed call after one plugin process exits")
	}
	got, err := beta.Call(ctx, "test.marker", nil)
	if err != nil || string(got) != "v2" {
		t.Fatalf("other plugin returned %q, %v", got, err)
	}
	beta.Shutdown()
	select {
	case <-beta.(*isolatedPluginClient).exited:
	case <-time.After(time.Second):
		t.Fatal("plugin process did not exit")
	}
}
