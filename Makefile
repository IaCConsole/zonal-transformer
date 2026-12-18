BINARY  := zonal-transformer
VERSION ?= dev
GOLANGCI_LINT ?= golangci-lint

.PHONY: build test fmt vet lint check clean

build:
	go build -trimpath \
		-ldflags "-X github.com/IaCConsole/zonal-transformer/internal/version.Version=$(VERSION)" \
		-o bin/$(BINARY) ./cmd/zonal-transformer

test:
	go test ./...

fmt:
	gofmt -w .

vet:
	go vet ./...

lint:
	$(GOLANGCI_LINT) run

check: fmt vet test

clean:
	rm -rf bin
