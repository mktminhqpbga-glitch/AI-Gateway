#!/usr/bin/env bash
# Run the local Cloud deployment and apply explicitly requested source updates.
set -euo pipefail
umask 077

if [[ $# != 4 ]]; then
  echo 'Usage: cloud-supervise.sh REPO TOOLS_DIR RUNTIME_DIR CONFIG_FILE' >&2
  exit 2
fi
repo=$(realpath "$1")
tools_dir=$(realpath "$2")
runtime=$(realpath "$3")
config=$(realpath "$4")
origin=https://github.com/mktminhqpbga-glitch/AI-Gateway.git
export PATH="$tools_dir/bin:$PATH"
export GOTOOLCHAIN=local GOMODCACHE="$tools_dir/go-mod" GOCACHE="$tools_dir/go-cache" GOPATH="$tools_dir/go-work"
export BUN_INSTALL_CACHE_DIR="$tools_dir/bun-cache" XDG_CONFIG_HOME="$tools_dir/bun-config"
export AI_GATEWAY_UPDATE_DIR="$runtime/update"
install -d -m 700 "$AI_GATEWAY_UPDATE_DIR"
exec 9>"$AI_GATEWAY_UPDATE_DIR/lock"
flock -n 9
rm -f "$AI_GATEWAY_UPDATE_DIR/request"
current=$(git -C "$repo" rev-parse HEAD)
latest=
binary="$tools_dir/bin/cli-proxy-api"
panel="$repo/dist/index.html"
child=
active_stage=
stage=
state=idle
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
  printf '{"current":"%s","latest":"%s","state":"%s"}\n' "$current" "$latest" "$state" > "$AI_GATEWAY_UPDATE_DIR/status.tmp"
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
  local executable=$1 html=$2
  install -m 600 "$html" "$runtime/static/management.html" || return 1
  (cd "$runtime" && exec env MANAGEMENT_STATIC_PATH="$runtime/static" "$executable" -config "$config") 9>&- &
  child=$!
  for ((attempt=0; attempt<40; attempt++)); do
    kill -0 "$child" 2>/dev/null || return 1
    if curl -fsS --max-time 1 http://127.0.0.1:8317/healthz >/dev/null 2>&1 &&
      curl -fsS --max-time 2 http://127.0.0.1:8317/management.html | cmp -s "$html" -; then
      return 0
    fi
    sleep 0.25
  done
  return 1
}

build_candidate() {
  local target=$1 required_go go_command=go candidate_go installed_go build_date
  git -C "$repo" fetch --no-tags "$origin" refs/heads/main || return 1
  if [[ "$(git -C "$repo" rev-parse FETCH_HEAD)" != "$target" ]]; then
    echo 'The main branch advanced after the update check. Check for updates again.' >&2
    return 1
  fi
  if ! git -C "$repo" merge-base --is-ancestor "$current" "$target"; then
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
  if ! installed_go=$(cd "$stage/backend" && "$go_command" env GOVERSION) || [[ "$installed_go" != go[0-9]* ]]; then
    printf 'Go toolchain %s is required to build %s. Could not use %s.\n' "${required_go:-from backend/go.mod}" "$target" "$go_command" >&2
    return 1
  fi

  printf 'Building frontend for %s.\n' "$target"
  (cd "$stage" && bun install --frozen-lockfile && VERSION="$target" bun run build) || return 1
  build_date=$(date -u +%Y-%m-%dT%H:%M:%SZ) || return 1
  printf 'Building backend with %s.\n' "$installed_go"
  # The candidate is a Git archive. Stamp the verified commit without inspecting a parent checkout.
  (cd "$stage/backend" &&
    GOPROXY='https://proxy.golang.org|direct' "$go_command" build -buildvcs=false -mod=readonly -p 4 \
      -ldflags "-X main.Version=$target -X main.Commit=$target -X main.BuildDate=$build_date" \
      -o "$stage/cli-proxy-api" ./cmd/server)
}

publish
start_child "$binary" "$panel"
next_check=0
while kill -0 "$child" 2>/dev/null; do
  if (( SECONDS >= next_check )); then
    latest=$(timeout 15s git -C "$repo" ls-remote --exit-code "$origin" refs/heads/main | cut -f1) || latest=
    [[ "$latest" =~ ^[a-f0-9]{40}$ ]] || latest=
    publish
    next_check=$((SECONDS + 30))
  fi
  if [[ -f "$AI_GATEWAY_UPDATE_DIR/request" ]]; then
    IFS= read -r target < "$AI_GATEWAY_UPDATE_DIR/request"
    state=building
    publish
    stage=$(mktemp -d "$runtime/candidate.XXXXXX")
    if [[ "$target" == "$latest" && "$target" != "$current" && "$target" =~ ^[a-f0-9]{40}$ ]] &&
      build_candidate "$target" > "$AI_GATEWAY_UPDATE_DIR/build.log" 2>&1; then
      state=restarting
      publish
      stop_child
      if start_child "$stage/cli-proxy-api" "$stage/dist/index.html"; then
        printf '%s %s\n' "$target" "${stage##*/}" > "$AI_GATEWAY_UPDATE_DIR/active.tmp"
        mv "$AI_GATEWAY_UPDATE_DIR/active.tmp" "$AI_GATEWAY_UPDATE_DIR/active"
        [[ -z "$active_stage" ]] || rm -rf "$active_stage"
        active_stage=$stage
        binary="$stage/cli-proxy-api"
        panel="$stage/dist/index.html"
        current=$target
        state=idle
      else
        stop_child
        start_child "$binary" "$panel"
        state=failed
      fi
    else
      state=failed
    fi
    [[ "$stage" == "$active_stage" ]] || rm -rf "$stage"
    publish
    rm -f "$AI_GATEWAY_UPDATE_DIR/request"
  fi
  sleep 1
done
wait "$child"
