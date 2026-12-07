# syntax=docker/dockerfile:1
# 构建镜像（可选）：NAS 直接跑原生二进制，这个 Dockerfile 用于在其他机器上做 A/B 或 CI。
FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download || true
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
ENTRYPOINT ["/usr/local/bin/kanjiad"]
CMD ["-config", "/data/config.yaml"]
