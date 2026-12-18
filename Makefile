BINARY  := zonal-transformer
VERSION ?= dev
GOLANGCI_LINT ?= golangci-lint
KUBECONFORM ?= kubeconform
K8S_VERSION ?= 1.38.0

.PHONY: build test fmt vet lint check schema clean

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

# Validate the generated example output against the Kubernetes schemas.
# Requires kubeconform: go install github.com/yannh/kubeconform/cmd/kubeconform@v0.8.0
schema: build
	bin/$(BINARY) --policy examples/argocd/zonal-policy.yaml < examples/argocd/rendered.yaml \
		| $(KUBECONFORM) -strict -summary -kubernetes-version $(K8S_VERSION)

clean:
	rm -rf bin
