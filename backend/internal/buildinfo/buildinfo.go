// Package buildinfo exposes compile-time metadata shared across the server.
package buildinfo

import (
	"regexp"
	"runtime/debug"
)

// The following variables are overridden via ldflags during release builds.
// Defaults cover local development builds.
var (
	// Version is the semantic version or git describe output of the binary.
	Version = "dev"

	// Commit is the git commit SHA baked into the binary.
	Commit = "none"

	// BuildDate records when the binary was built in UTC.
	BuildDate = "unknown"
)

var revisionPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)

// Resolve fills unset linker metadata using Go's embedded VCS information.
// A modified checkout is identified separately from a clean source build.
func Resolve(version, commit string, info *debug.BuildInfo) (string, string) {
	if info == nil {
		return version, commit
	}
	var revision string
	var modified bool
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	if revisionPattern.MatchString(revision) {
		if version == "dev" || version == "" {
			version = "source-" + revision[:7]
			if modified {
				version += "-dirty"
			}
		}
		if commit == "none" || commit == "" {
			commit = revision
		}
	}
	return version, commit
}
