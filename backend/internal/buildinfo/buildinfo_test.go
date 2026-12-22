package buildinfo

import (
	"runtime/debug"
	"testing"
)

func TestResolveSourceAndReleaseMetadata(t *testing.T) {
	const revision = "88d21a8fa052f251c1c1e45d8c42be1c2e2628aa"
	info := &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: revision},
		{Key: "vcs.modified", Value: "false"},
	}}
	if version, commit := Resolve("dev", "none", info); version != "source-88d21a8" || commit != revision {
		t.Fatalf("unexpected source metadata: %q %q", version, commit)
	}
	info.Settings[1].Value = "true"
	if version, commit := Resolve("dev", "none", info); version != "source-88d21a8-dirty" || commit != revision {
		t.Fatalf("unexpected modified source metadata: %q %q", version, commit)
	}
	if version, commit := Resolve("v8.1.15", "release-revision", info); version != "v8.1.15" || commit != "release-revision" {
		t.Fatalf("overrode release metadata: %q %q", version, commit)
	}
	if version, commit := Resolve("dev", "none", nil); version != "dev" || commit != "none" {
		t.Fatalf("invented unavailable metadata: %q %q", version, commit)
	}
}
