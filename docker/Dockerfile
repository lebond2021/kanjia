# Deployment image for the Docker host (host networking, real cameras).
#
#   cd docker && docker compose up -d --build
#
# The build stage compiles the daemon; the runtime stage carries only what the
# daemon actually shells out to: ffmpeg/ffprobe for RTSP, decode, HLS and
# transcoding, curl for the healthcheck, smartmontools for disk health and
# util-linux for the ionice priority applied by the entrypoint.
#
# Keep the layout (/opt/kanjia/kanjiad + /opt/kanjia/entrypoint.sh) stable:
# an existing installation mounts its data directory at an absolute path and
# expects the same binary path on upgrade.

FROM golang:1.26-bookworm AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=dev
# BUILDTAGS is empty for every release build. It exists so the record-gap
# acceptance test can compile the teststall injector without patching this
# file; the injector is behind a build tag, so a release binary cannot carry
# a way to stop recording on command.
ARG BUILDTAGS=
RUN CGO_ENABLED=1 go build -trimpath -tags "${BUILDTAGS}" \
      -ldflags "-s -w -X kanjia/internal/version.Version=${VERSION} -X kanjia/internal/version.Commit=${COMMIT}" \
      -o /out/kanjiad ./cmd/kanjiad

FROM debian:bookworm-slim

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ffmpeg ca-certificates tzdata curl smartmontools util-linux \
 && rm -rf /var/lib/apt/lists/*

# TZ only. Do NOT set KANJIA_DATA_DIR here: it overrides data_dir from
# config.yaml, so a host that keeps its data on an absolute path would silently
# start against an empty database inside the container layer. The generic
# root Dockerfile may default it; the deployment image must not.
ENV TZ=Asia/Shanghai

COPY --from=build /out/kanjiad /opt/kanjia/kanjiad
COPY docker/entrypoint.sh /opt/kanjia/entrypoint.sh
RUN chmod 0755 /opt/kanjia/kanjiad /opt/kanjia/entrypoint.sh

HEALTHCHECK --interval=30s --timeout=5s --start-period=25s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8600/api/health || exit 1

ENTRYPOINT ["/opt/kanjia/entrypoint.sh"]
