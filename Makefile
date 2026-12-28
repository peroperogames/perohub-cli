GO ?= $(shell command -v go 2>/dev/null || echo /usr/local/go/bin/go)
VERSION ?= 0.1.0
LDFLAGS := -s -w -X github.com/peroperogames/perohub-cli/internal/cli.Version=$(VERSION)

.PHONY: build test schema-sync verify dist clean

build:
	CGO_ENABLED=0 $(GO) build -ldflags "$(LDFLAGS)" -o bin/perohub-cli ./cmd/perohub-cli

test:
	$(GO) test -v -race ./internal/... ./tests/contract/... ./tests/cli_e2e/...

schema-sync:
	$(GO) run ./tools/schema-sync

verify: schema-sync test build

dist:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 $(GO) build -ldflags "$(LDFLAGS)" -o dist/perohub-cli-darwin-arm64 ./cmd/perohub-cli
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 $(GO) build -ldflags "$(LDFLAGS)" -o dist/perohub-cli-darwin-amd64 ./cmd/perohub-cli
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 $(GO) build -ldflags "$(LDFLAGS)" -o dist/perohub-cli-linux-amd64 ./cmd/perohub-cli
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 $(GO) build -ldflags "$(LDFLAGS)" -o dist/perohub-cli-linux-arm64 ./cmd/perohub-cli
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build -ldflags "$(LDFLAGS)" -o dist/perohub-cli-windows-amd64.exe ./cmd/perohub-cli

clean:
	rm -rf bin dist
