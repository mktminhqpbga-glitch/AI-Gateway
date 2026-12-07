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
branch=${AI_GATEWAY_UPDATE_BRANCH:-main}
ref="refs/heads/$branch"
if [[ ! "$branch" =~ ^[A-Za-z0-9][A-Za-z0-9._/-]*$ ]] || ! git check-ref-format "$ref"; then
  printf 'Invalid AI-Gateway update branch: %s\n' "$branch" >&2
  exit 2
fi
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

refresh_latest() {
  latest=$(timeout 15s git -C "$repo" ls-remote --exit-code "$origin" "$ref" | cut -f1) || latest=
  if [[ ! "$latest" =~ ^[a-f0-9]{40}$ ]]; then
    latest=
    state=blocked
    reason=source_unavailable
  elif ! git -C "$repo" cat-file -e "$latest^{commit}" 2>/dev/null &&
    ! timeout 30s git -C "$repo" fetch --quiet --no-tags --no-write-fetch-head "$origin" "$ref"; then
    state=blocked
    reason=source_unavailable
  elif ! git -C "$repo" cat-file -e "$latest^{commit}" 2>/dev/null; then
    state=blocked
    reason=target_changed
  elif ! git -C "$repo" merge-base --is-ancestor "$current" "$latest"; then
    state=blocked
    reason=non_fast_forward
  elif [[ "$state" == blocked ]]; then
    state=idle
    reason=
  fi
  publish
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
  timeout 30s git -C "$repo" fetch --no-tags "$origin" "$ref" || return 1
  if [[ "$(git -C "$repo" rev-parse FETCH_HEAD)" != "$target" ]]; then
    printf 'Branch %s advanced after the update check. Check for updates again.\n' "$branch" >&2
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
    refresh_latest
    next_check=$((SECONDS + 30))
  fi
  if [[ -f "$AI_GATEWAY_UPDATE_DIR/request" ]]; then
    IFS= read -r target < "$AI_GATEWAY_UPDATE_DIR/request"
    if [[ "$state" == blocked ]]; then
      rm -f "$AI_GATEWAY_UPDATE_DIR/request"
      continue
    fi
    if [[ "$target" != "$latest" || "$target" == "$current" || ! "$target" =~ ^[a-f0-9]{40}$ ]]; then
      state=failed
      reason=target_changed
      publish
      rm -f "$AI_GATEWAY_UPDATE_DIR/request"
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
