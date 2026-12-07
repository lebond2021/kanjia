# kanjia in a container. Build context is the install directory itself
# (/vol5/1000/kanjia): the binary comes from bin/, and everything the process
# needs at runtime ??data/, models/, lib/, config.yaml ??is bind-mounted back at
# the same absolute paths, so no path inside config.yaml has to change.
#
# Models and the MIoT/ORT shared objects are deliberately NOT baked into the
# image: they already live on the volume and are replaced independently of the
# application release (see .dockerignore).
FROM debian:12-slim

# intel-media-va-driver provides iHD_drv_video.so (Gen9+), i965-va-driver is the
# fallback for older parts, vainfo is the package that ships the vainfo binary on
# bookworm (there is no libva-utils here). ffmpeg alone only pulls
# libva2/libva-drm2, and without a vendor driver libva fails with
# "Failed to initialise VAAPI connection: -1 (unknown libva error)".
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ffmpeg ca-certificates tzdata curl util-linux procps smartmontools \
      intel-media-va-driver i965-va-driver vainfo \
 && rm -rf /var/lib/apt/lists/*

COPY bin/kanjiad /opt/kanjia/kanjiad
COPY docker/entrypoint.sh /opt/kanjia/entrypoint.sh
RUN chmod 0755 /opt/kanjia/kanjiad /opt/kanjia/entrypoint.sh

ENV TZ=Asia/Shanghai \
    KANJIA_CONFIG=/vol5/1000/kanjia/config.yaml \
    KANJIA_NICE=-5 \
    LIBVA_DRIVER_NAME=iHD

WORKDIR /vol5/1000/kanjia
EXPOSE 8600 8654

HEALTHCHECK --interval=30s --timeout=5s --start-period=25s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8600/api/health || exit 1

ENTRYPOINT ["/opt/kanjia/entrypoint.sh"]
