# syntax=docker/dockerfile:1
# 构建镜像（可选）：NAS 直接跑原生二进制，这个 Dockerfile 用于在其他机器上做 A/B 或 CI。
FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
# No `|| true`: a module download that fails must fail the build. Swallowing it
# produced images whose build silently continued against a partial module cache.
RUN go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=dev
RUN CGO_ENABLED=1 go build -trimpath \
      -ldflags "-s -w -X kanjia/internal/version.Version=${VERSION} -X kanjia/internal/version.Commit=${COMMIT}" \
      -o /out/kanjiad ./cmd/kanjiad

FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ffmpeg ca-certificates tzdata curl smartmontools \
 && rm -rf /var/lib/apt/lists/*
ENV TZ=Asia/Shanghai \
    KANJIA_DATA_DIR=/data
COPY --from=build /out/kanjiad /usr/local/bin/kanjiad
VOLUME ["/data"]
EXPOSE 8600
# Same probe the production compose file uses, so "healthy" means the same thing
# in CI and on the NAS.
HEALTHCHECK --interval=30s --timeout=5s --start-period=25s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8600/api/health || exit 1
ENTRYPOINT ["/usr/local/bin/kanjiad"]
CMD ["-config", "/data/config.yaml"]
