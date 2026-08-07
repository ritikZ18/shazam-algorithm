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

compose() { docker compose -f "$COMPOSE_FILE" "$@"; }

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
  probe node    "node --version"   "needed from Phase 11"    0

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

cmd_dev() {
  require_docker
  ensure_data_dirs
  info "starting engine — ctrl-c to stop"
  compose up --build
}

cmd_up() {
  require_docker
  ensure_data_dirs
  compose up -d --build "$@"
  ok "engine running at http://localhost:${ENGINE_PORT:-5000}"
  info "logs: ./start.sh logs -f    stop: ./start.sh stop"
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
  compose run --rm engine "$@"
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

cmd_frontend() {
  local sub="${1:-dev}"
  [[ -f "$FRONTEND_DIR/package.json" ]] \
    || die "frontend is not scaffolded yet — see docs/PLAN.md, Phase 11"
  command -v npm >/dev/null 2>&1 || die "npm is required for frontend commands"
  case "$sub" in
    install) ( cd "$FRONTEND_DIR" && run npm install ) ;;
    dev)     ( cd "$FRONTEND_DIR" && run npm run dev ) ;;
    build)   ( cd "$FRONTEND_DIR" && run npm run build ) ;;
    *)       die "unknown frontend subcommand: $sub (install|dev|build)" ;;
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

  ${C_BLD}./start.sh${C_OFF}                Start the local stack ${C_DIM}(build + run + follow logs)${C_OFF}
  ${C_DIM}./start.sh --<feature> [args]${C_OFF}

${C_BLD}Setup${C_OFF}
  --doctor                  Check host dependencies
  --build [--no-cache]      Build the engine image  ${C_DIM}(--local: native binaries to ./bin)${C_OFF}

${C_BLD}Lifecycle${C_OFF}
  --up                      Start detached
  --restart                 Rebuild and recreate the container
  --stop [-v]               Stop and remove containers
  --logs [-f]               Show engine logs
  --status                  Container status
  --shell                   Root shell inside the engine container

${C_BLD}Engine${C_OFF}  ${C_DIM}(paths are container paths: /data, /testdata)${C_OFF}
  --index <dir>             Fingerprint a directory of audio into the index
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

${C_BLD}Examples${C_OFF}
  ${C_DIM}./start.sh${C_OFF}                          ${C_DIM}# the usual one${C_OFF}
  ${C_DIM}./start.sh --doctor${C_OFF}
  ${C_DIM}./start.sh --index /testdata/audio${C_OFF}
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
  restart|reload)        cmd_restart "$@" ;;
  stop|down)             cmd_stop "$@" ;;
  logs)                  cmd_logs "$@" ;;
  status|ps)             cmd_status "$@" ;;
  shell|sh|bash)         cmd_shell "$@" ;;

  index|find|fetch|stats|erase|serve)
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
