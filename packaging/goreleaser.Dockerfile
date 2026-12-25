# Image used by goreleaser (.goreleaser.yaml `dockers_v2`): it copies the
# binary goreleaser already built for each target platform. For a from-source
# image use the Dockerfile at the repository root.
FROM --platform=$BUILDPLATFORM alpine:3.21 AS dirs
RUN mkdir -p /data

FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETPLATFORM
COPY $TARGETPLATFORM/brench /usr/local/bin/brench
# /data must belong to the nonroot user (65532) so a fresh volume is writable.
COPY --from=dirs --chown=65532:65532 /data /data
# Listen on all interfaces inside the container; publish on loopback only:
#   docker run --rm -p 127.0.0.1:8080:8080 -v brench-data:/data ghcr.io/samanx10/brench
# Listening on 0.0.0.0 turns off the loopback-only Host check, so
# ALLOWED_HOSTS=loopback keeps it: a page on another site cannot reach the UI
# through DNS rebinding. Browsing to the container by another name (a LAN IP,
# a hostname) needs that name added: -e ALLOWED_HOSTS=loopback,bench.internal
ENV HOST=0.0.0.0 \
    PORT=8080 \
    ALLOWED_HOSTS=loopback \
    STORE_PATH=/data/runs.json
VOLUME ["/data"]
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/brench"]
CMD ["serve"]
