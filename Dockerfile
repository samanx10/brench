# Build stage
FROM golang:1.22-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /api-benchmark . && go vet ./...

# Run stage — distroless-ish hardened
FROM alpine:3.19
RUN adduser -D -H -g '' appuser && apk add --no-cache ca-certificates && mkdir -p /data && chown appuser /data
WORKDIR /app
COPY --from=builder /api-benchmark /api-benchmark
EXPOSE 8080
ENV HOST=0.0.0.0
ENV PORT=8080
ENV STORE_PATH=/data/runs.json
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=3s --retries=3 CMD wget -qO- http://127.0.0.1:8080/readyz || exit 1
USER appuser
ENTRYPOINT ["/api-benchmark"]
