BINARY  := zonal-transformer
VERSION ?= dev

.PHONY: build test fmt vet check clean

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

check: fmt vet test

clean:
	rm -rf bin
