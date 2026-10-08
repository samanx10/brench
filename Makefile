.PHONY: fmt vet test test-race build run docker clean

BINARY=api-benchmark
PKG=./...

fmt:
	gofmt -w .

vet:
	go vet $(PKG)

test:
	go test $(PKG) -count=1

test-race:
	CGO_ENABLED=1 go test -race $(PKG) -count=1

build:
	go build -ldflags="-s -w" -o $(BINARY) .
	go build -ldflags="-s -w" -o $(BINARY)-cmd ./cmd/server
	go build -ldflags="-s -w" -o bench ./cmd/bench

run:
	go run .

run-bench:
	go run ./cmd/bench --help

docker:
	docker build -t api-benchmark .

clean:
	rm -f $(BINARY) $(BINARY)-cmd bench api-benchmark.exe bench.exe data/runs.json
	rm -f out.json out.xml
