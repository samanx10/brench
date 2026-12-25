# syntax=docker/dockerfile:1
# From-source image: docker build -t brench .
# Release images are built by goreleaser from packaging/goreleaser.Dockerfile.
ARG GO_VERSION=1.27.5

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
ARG VERSION=dev
ARG COMMIT=""
ARG DATE=""
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
      -o /out/brench . \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/brench /usr/local/bin/brench
# /data must belong to the nonroot user (65532) so a fresh volume is writable.
COPY --from=build --chown=65532:65532 /out/data /data
# Inside the container the UI listens on all interfaces so a published port can
# reach it. Publish it on loopback only: docker run -p 127.0.0.1:8080:8080 brench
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
# No HEALTHCHECK: distroless has no shell or wget. Orchestrators can probe
# GET /readyz (Kubernetes httpGet) instead.
ENTRYPOINT ["/usr/local/bin/brench"]
CMD ["serve"]
