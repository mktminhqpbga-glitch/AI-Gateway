#!/usr/bin/env bash
# Run AI-Gateway on macOS or Linux and apply updates requested in the panel.
set -euo pipefail
umask 077

default_branch=
if [[ $# == 0 ]]; then
  root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
  set -- "$root" "$root/runtime/update-tools" "$root/runtime" "$root/runtime/config.yaml"
  default_branch=work
elif [[ $# != 4 ]]; then
  echo 'Usage: cloud-supervise.sh [REPO TOOLS_DIR RUNTIME_DIR CONFIG_FILE]' >&2
  exit 2
fi
if ! command -v python3 >/dev/null || [[ ! -f "$4" ]]; then
  echo 'Python 3 and the existing AI-Gateway config file are required.' >&2
  exit 2
fi
mkdir -p "$2"
repo=$(cd "$1" && pwd -P)
tools_dir=$(cd "$2" && pwd -P)
runtime=$(cd "$3" && pwd -P)
config=$(python3 -c 'from pathlib import Path; import sys; print(Path(sys.argv[1]).resolve())' "$4")
origin=https://github.com/mktminhqpbga-glitch/AI-Gateway.git
branch=${AI_GATEWAY_UPDATE_BRANCH:-$default_branch}
if [[ -z "$branch" ]]; then
  branch=$(git -C "$repo" symbolic-ref --quiet --short HEAD) || branch=main
fi
ref="refs/heads/$branch"
if [[ ! "$branch" =~ ^[A-Za-z0-9][A-Za-z0-9._/-]*$ ]] || ! git check-ref-format "$ref"; then
  printf 'Invalid AI-Gateway update branch: %s\n' "$branch" >&2
  exit 2
fi
port=${AI_GATEWAY_UPDATE_PORT:-8317}
if [[ ! "$port" =~ ^[1-9][0-9]{0,4}$ ]] || ((port > 65535)); then
  printf 'Invalid AI-Gateway runtime port: %s\n' "$port" >&2
  exit 2
fi
base_url="http://127.0.0.1:$port"
export PATH="$tools_dir/bin:${BUN_INSTALL:-$HOME/.bun}/bin:$PATH"
if ! command -v bun >/dev/null 2>&1; then
  echo 'Bun is required for building AI-Gateway. Install it or set BUN_INSTALL.' >&2
  exit 2
fi
export GOTOOLCHAIN=local GOMODCACHE="$tools_dir/go-mod" GOCACHE="$tools_dir/go-cache" GOPATH="$tools_dir/go-work"
export BUN_INSTALL_CACHE_DIR="$tools_dir/bun-cache" XDG_CONFIG_HOME="$tools_dir/bun-config"
export AI_GATEWAY_UPDATE_DIR="$runtime/update"
if [[ -z "${MANAGEMENT_PASSWORD:-}" && -s "$runtime/management-key.txt" ]]; then
  MANAGEMENT_PASSWORD=$(<"$runtime/management-key.txt")
  export MANAGEMENT_PASSWORD
fi
install -d -m 700 "$AI_GATEWAY_UPDATE_DIR"
exec 9>"$AI_GATEWAY_UPDATE_DIR/lock"
if ! python3 -c 'import fcntl; fcntl.flock(9, fcntl.LOCK_EX | fcntl.LOCK_NB)' 9>&9; then
  echo 'Another AI-Gateway supervisor already owns this runtime.' >&2
  exit 1
fi
rm -f "$AI_GATEWAY_UPDATE_DIR/request"
current=
latest=
binary=
panel=
child=
active_stage=
stage=
state=idle
reason=
if [[ -f "$AI_GATEWAY_UPDATE_DIR/active" ]]; then
  read -r recorded_commit recorded_stage < "$AI_GATEWAY_UPDATE_DIR/active"
  if [[ "$recorded_commit" =~ ^[a-f0-9]{40}$ && "$recorded_stage" =~ ^candidate\.[A-Za-z0-9]+$ &&
    -x "$runtime/$recorded_stage/cli-proxy-api" && -s "$runtime/$recorded_stage/dist/index.html" ]]; then
    current=$recorded_commit
    active_stage="$runtime/$recorded_stage"
    binary="$active_stage/cli-proxy-api"
    panel="$active_stage/dist/index.html"
  fi
fi

publish() {
  printf '{"current":"%s","latest":"%s","state":"%s","branch":"%s","reason":"%s"}\n' \
    "$current" "$latest" "$state" "$branch" "$reason" > "$AI_GATEWAY_UPDATE_DIR/status.tmp"
  mv "$AI_GATEWAY_UPDATE_DIR/status.tmp" "$AI_GATEWAY_UPDATE_DIR/status.json"
}

stop_child() {
  if [[ -n "$child" ]]; then
    kill -TERM "$child" 2>/dev/null || true
    wait "$child" 2>/dev/null || true
    child=
  fi
}
trap 'exit 0' INT TERM
trap 'stop_child; rm -f "$AI_GATEWAY_UPDATE_DIR/status.json" "$AI_GATEWAY_UPDATE_DIR/request"' EXIT

start_child() {
  local executable=$1 html=$2 managed_html
  managed_html="${html%/*}/management.html"
  install -m 600 "$html" "$managed_html" || return 1
  (cd "$runtime" && exec env MANAGEMENT_STATIC_PATH="$managed_html" "$executable" -config "$config") 9>&- &
  child=$!
  for ((attempt=0; attempt<40; attempt++)); do
    kill -0 "$child" 2>/dev/null || return 1
    if curl -fsS --max-time 1 "$base_url/healthz" >/dev/null 2>&1 &&
      MANAGEMENT_STATIC_PATH="$managed_html" curl -fsS --max-time 2 "$base_url/management.html" | cmp -s "$html" -; then
      return 0
    fi
    sleep 0.25
  done
  return 1
}

with_deadline() {
  python3 - "$@" <<'PY'
import os, signal, subprocess, sys
child = subprocess.Popen(sys.argv[2:], start_new_session=True, stdin=subprocess.DEVNULL)
try:
    sys.exit(child.wait(timeout=int(sys.argv[1])))
except subprocess.TimeoutExpired:
    try:
        os.killpg(child.pid, signal.SIGKILL)
    except ProcessLookupError:
        pass
    child.wait()
    sys.exit(124)
PY
}

remote_tip() {
  local target
  target=$(with_deadline 15 git -C "$repo" ls-remote --exit-code "$origin" "$ref" | cut -f1) || return 1
  [[ "$target" =~ ^[a-f0-9]{40}$ ]] || return 1
  printf '%s\n' "$target"
}

fetch_target() {
  local target=$1
  if ! git -C "$repo" cat-file -e "$target^{commit}" 2>/dev/null; then
    with_deadline 30 git -C "$repo" fetch --quiet --no-tags --no-write-fetch-head "$origin" "$ref" \
      > "$AI_GATEWAY_UPDATE_DIR/source.log" 2>&1 || return 1
  fi
  git -C "$repo" cat-file -e "$target^{commit}" 2>/dev/null
}

refresh_latest() {
  local target
  latest=
  if ! target=$(remote_tip) || ! fetch_target "$target"; then
    state=blocked
    reason=source_unavailable
  elif git -C "$repo" merge-base --is-ancestor "$target" "$current"; then
    # A locally deployed commit may be newer than the remote branch.
    latest=$current
    if [[ "$state" == blocked ]]; then
      state=idle
      reason=
    fi
  elif ! git -C "$repo" merge-base --is-ancestor "$current" "$target"; then
    state=blocked
    reason=non_fast_forward
  else
    latest=$target
    if [[ "$state" == blocked ]]; then
      state=idle
      reason=
    fi
  fi
  publish
}

go_version_at_least() {
  python3 - "$1" "$2" <<'PY'
import re
import sys

def version(value):
    match = re.fullmatch(r"(?:go)?(\d+(?:\.\d+){1,2})", value)
    if not match:
        return None
    parts = [int(part) for part in match.group(1).split(".")]
    return tuple((parts + [0, 0, 0])[:3])

installed = version(sys.argv[1])
required = version(sys.argv[2])
sys.exit(0 if installed is not None and required is not None and installed >= required else 1)
PY
}

build_candidate() {
  local target=$1 required_go go_command= candidate_go candidate_version installed_go build_date
  if [[ "$(remote_tip)" != "$target" ]]; then
    printf 'Branch %s advanced after the update check. Check for updates again.\n' "$branch" >&2
    return 1
  fi
  if [[ -n "$current" ]] && ! git -C "$repo" merge-base --is-ancestor "$current" "$target"; then
    echo 'The requested commit could not be verified as a descendant of the running commit.' >&2
    return 1
  fi
  git -C "$repo" archive "$target" | tar -xf - -C "$stage" || return 1

  required_go=$(awk '$1 == "go" && $2 ~ /^[0-9]+\.[0-9]+(\.[0-9]+)?$/ { print $2; exit }' "$stage/backend/go.mod") || return 1
  if [[ -n "$required_go" ]]; then
    for candidate_go in "$tools_dir/go$required_go/bin/go" "$tools_dir/go-$required_go/go/bin/go"; do
      if [[ -x "$candidate_go" ]]; then
        go_command=$candidate_go
        break
      fi
    done
  fi

  # A newer locally installed Go patch release can build a module with an older go directive.
  if [[ -z "$go_command" && -n "$required_go" ]]; then
    for candidate_go in "$tools_dir"/go-*/go/bin/go "$tools_dir"/go*/bin/go; do
      [[ -x "$candidate_go" ]] || continue
      candidate_version=$(cd "$stage/backend" && "$candidate_go" env GOVERSION) || continue
      if go_version_at_least "$candidate_version" "$required_go"; then
        go_command=$candidate_go
        break
      fi
    done
  fi

  if [[ -z "$go_command" ]]; then
    go_command=$(command -v go) || {
      printf 'Go toolchain %s is required to build %s, but no Go executable is available.\n' \
        "${required_go:-from backend/go.mod}" "$target" >&2
      return 1
    }
  fi
  if ! installed_go=$(cd "$stage/backend" && "$go_command" env GOVERSION) ||
    [[ "$installed_go" != go[0-9]* ]] ||
    { [[ -n "$required_go" ]] && ! go_version_at_least "$installed_go" "$required_go"; }; then
    printf 'Go toolchain %s is required to build %s. Could not use %s (%s).\n' \
      "${required_go:-from backend/go.mod}" "$target" "$go_command" "${installed_go:-unavailable}" >&2
    return 1
  fi

  printf 'Building frontend for %s.\n' "$target"
  (cd "$stage" && bun install --frozen-lockfile && VERSION="$target" bun run build) || return 1
  build_date=$(date -u +%Y-%m-%dT%H:%M:%SZ) || return 1
  printf 'Building backend with %s.\n' "$installed_go"
  (cd "$stage/backend" &&
    GOPROXY='https://proxy.golang.org|direct' "$go_command" build -buildvcs=false -mod=readonly -p 4 \
      -ldflags "-X main.Version=$branch-${target:0:7} -X main.Commit=$target -X main.BuildDate=$build_date" \
      -o "$stage/cli-proxy-api" ./cmd/server)
}

record_active_stage() {
  local commit=$1
  printf '%s %s\n' "$commit" "${stage##*/}" > "$AI_GATEWAY_UPDATE_DIR/active.tmp"
  mv "$AI_GATEWAY_UPDATE_DIR/active.tmp" "$AI_GATEWAY_UPDATE_DIR/active"
  [[ -z "$active_stage" ]] || rm -rf "$active_stage"
  active_stage=$stage
  binary="$stage/cli-proxy-api"
  panel="$stage/dist/index.html"
  current=$commit
}

# Avoid touching any unowned process already listening on the runtime port.
python3 - "$port" <<'PY'
import socket, sys
with socket.socket() as check:
    check.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    try:
        check.bind(("127.0.0.1", int(sys.argv[1])))
        check.listen(1)
    except OSError as error:
        sys.exit(f"Cannot start AI-Gateway on port {sys.argv[1]}: {error}. Stop the previous service first.")
PY

if [[ -z "$active_stage" ]]; then
  if ! target=$(remote_tip) || ! fetch_target "$target"; then
    printf 'Could not load the AI-Gateway branch %s from GitHub.\n' "$branch" >&2
    exit 1
  fi
  stage=$(mktemp -d "$runtime/candidate.XXXXXX")
  printf 'Building AI-Gateway %s-%s. Build log: %s/build.log\n' "$branch" "${target:0:7}" "$AI_GATEWAY_UPDATE_DIR"
  if ! build_candidate "$target" > "$AI_GATEWAY_UPDATE_DIR/build.log" 2>&1; then
    rm -rf "$stage"
    echo 'Build failed. See the build log above.' >&2
    exit 1
  fi
  state=restarting
  latest=$target
  publish
  if ! start_child "$stage/cli-proxy-api" "$stage/dist/index.html"; then
    stop_child
    rm -rf "$stage"
    echo 'AI-Gateway failed to start. Check the original config and runtime port.' >&2
    exit 1
  fi
  record_active_stage "$target"
  state=idle
else
  publish
  start_child "$binary" "$panel"
fi
publish
next_check=0
while kill -0 "$child" 2>/dev/null; do
  if (( SECONDS >= next_check )); then
    refresh_latest
    next_check=$((SECONDS + 30))
  fi
  if [[ -f "$AI_GATEWAY_UPDATE_DIR/request" ]]; then
    IFS= read -r target < "$AI_GATEWAY_UPDATE_DIR/request"
    if [[ "$state" == blocked ]]; then
      rm -f "$AI_GATEWAY_UPDATE_DIR/request"
      continue
    fi
    if [[ "$target" != "$latest" || "$target" == "$current" || ! "$target" =~ ^[a-f0-9]{40}$ ]] ||
       [[ "$(remote_tip)" != "$target" ]]; then
      rm -f "$AI_GATEWAY_UPDATE_DIR/request"
      refresh_latest
      if [[ "$state" != blocked ]]; then
        state=failed
        reason=target_changed
        publish
      fi
      continue
    fi
    state=building
    reason=
    publish
    stage=$(mktemp -d "$runtime/candidate.XXXXXX")
    if build_candidate "$target" > "$AI_GATEWAY_UPDATE_DIR/build.log" 2>&1; then
      state=restarting
      publish
      stop_child
      if start_child "$stage/cli-proxy-api" "$stage/dist/index.html"; then
        record_active_stage "$target"
        state=idle
      else
        stop_child
        start_child "$binary" "$panel"
        state=failed
        reason=startup_failed
      fi
    else
      state=failed
      reason=build_failed
    fi
    [[ "$stage" == "$active_stage" ]] || rm -rf "$stage"
    publish
    rm -f "$AI_GATEWAY_UPDATE_DIR/request"
  fi
  sleep 1
done
wait "$child"
