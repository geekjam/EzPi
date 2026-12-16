# ezpi build helpers. On Windows run these under Git Bash or WSL.
GO ?= go
BIN ?= ezpi
VERSION ?= 0.1.0-dev
LDFLAGS := -s -w -X github.com/geekjam/ezpi/internal/version.Version=$(VERSION)

.PHONY: build test race vet fmt lint

build:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/ezpi

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -l -w .

lint:
	@if command -v staticcheck >/dev/null 2>&1; then \
		staticcheck ./...; \
	else \
		echo "staticcheck not installed; install with: go install honnef.co/go/tools/cmd/staticcheck@latest"; \
	fi
