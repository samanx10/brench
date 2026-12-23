# syntax=docker/dockerfile:1
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/brench .

FROM alpine:3.21
RUN adduser -D -H -g '' brench && apk add --no-cache ca-certificates && mkdir -p /data && chown brench /data
COPY --from=build /out/brench /usr/local/bin/brench
# Inside the container the UI listens on all interfaces so a published port can
# reach it. Publish it on loopback only: docker run -p 127.0.0.1:8080:8080 brench
ENV HOST=0.0.0.0 \
    PORT=8080 \
    STORE_PATH=/data/runs.json
VOLUME ["/data"]
EXPOSE 8080
USER brench
HEALTHCHECK --interval=30s --timeout=3s --retries=3 CMD wget -qO- http://127.0.0.1:8080/readyz || exit 1
ENTRYPOINT ["brench"]
CMD ["serve"]
