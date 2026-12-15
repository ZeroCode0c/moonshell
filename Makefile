BINARY  := moonshell
CMD     := ./cmd/moonshell
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
PREFIX  ?= $(HOME)/.local

.PHONY: all build run install test race cover fmt fmt-check vet lint check screenshots clean

all: check build

## build: static binary in ./moonshell (CGO off so it runs on any Linux)
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) $(CMD)

run: build
	./$(BINARY)

## install: copy the binary to $(PREFIX)/bin
install: build
	install -Dm755 $(BINARY) $(PREFIX)/bin/$(BINARY)

test:
	go test ./...

race:
	go test -race ./...

cover:
	go test -coverprofile=coverage.out ./... && go tool cover -func=coverage.out | tail -1

fmt:
	gofmt -w .

fmt-check:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

## lint: needs golangci-lint (https://golangci-lint.run)
lint:
	golangci-lint run

## check: what CI runs
check: fmt-check vet race

## screenshots: regenerate docs/img/<lang>/*.png (needs tmux + chromium)
screenshots: build
	python3 docs/screenshots.py

clean:
	rm -rf $(BINARY) dist coverage.out
