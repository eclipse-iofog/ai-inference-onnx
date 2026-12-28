.PHONY: help fmt vet lint lint-fix install-lint security-code vulncheck test test-runtime bench quality \
	quality-linux quality-linux-amd64 quality-linux-arm64 \
	runtime-arch runtime-index sbom sbom-check

GOBIN ?= $(shell go env GOBIN)
ifeq ($(GOBIN),)
GOBIN := $(shell go env GOPATH)/bin
endif

export PATH := $(GOBIN):$(PATH)

# Pinned quality tools.
GOLANGCI_LINT_VERSION ?= v2.16.0
GOLANGCI_LINT         := $(GOBIN)/golangci-lint
GOVULNCHECK_VERSION   ?= v1.11.0
GOSEC_VERSION         ?= v2.30.0

.DEFAULT_GOAL := help

help: ## Show this help message
	@echo 'Usage: make [target]'
	@echo ''
	@echo 'Available targets:'
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-22s\033[0m %s\n", $$1, $$2}'

fmt: ## Format the engine module, the dashboard module, and licensegen
	go fmt ./...
	cd dashboard && go fmt ./...
	gofmt -w licensegen/*.go

vet: ## Run go vet on the engine module, then the dashboard module
	go vet ./...
	cd dashboard && go vet ./...
# Download golangci-lint when the binary is absent or not GOLANGCI_LINT_VERSION.
# Download golangci-lint when the pinned binary is absent.
.PHONY: $(GOLANGCI_LINT)
$(GOLANGCI_LINT):
	@if [ "$$($(GOLANGCI_LINT) version --short 2>/dev/null)" != "$(GOLANGCI_LINT_VERSION:v%=%)" ]; then \
		echo "Installing golangci-lint $(GOLANGCI_LINT_VERSION) -> $(GOBIN)..."; \
		curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/master/install.sh \
			| sh -s -- -b $(GOBIN) $(GOLANGCI_LINT_VERSION); \
	fi

install-lint: $(GOLANGCI_LINT) ## Install golangci-lint at the pinned version
	@$(GOLANGCI_LINT) version

lint: $(GOLANGCI_LINT) ## Run golangci-lint on the engine module, then the dashboard module
	$(GOLANGCI_LINT) run --config .golangci.yaml
	cd dashboard && $(GOLANGCI_LINT) run --config ../.golangci.yaml

lint-fix: $(GOLANGCI_LINT) ## Run golangci-lint and apply fixes on both modules
	$(GOLANGCI_LINT) run --config .golangci.yaml --fix
	cd dashboard && $(GOLANGCI_LINT) run --config ../.golangci.yaml --fix

security-code: ## Run gosec on the engine module, then the dashboard module
	@echo "Installing gosec $(GOSEC_VERSION) with $$(go env GOVERSION)..."
	@go install github.com/securego/gosec/v2/cmd/gosec@$(GOSEC_VERSION)
	gosec -exclude-dir=.cursor -exclude-dir=dashboard -exclude-dir=licensegen ./...
	cd dashboard && gosec ./...

vulncheck: ## Scan both modules, then verify module checksums
	@echo "Installing govulncheck $(GOVULNCHECK_VERSION) with $$(go env GOVERSION)..."
	@go install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
	chmod +x scripts/vulncheck.sh
	scripts/vulncheck.sh
	go mod verify
	cd dashboard && go mod verify

# The race detector on Linux needs cgo. These packages have no cgo files,
# so that run does not link ONNX Runtime.
ENGINE_RACE_PKGS := \
	./api/... \
	./internal/auth/... \
	./internal/batch/... \
	./internal/config/... \
	./internal/discover/... \
	./internal/grpcapi/... \
	./internal/httpapi/... \
	./internal/metrics/...

test: ## Tests that do not load a session, in both modules
	CGO_ENABLED=0 go test -count=1 ./...
	CGO_ENABLED=1 go test -race -count=1 $(ENGINE_RACE_PKGS)
	cd dashboard && CGO_ENABLED=1 go test -race -count=1 ./...

# These packages have tests that load a session, so they link ONNX Runtime.
ENGINE_RUNTIME_PKGS := \
	./cmd/... \
	./internal/natsapi/... \
	./internal/ort/... \
	./internal/session/...

test-runtime: ## Tests that load a session. ORT_LIB_PATH names the ONNX Runtime library
	@test -f "$(ORT_LIB_PATH)" || { echo "ORT_LIB_PATH must name the ONNX Runtime shared library file" >&2; exit 1; }
	CGO_ENABLED=1 go test -race -count=1 $(ENGINE_RUNTIME_PKGS)

bench: ## Benchmarks for tensor decoding, encoding, tensor buffers, and one session run. Needs ORT_LIB_PATH
	@test -f "$(ORT_LIB_PATH)" || { echo "ORT_LIB_PATH must name the ONNX Runtime shared library file" >&2; exit 1; }
	CGO_ENABLED=1 go test -run '^$$' -bench . -benchmem -count=3 ./internal/batch/ ./internal/session/

quality: lint vet security-code vulncheck test sbom-check ## Lint, vet, gosec, vulnerability scan, test, and SBOM drift

quality-linux-arm64: ## Run vet, lint, vulncheck, and gosec in Linux arm64
	chmod +x scripts/quality-linux.sh
	GOARCH=arm64 scripts/quality-linux.sh

quality-linux-amd64: ## Run vet, lint, vulncheck, and gosec in Linux amd64
	chmod +x scripts/quality-linux.sh
	GOARCH=amd64 scripts/quality-linux.sh

# On Apple Silicon this is the arm64 Linux parity path.
quality-linux: quality-linux-arm64 ## Linux parity path

.PHONY: sbom sbom-check
sbom: ## Regenerate root SBOM documents
	cd licensegen && go run . -root ..

sbom-check: ## Fail if root SBOM documents are stale
	cd licensegen && go test ./...
	cd licensegen && go run . -root .. -check

# Publish one runtime architecture and push it by digest
# docker buildx create --name runtime --driver docker-container --use
runtime-arch: ## Build one runtime architecture and push it by digest
	chmod +x scripts/publish-runtime.sh
	scripts/publish-runtime.sh arch "$(VARIANT)" "$(ARCH)"

runtime-index: ## Assemble the runtime index and copy it to the fork registry
	chmod +x scripts/publish-runtime.sh
	scripts/publish-runtime.sh index "$(VARIANT)"

# Whole runtime commmand list:
# CPU Variant:
# make runtime-arch VARIANT=cpu ARCH=amd64
# make runtime-arch VARIANT=cpu ARCH=arm64
# make runtime-arch VARIANT=cpu ARCH=riscv64
# make runtime-index VARIANT=cpu
# CUDA 12 Variant:
# make runtime-arch VARIANT=cuda12 ARCH=amd64
# make runtime-arch VARIANT=cuda12 ARCH=arm64
# make runtime-index VARIANT=cuda12
# CUDA 13 Variant:
# make runtime-arch VARIANT=cuda13 ARCH=amd64
# make runtime-arch VARIANT=cuda13 ARCH=arm64
# make runtime-index VARIANT=cuda13
# TensorRT 12 Variant:
# make runtime-arch VARIANT=tensorrt12 ARCH=amd64
# make runtime-index VARIANT=tensorrt12
# TensorRT 13 Variant:
# make runtime-arch VARIANT=tensorrt13 ARCH=amd64
# make runtime-arch VARIANT=tensorrt13 ARCH=arm64
# make runtime-index VARIANT=tensorrt13
# QNN Variant:
# make runtime-arch VARIANT=qnn ARCH=arm64
# make runtime-index VARIANT=qnn
# OpenVINO Variant:
# make runtime-arch VARIANT=openvino ARCH=amd64
# make runtime-index VARIANT=openvino
# MIGraphX Variant:
# make runtime-arch VARIANT=migraphx ARCH=amd64
# make runtime-index VARIANT=migraphx