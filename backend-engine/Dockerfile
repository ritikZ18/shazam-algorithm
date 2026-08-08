# syntax=docker/dockerfile:1

# ---------------------------------------------------------------------------
# Build stage
# ---------------------------------------------------------------------------
# Must be at or above the go directive in go.mod. modernc.org/sqlite pulled that
# to 1.25 in Phase 5; an older builder here would silently download a toolchain
# mid-build, turning an offline or slow build into a confusing failure.
FROM golang:1.25-bookworm AS build

WORKDIR /src

# Dependency layer first so a source-only change does not re-download modules.
# go.sum may not exist yet; the glob tolerates that.
COPY go.mod go.sum* ./
RUN go mod download

COPY . .

# CGO_ENABLED=0 keeps the binary static, which is what lets the runtime stage be
# a plain slim image. It is also why the plan picks modernc.org/sqlite (pure Go)
# over mattn/go-sqlite3 (CGO) — see docs/PLAN.md, Phase 5.
RUN CGO_ENABLED=0 GOOS=linux go build \
        -trimpath \
        -ldflags="-s -w" \
        -o /out/engine ./cmd/engine

# ---------------------------------------------------------------------------
# Runtime stage
# ---------------------------------------------------------------------------
FROM debian:bookworm-slim AS runtime

# Pin yt-dlp. It breaks often when extractors change upstream, so an unpinned
# version turns a reproducible build into a moving target — bump deliberately.
ARG YTDLP_VERSION=2025.06.30

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
        ffmpeg \
        ca-certificates \
        curl \
 && curl -fsSL "https://github.com/yt-dlp/yt-dlp/releases/download/${YTDLP_VERSION}/yt-dlp_linux" \
        -o /usr/local/bin/yt-dlp \
 && chmod 0755 /usr/local/bin/yt-dlp \
 && yt-dlp --version \
 && rm -rf /var/lib/apt/lists/*

RUN useradd --uid 10001 --create-home --shell /usr/sbin/nologin engine

COPY --from=build /out/engine /usr/local/bin/engine

# /data holds the fingerprint index and anything fetched for the user.
RUN mkdir -p /data/downloads && chown -R engine:engine /data

USER engine
WORKDIR /data
VOLUME ["/data"]
EXPOSE 5000

# SHAZAM_ prefix throughout — internal/config reads no other namespace.
ENV SHAZAM_DB_PATH=/data/index.db \
    SHAZAM_DOWNLOAD_DIR=/data/downloads \
    SHAZAM_HOST=0.0.0.0 \
    SHAZAM_PORT=5000

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD curl -fsS http://localhost:5000/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/engine"]
CMD ["serve", "-port", "5000"]
