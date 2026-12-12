#!/usr/bin/env bash
#
# start.sh — single entrypoint for shazam-algorithm.
#
# The engine runs in Docker, so the only hard host dependency is Docker itself:
# ffmpeg, yt-dlp and the Go toolchain all live inside the images. Pass --local
# to any Go-based command to use a host toolchain instead.
#
#   ./start.sh            start the local stack
#   ./start.sh --help     everything else
#
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENGINE_DIR="$REPO_ROOT/backend-engine"
FRONTEND_DIR="$REPO_ROOT/frontend"
COMPOSE_FILE="$REPO_ROOT/docker-compose.yml"
GO_IMAGE="${GO_IMAGE:-golang:1.22-bookworm}"
LINT_IMAGE="${LINT_IMAGE:-golangci/golangci-lint:v1.59-alpine}"
MODCACHE_VOLUME="shazam-gomodcache"

# ---------------------------------------------------------------------------
# output helpers
# ---------------------------------------------------------------------------

if [[ -t 1 ]]; then
  C_RED=$'\033[31m'; C_GRN=$'\033[32m'; C_YEL=$'\033[33m'
  C_BLU=$'\033[36m'; C_BLD=$'\033[1m';  C_DIM=$'\033[2m'; C_OFF=$'\033[0m'
else
  C_RED=""; C_GRN=""; C_YEL=""; C_BLU=""; C_BLD=""; C_DIM=""; C_OFF=""
fi

info() { printf '%s==>%s %s\n'   "$C_BLU" "$C_OFF" "$*"; }
ok()   { printf '%s  ok%s %s\n'  "$C_GRN" "$C_OFF" "$*"; }
warn() { printf '%swarn%s %s\n'  "$C_YEL" "$C_OFF" "$*" >&2; }
die()  { printf '%serr %s %s\n'  "$C_RED" "$C_OFF" "$*" >&2; exit 1; }
run()  { printf '%s $ %s%s\n'    "$C_DIM" "$*" "$C_OFF"; "$@"; }

# ---------------------------------------------------------------------------
# docker / go plumbing
# ---------------------------------------------------------------------------

USE_LOCAL_GO=0

require_docker() {
  command -v docker >/dev/null 2>&1 \
    || die "docker is required — install Docker Desktop and enable WSL integration"
  docker compose version >/dev/null 2>&1 \
    || die "docker compose v2 is required"
  docker info >/dev/null 2>&1 \
    || die "the docker daemon is not reachable — is Docker Desktop running?"
}

compose() {
  ENGINE_UID="$(id -u)" ENGINE_GID="$(id -g)" \
    docker compose -f "$COMPOSE_FILE" "$@"
}

# Run a Go command against backend-engine, containerised unless --local was given.
go_run() {
  if [[ "$USE_LOCAL_GO" == "1" ]]; then
    command -v go >/dev/null 2>&1 || die "--local given but go is not on PATH"
    ( cd "$ENGINE_DIR" && run "$@" )
  else
    require_docker
    run docker run --rm \
      -v "$ENGINE_DIR":/src \
      -v "$MODCACHE_VOLUME":/go/pkg/mod \
      -w /src \
      "$GO_IMAGE" "$@"
  fi
}

# Same as go_run but without the echoed command line, so stdout can be captured.
go_capture() {
  if [[ "$USE_LOCAL_GO" == "1" ]]; then
    ( cd "$ENGINE_DIR" && "$@" )
  else
    docker run --rm \
      -v "$ENGINE_DIR":/src \
      -v "$MODCACHE_VOLUME":/go/pkg/mod \
      -w /src \
      "$GO_IMAGE" "$@"
  fi
}

ensure_data_dirs() { mkdir -p "$REPO_ROOT/data/downloads"; }

ENGINE_PORT="${ENGINE_PORT:-5000}"
FRONTEND_PORT="${FRONTEND_PORT:-5173}"

# The address a phone on the same network can reach. This matters more than it
# looks: the interface is mobile-first, and getUserMedia is unavailable over
# plain http on anything except localhost — so the LAN URL is where you find out
# that you need a tunnel, rather than after ten minutes of debugging a mic
# permission prompt that never appears.
lan_address() {
  local ip
  ip="$(ip -4 route get 1.1.1.1 2>/dev/null | grep -oP 'src \K\S+' || true)"
  [[ -n "$ip" ]] && printf '%s' "$ip"
}

# ---------------------------------------------------------------------------
# service links
# ---------------------------------------------------------------------------

link() { printf '   %s%-11s%s %s\n' "$C_DIM" "$1" "$C_OFF" "$2"; }

print_links() {
  local lan
  lan="$(lan_address)"

  echo
  printf '%s┌─ running ────────────────────────────────────────────%s\n' "$C_BLU" "$C_OFF"
  echo

  if [[ -f "$FRONTEND_DIR/package.json" ]]; then
    printf '  %sFrontend%s\n' "$C_BLD" "$C_OFF"
    link "local"   "http://localhost:${FRONTEND_PORT}"
    [[ -n "$lan" ]] && link "network" "http://${lan}:${FRONTEND_PORT}   ${C_DIM}(phone — see note)${C_OFF}"
    echo
  fi

  printf '  %sEngine%s\n' "$C_BLD" "$C_OFF"
  link "api"     "http://localhost:${ENGINE_PORT}"
  link "identify" "POST http://localhost:${ENGINE_PORT}/api/v1/identify"
  link "stream"  "ws://localhost:${ENGINE_PORT}/api/v1/stream"
  echo

  printf '  %sObservability%s\n' "$C_BLD" "$C_OFF"
  link "health"  "http://localhost:${ENGINE_PORT}/healthz"
  link "ready"   "http://localhost:${ENGINE_PORT}/readyz"
  link "stats"   "http://localhost:${ENGINE_PORT}/api/v1/stats"
  link "logs"    "./start.sh --logs -f"
  # Stated rather than left to be discovered: there is no metrics stack wired up,
  # and a heading called "observability" implies one.
  printf '   %s%-11s no metrics exporter yet — Phase 10%s\n' "$C_DIM" "" "$C_OFF"
  echo

  if [[ -n "$lan" ]]; then
    printf '  %sNote%s  the microphone needs a secure context. Over the network\n' "$C_DIM" "$C_OFF"
    printf '        address it will ask for https; use the file-upload path or a\n'
    printf '        tunnel for real device testing.\n'
    echo
  fi

  printf '%s└──────────────────────────────────────────────────────%s\n' "$C_BLU" "$C_OFF"
  echo
}

# ---------------------------------------------------------------------------
# commands
# ---------------------------------------------------------------------------

cmd_doctor() {
  local fail=0

  probe() { # name  version-cmd  hint  required(0|1)
    local name="$1" vercmd="$2" hint="$3" required="$4" version
    if command -v "$name" >/dev/null 2>&1; then
      version="$($vercmd 2>/dev/null | head -1 || true)"
      ok "$(printf '%-9s %s' "$name" "$version")"
    elif [[ "$required" == "1" ]]; then
      printf '%s err %s %-9s MISSING   %s\n' "$C_RED" "$C_OFF" "$name" "$hint" >&2
      fail=1
    else
      printf '%s  --%s %-9s absent    %s\n' "$C_DIM" "$C_OFF" "$name" "$hint"
    fi
  }

  info "required"
  probe docker "docker --version" "install Docker Desktop, enable WSL integration" 1

  if command -v docker >/dev/null 2>&1; then
    if docker compose version >/dev/null 2>&1; then
      ok "$(printf '%-9s %s' compose "$(docker compose version | head -1)")"
    else
      printf '%s err %s %-9s MISSING   docker compose v2 plugin\n' "$C_RED" "$C_OFF" compose >&2
      fail=1
    fi
    if docker info >/dev/null 2>&1; then
      ok "$(printf '%-9s %s' daemon reachable)"
    else
      printf '%s err %s %-9s NOT RUNNING\n' "$C_RED" "$C_OFF" daemon >&2
      fail=1
    fi
  fi

  echo
  info "optional — bundled in the engine image, needed only for --local runs"
  probe go      "go version"       "https://go.dev/dl/"      0
  probe ffmpeg  "ffmpeg -version"  "apt install ffmpeg"      0
  probe yt-dlp  "yt-dlp --version" "pipx install yt-dlp"     0
  probe sqlite3 "sqlite3 --version" "apt install sqlite3"    0

  # Reported separately because the version matters, not just the presence: the
  # system node here is 18, which Tailwind v4 and Vite 7 both refuse.
  if [[ -d "$HOME/.nvm/versions/node" ]] || command -v node >/dev/null 2>&1; then
    local node_bin node_ver
    node_bin="$(find "$HOME/.nvm/versions/node" -maxdepth 1 -name 'v*' -type d 2>/dev/null \
      | sort -V | tail -1)"
    if [[ -n "$node_bin" && -x "$node_bin/bin/node" ]]; then
      node_ver="$("$node_bin/bin/node" --version)"
    else
      node_ver="$(node --version 2>/dev/null || echo none)"
    fi
    if [[ "${node_ver#v}" != none && ${node_ver#v} == 1[0-9].* ]]; then
      printf '%s  --%s %-9s %-9s frontend needs 20+ — nvm install 22\n' \
        "$C_DIM" "$C_OFF" node "$node_ver"
    else
      ok "$(printf '%-9s %s' node "$node_ver")"
    fi
  else
    printf '%s  --%s %-9s absent    needed for the frontend — nvm install 22\n' \
      "$C_DIM" "$C_OFF" node
  fi

  echo
  [[ $fail -eq 0 ]] || die "missing required dependencies"
  ok "ready — run ./start.sh"
}

cmd_build() {
  if [[ "$USE_LOCAL_GO" == "1" ]]; then
    command -v go >/dev/null 2>&1 || die "--local given but go is not on PATH"
    mkdir -p "$REPO_ROOT/bin"
    info "building native binaries into ./bin"
    ( cd "$ENGINE_DIR" && run go build -trimpath -o "$REPO_ROOT/bin/engine"   ./cmd/engine )
    ( cd "$ENGINE_DIR" && run go build -trimpath -o "$REPO_ROOT/bin/evaluate" ./cmd/evaluate )
    ok "bin/engine, bin/evaluate"
    return
  fi
  require_docker
  info "building engine image"
  compose build "$@"
  ok "shazam-engine:dev"
}

# The default command: bring the whole local stack up.
#
# The engine goes to the background in Docker and the frontend dev server runs in
# the foreground, so ctrl-c lands somewhere useful and HMR output is what you
# actually watch. The engine is stopped on the way out — leaving a container
# running after the terminal that started it has closed is how you end up
# debugging against a build from an hour ago.
cmd_dev() {
  require_docker
  ensure_data_dirs

  info "starting engine"
  compose up -d --build

  if [[ ! -f "$FRONTEND_DIR/package.json" ]]; then
    print_links
    info "frontend not scaffolded — following engine logs, ctrl-c to stop"
    compose logs -f engine
    return
  fi

  if [[ ! -d "$FRONTEND_DIR/node_modules" ]]; then
    info "installing frontend dependencies (first run)"
    use_node
    ( cd "$FRONTEND_DIR" && npm install --no-audit --no-fund )
  else
    use_node
  fi

  print_links
  info "ctrl-c to stop both"

  # shellcheck disable=SC2064
  trap "echo; info 'stopping engine'; compose stop >/dev/null 2>&1 || true" EXIT INT TERM
  ( cd "$FRONTEND_DIR" && npm run dev -- --port "$FRONTEND_PORT" )
}

cmd_up() {
  require_docker
  ensure_data_dirs
  compose up -d --build "$@"
  print_links
  info "frontend: ./start.sh --frontend dev    stop: ./start.sh --stop"
}

# tunnel_hostname reads the hostname cloudflared registered, waiting for it to
# appear. It says nothing about whether that hostname still works.
tunnel_hostname() {
  local url="" i
  for i in $(seq 1 30); do
    url="$(compose --profile tunnel logs cloudflared 2>&1 \
      | grep -oE 'https://[a-z0-9-]+\.trycloudflare\.com' | tail -1 || true)"
    [[ -n "$url" ]] && break
    sleep 1
  done
  printf '%s' "$url"
}

# tunnel_serves is the check that actually matters: does a request survive the
# whole path — DNS, Cloudflare's edge, the tunnel, the engine?
#
# /healthz is the right target because it checks nothing else. A failure here is
# unambiguously the tunnel, which is what makes it worth waiting for.
tunnel_serves() {
  local url="$1" i
  [[ -z "$url" ]] && return 1
  for i in $(seq 1 10); do
    if curl -fsS -m 5 -o /dev/null "$url/healthz" 2>/dev/null; then
      return 0
    fi
    sleep 2
  done
  return 1
}

# tunnel_is_open reports whether the published engine serves an API request to a
# caller with no credentials.
#
# /healthz is deliberately not the probe: it is exempt from authentication on
# purpose, so it answers either way and would report every engine as open.
tunnel_is_open() {
  local url="$1"
  [[ -z "$url" ]] && return 1
  curl -fsS -m 8 -o /dev/null "$url/api/v1/stats" 2>/dev/null
}

# Publish the local engine through a Cloudflare tunnel, so a frontend hosted
# anywhere can reach a backend that has no public address.
cmd_tunnel() {
  require_docker
  ensure_data_dirs

  if [[ "${1:-}" == "--stop" ]]; then
    compose --profile tunnel stop cloudflared
    ok "tunnel stopped"
    return
  fi

  # The engine has to be up first or the tunnel publishes a connection refused.
  compose up -d --build engine
  compose --profile tunnel up -d cloudflared

  if [[ -n "${TUNNEL_TOKEN:-}" ]]; then
    ok "named tunnel started — hostname is whatever you mapped in the Cloudflare dashboard"
    info "put that address into the frontend as VITE_ENGINE_URL, or via --settings in the UI"
    return
  fi

  info "quick tunnel starting, waiting for the hostname"

  local url
  url="$(tunnel_hostname)"

  # A hostname in the log is not a working tunnel, and the difference is not
  # visible from here.
  #
  # cloudflared prints its assigned hostname once, on registration, and never
  # mentions it again. Cloudflare tears down idle quick tunnels after a few
  # hours; cloudflared then drops into a reconnect loop — "control stream
  # encountered a failure while serving", retrying every 30 seconds — while that
  # original line sits in the container log forever. Reading the log therefore
  # reports a dead hostname as a live one, and the failure surfaces on whatever
  # device you sent the link to, which is the worst place to debug it.
  #
  # So the log only nominates a candidate. Serving a request is what promotes it.
  if ! tunnel_serves "$url"; then
    warn "the tunnel's registered hostname no longer answers — recreating it"
    compose --profile tunnel up -d --force-recreate cloudflared
    url="$(tunnel_hostname)"
  fi

  echo
  if [[ -z "$url" ]]; then
    warn "no hostname yet — check ./start.sh --logs-tunnel"
    return 1
  fi
  if ! tunnel_serves "$url"; then
    warn "tunnel is up but $url does not answer"
    info "the engine itself is fine if ./start.sh --doctor passes; this is the tunnel"
    info "check ./start.sh --logs-tunnel"
    return 1
  fi

  printf '%s┌─ tunnel ─────────────────────────────────────────────%s\n' "$C_BLU" "$C_OFF"
  echo
  link "engine"  "$url"
  link "health"  "$url/healthz"
  echo
  printf '  %sPoint the deployed frontend at it%s\n' "$C_BLD" "$C_OFF"
  link "once"    "https://your-frontend/?engine=$url"
  printf '   %s%-11s the address is remembered, so the link is only needed once%s\n' \
    "$C_DIM" "" "$C_OFF"
  echo
  # Not a footnote. A quick tunnel is a public URL onto this machine, and the
  # download endpoint runs yt-dlp locally.
  #
  # Asked of the running engine rather than read from .env, because what matters
  # is whether the thing now on the public internet refuses an anonymous request
  # — not whether a variable was set somewhere that may not have reached the
  # container. A stale container with the old environment is exactly the case
  # that would otherwise print a reassuring message and be wrong.
  if tunnel_is_open "$url"; then
    printf '  %sThis URL is public and unauthenticated.%s Anyone with it can drive\n' "$C_RED" "$C_OFF"
    printf '  this engine, including making it download files to this machine.\n'
    printf '  Set SHAZAM_ACCESS_KEY in .env and restart: openssl rand -hex 16\n'
    printf '  See docs/DEPLOYMENT.md before sharing it.\n'
  else
    printf '  %sProtected%s — the engine refused an anonymous request. Anyone you\n' "$C_GRN" "$C_OFF"
    printf '  share this with also needs the access key, entered once per device.\n'
  fi
  echo
  printf '%s└──────────────────────────────────────────────────────%s\n' "$C_BLU" "$C_OFF"
  echo
}

cmd_logs_tunnel() {
  require_docker
  if [[ $# -eq 0 ]]; then
    compose --profile tunnel logs --tail=100 cloudflared
  else
    compose --profile tunnel logs "$@" cloudflared
  fi
}

cmd_restart() {
  require_docker
  ensure_data_dirs
  info "restarting engine"
  # Rebuild first: a plain `compose restart` reuses the old image, which is
  # almost never what you want after touching Go source.
  compose up -d --build --force-recreate
  ok "engine restarted"
}

cmd_stop() {
  require_docker
  compose down "$@"
  ok "stopped"
}

cmd_logs() {
  require_docker
  if [[ $# -eq 0 ]]; then
    compose logs --tail=200 engine
  else
    compose logs "$@" engine
  fi
}

cmd_status() {
  require_docker
  compose ps
}

cmd_shell() {
  require_docker
  # The runtime image has no shell for the engine user by design; override the
  # entrypoint and land in bash as root for debugging.
  compose run --rm --entrypoint /bin/bash --user root engine
}

# Pass arbitrary subcommands through to the engine binary in a one-shot container.
cmd_engine() {
  [[ $# -gt 0 ]] || die "usage: ./start.sh engine <subcommand> [args...]"
  require_docker
  ensure_data_dirs

  local subcommand="$1"
  shift

  # Relative index paths are resolved from the repository root on the host,
  # then mounted read-only. Absolute paths remain container paths for callers
  # that use existing mounts such as /testdata.
  if [[ "$subcommand" == "index" ]]; then
    local index_path="" previous_arg="" index_arg=-1
    local -a engine_args=("$@")
    local i
    for i in "${!engine_args[@]}"; do
      if [[ "${engine_args[$i]}" != -* && "$previous_arg" != "-workers" ]]; then
        index_arg="$i"
      fi
      previous_arg="${engine_args[$i]}"
    done
    if [[ "$index_arg" -ge 0 ]]; then
      index_path="${engine_args[$index_arg]}"
    fi
    if [[ -n "$index_path" && "$index_path" != /* ]]; then
      local host_path
      host_path="$(cd "$REPO_ROOT/$index_path" 2>/dev/null && pwd -P)" \
        || die "index directory not found from repository root: $index_path"
      engine_args[$index_arg]="/reference-audio"
      compose run --rm --volume "$host_path:/reference-audio:ro" engine \
        index "${engine_args[@]}"
      return
    fi
  fi

  compose run --rm engine "$subcommand" "$@"
}

cmd_test() {
  local mode="${1:-}"
  case "$mode" in
    --race)  shift; go_run go test -race "${@:-./...}" ;;
    --cover) shift
             go_run go test -coverprofile=coverage.out -covermode=atomic "${@:-./...}"
             go_run go tool cover -func=coverage.out ;;
    --bench) shift; go_run go test -bench=. -benchmem -run='^$' "${@:-./...}" ;;
    *)       go_run go test "${@:-./...}" ;;
  esac
  ok "tests passed"
}

cmd_lint() {
  info "go vet"
  go_run go vet ./...

  info "gofmt check"
  local unformatted
  unformatted="$(go_capture gofmt -s -l . 2>/dev/null | tr -d '\r' || true)"
  if [[ -n "$unformatted" ]]; then
    warn "needs formatting — run ./start.sh fmt"
    printf '%s\n' "$unformatted"
    exit 1
  fi

  info "golangci-lint"
  if [[ "$USE_LOCAL_GO" == "1" ]]; then
    if command -v golangci-lint >/dev/null 2>&1; then
      ( cd "$ENGINE_DIR" && run golangci-lint run ./... )
    else
      warn "golangci-lint not on host, skipped"
      return 0
    fi
  else
    require_docker
    run docker run --rm \
      -v "$ENGINE_DIR":/src \
      -v "$MODCACHE_VOLUME":/go/pkg/mod \
      -w /src \
      "$LINT_IMAGE" golangci-lint run ./...
  fi
  ok "lint clean"
}

cmd_fmt() {
  info "gofmt -s -w"
  go_run gofmt -s -w .
  info "go mod tidy"
  go_run go mod tidy
  ok "formatted"
}

# Put a Node new enough for the frontend toolchain on PATH.
#
# Tailwind v4 needs Node 20+ and Vite 7 needs 20.19+, but the system Node here is
# 18, which is also past end-of-life. Rather than force a global upgrade, prefer
# an nvm-managed version when one is installed and only fall back to whatever is
# on PATH — with a clear error if that is too old.
use_node() {
  local required_major=20

  if [[ -d "$HOME/.nvm/versions/node" ]]; then
    local newest
    newest="$(find "$HOME/.nvm/versions/node" -maxdepth 1 -name 'v*' -type d \
      | sort -V | tail -1)"
    if [[ -n "$newest" && -x "$newest/bin/node" ]]; then
      local major="${newest##*/v}"
      if (( ${major%%.*} >= required_major )); then
        PATH="$newest/bin:$PATH"
        export PATH
      fi
    fi
  fi

  command -v node >/dev/null 2>&1 || die "node is required for frontend commands"

  local have
  have="$(node --version)"
  have="${have#v}"
  if (( ${have%%.*} < required_major )); then
    die "node ${have} is too old — the frontend needs ${required_major}+ (Tailwind v4, Vite 7).
     Install one with:  nvm install 22"
  fi
  info "node $(node --version)"
}

cmd_frontend() {
  local sub="${1:-dev}"
  [[ -f "$FRONTEND_DIR/package.json" ]] \
    || die "frontend is not scaffolded yet — see docs/PLAN.md, Phase 11"
  use_node
  case "$sub" in
    install)   ( cd "$FRONTEND_DIR" && run npm install ) ;;
    dev)       ( cd "$FRONTEND_DIR" && run npm run dev ) ;;
    build)     ( cd "$FRONTEND_DIR" && run npm run build ) ;;
    typecheck) ( cd "$FRONTEND_DIR" && run npm run typecheck ) ;;
    preview)   ( cd "$FRONTEND_DIR" && run npm run preview ) ;;
    *)         die "unknown frontend subcommand: $sub (install|dev|build|typecheck|preview)" ;;
  esac
}

cmd_clean() {
  info "removing build artifacts"
  rm -rf "$REPO_ROOT/bin" "$REPO_ROOT/debug" "$ENGINE_DIR/coverage.out"
  ok "bin/, debug/, coverage.out"

  [[ "${1:-}" == "--all" ]] || { info "pass --all to also drop containers, images and ./data"; return 0; }

  echo
  warn "--all deletes:"
  warn "  containers and images for this project"
  warn "  the cached Go module volume"
  warn "  $REPO_ROOT/data  — the fingerprint index AND every downloaded track"
  echo
  read -r -p "type 'yes' to continue: " reply
  [[ "$reply" == "yes" ]] || { info "aborted"; return 0; }

  if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
    compose down --rmi local --volumes --remove-orphans || true
    docker volume rm "$MODCACHE_VOLUME" >/dev/null 2>&1 || true
    ok "containers, images, volumes removed"
  fi
  rm -rf "$REPO_ROOT/data"
  ok "data/ removed"
}

cmd_help() {
  cat <<EOF
${C_BLD}shazam-algorithm${C_OFF}

  ${C_BLD}./start.sh${C_OFF}                Start the local stack ${C_DIM}(engine + frontend, prints links)${C_OFF}
  ${C_DIM}./start.sh --<feature> [args]${C_OFF}

${C_BLD}Setup${C_OFF}
  --doctor                  Check host dependencies
  --build [--no-cache]      Build the engine image  ${C_DIM}(--local: native binaries to ./bin)${C_OFF}

${C_BLD}Lifecycle${C_OFF}
  --up                      Start the engine detached
  --links                   Print the service links again
  --restart                 Rebuild and recreate the container
  --stop [-v]               Stop and remove containers
  --logs [-f]               Show engine logs
  --status                  Container status
  --shell                   Root shell inside the engine container

${C_BLD}Remote access${C_OFF}  ${C_DIM}(read docs/DEPLOYMENT.md first — the URL is public)${C_OFF}
  --tunnel                  Publish the engine over a Cloudflare tunnel
  --tunnel --stop           Stop the tunnel
  --logs-tunnel [-f]        Tunnel logs

${C_BLD}Engine${C_OFF}  ${C_DIM}(relative --index paths are repo-relative; other absolute paths are container paths)${C_OFF}
  --index [dir]             Index reference audio ${C_DIM}(default: ./demo-audio)${C_OFF}
  --find <file>             Identify a recording
  --fetch <song-id>         Download the original recording of a matched song
  --stats                   Index statistics
  --erase <what>            Clear fingerprints / songs / all
  --engine <args...>        Raw passthrough to the engine binary

${C_BLD}Development${C_OFF}
  --test [--race|--cover|--bench] [pkg]
  --lint
  --fmt
  --frontend <install|dev|build>
  --clean [--all]

${C_BLD}Global options${C_OFF}
  --local                   Use host Go toolchain instead of containers

${C_BLD}Environment${C_OFF}
  ENGINE_PORT               engine port (default 5000)
  FRONTEND_PORT             vite dev port (default 5173)
  TUNNEL_TOKEN              named Cloudflare tunnel; unset = quick tunnel

${C_BLD}Examples${C_OFF}
  ${C_DIM}./start.sh${C_OFF}                          ${C_DIM}# the usual one${C_OFF}
  ${C_DIM}./start.sh --doctor${C_OFF}
  ${C_DIM}./start.sh --index ./demo-audio${C_OFF}
  ${C_DIM}./start.sh --find /testdata/audio/sample.wav${C_OFF}
  ${C_DIM}./start.sh --fetch 42 -format mp3${C_OFF}
  ${C_DIM}./start.sh --local --test --race${C_OFF}

${C_DIM}The bare verbs (doctor, test, …) still work if you prefer them.${C_OFF}
EOF
}

# ---------------------------------------------------------------------------
# dispatch
# ---------------------------------------------------------------------------

# Global flags may appear before the command.
while [[ $# -gt 0 ]]; do
  case "$1" in
    --local) USE_LOCAL_GO=1; shift ;;
    *) break ;;
  esac
done

# Bare `./start.sh` starts the local stack. Everything else is an extra feature
# reached through a --flag.
cmd="${1:-dev}"
[[ $# -gt 0 ]] && shift

# --doctor, --test, --build … are the documented form; the bare verbs still work.
cmd="${cmd#--}"

case "$cmd" in
  doctor|check)          cmd_doctor "$@" ;;
  build)                 cmd_build "$@" ;;
  dev|start)             cmd_dev "$@" ;;
  up)                    cmd_up "$@" ;;
  links|urls)            print_links ;;
  tunnel)                cmd_tunnel "$@" ;;
  logs-tunnel)           cmd_logs_tunnel "$@" ;;
  restart|reload)        cmd_restart "$@" ;;
  stop|down)             cmd_stop "$@" ;;
  logs)                  cmd_logs "$@" ;;
  status|ps)             cmd_status "$@" ;;
  shell|sh|bash)         cmd_shell "$@" ;;

  index)                  [[ $# -gt 0 ]] || set -- ./demo-audio
                          cmd_engine index "$@" ;;
  find|fetch|stats|erase|serve)
                         cmd_engine "$cmd" "$@" ;;
  engine)                cmd_engine "$@" ;;

  test)                  cmd_test "$@" ;;
  lint)                  cmd_lint "$@" ;;
  fmt|format)            cmd_fmt "$@" ;;
  frontend|fe)           cmd_frontend "$@" ;;
  clean)                 cmd_clean "$@" ;;

  help|-h|h)             cmd_help ;;
  *)                     printf '%serr %s unknown command: %s\n\n' "$C_RED" "$C_OFF" "$cmd" >&2
                         cmd_help >&2
                         exit 2 ;;
esac
