# brench developer tasks. `make help` lists them.
BINARY  ?= brench
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)
SMOKE_PORT ?= 18091

.PHONY: help fmt fmt-check vet lint test test-race check build install serve smoke docker clean

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-10s %s\n", $$1, $$2}'

fmt: ## format all Go files
	gofmt -w $$(git ls-files '*.go')

fmt-check: ## fail if any Go file needs gofmt
	@out=$$(gofmt -l $$(git ls-files '*.go')); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet: ## go vet
	go vet ./...

lint: ## golangci-lint v2 (install: https://golangci-lint.run/welcome/install/)
	golangci-lint run

test: ## unit tests
	go test ./... -count=1

test-race: ## unit tests with the race detector
	go test -race ./... -count=1

check: fmt-check vet test-race ## what CI runs before building

build: ## build ./brench with version information
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) .

install: ## go install with version information
	CGO_ENABLED=0 go install -trimpath -ldflags "$(LDFLAGS)" .

serve: build ## start the web UI on 127.0.0.1:8080
	./$(BINARY) serve

smoke: build ## short real run against a throwaway local server on 127.0.0.1:$(SMOKE_PORT)
	@python3 -m http.server $(SMOKE_PORT) --bind 127.0.0.1 >/dev/null 2>&1 & pid=$$!; \
	trap "kill $$pid" EXIT; sleep 1; \
	./$(BINARY) run http://127.0.0.1:$(SMOKE_PORT)/ -c 4 -d 3s --allow-private --json out.json --junit out.xml --md out.md

docker: ## build the container image
	docker build --build-arg VERSION=$(VERSION) -t brench:$(VERSION) .

clean: ## remove build and run outputs
	rm -rf $(BINARY) $(BINARY).exe dist out.json out.xml out.md
