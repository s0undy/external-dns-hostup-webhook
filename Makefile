# Makefile

# Tools
GO_FUMPT = mvdan.cc/gofumpt@latest
GO_LINT = github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
GO_TEST = gotest.tools/gotestsum@latest
GO_LICENSE = github.com/google/go-licenses/v2@latest

LICENSES_IGNORE_LIST = $(shell cat licenses/ignore-list.txt)

ARTIFACT_NAME = external-dns-hostup-webhook
TARGET = build/bin/$(ARTIFACT_NAME)

REGISTRY ?= git.josefssonit.se/s0undy
IMAGE_NAME ?= external-dns-hostup-webhook
IMAGE_TAG ?= localbuild
IMAGE = $(REGISTRY)/$(IMAGE_NAME):$(IMAGE_TAG)

VERSION = $(shell git describe --tags --abbrev=0 2>/dev/null || echo dev)
GITSHA = $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
LDFLAGS = -X 'main.Version=$(VERSION)' -X 'main.Gitsha=$(GITSHA)'

##@ General

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-22s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

.PHONY: show
show: ## Show variables
	@echo "ARTIFACT_NAME = $(ARTIFACT_NAME)"
	@echo "VERSION       = $(VERSION)"
	@echo "GITSHA        = $(GITSHA)"
	@echo "IMAGE         = $(IMAGE)"

##@ Documentation

README.md: README.tmpl.md
	./scripts/generate_readme.sh $(VERSION)

.PHONY: generate-readme
generate-readme: README.md ## Generate README.md from its template

##@ Code analysis

.PHONY: fmt
fmt: ## Run gofumpt against code.
	go run $(GO_FUMPT) -w .

.PHONY: vet
vet: ## Run go vet against code.
	go vet ./...

.PHONY: lint
lint: ## Run golangci-lint against code.
	go run $(GO_LINT) run --timeout 2m

.PHONY: static-analysis
static-analysis: lint vet ## Run static analysis against code.

##@ Go

.PHONY: clean
clean: ## Clean the build directory
	rm -rf ./dist ./build ./site

.PHONY: build
build: ## Build the default binary
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o $(TARGET) ./cmd/webhook

.PHONY: build-arm64
build-arm64: ## Build the ARM64 binary
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
		go build -ldflags "$(LDFLAGS)" -o $(TARGET)-arm64 ./cmd/webhook

.PHONY: build-amd64
build-amd64: ## Build the AMD64 binary
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
		go build -ldflags "$(LDFLAGS)" -o $(TARGET)-amd64 ./cmd/webhook

.PHONY: run
run: build ## Run the binary on local machine
	$(TARGET)

.PHONY: all
all: unit-test build ## Run the unit tests and build the binary

##@ Docker

.PHONY: docker-build
docker-build: build-arm64 build-amd64 ## Build images for all platforms
	docker buildx build \
		--platform linux/amd64,linux/arm64 \
		-t $(IMAGE) \
		-f localbuild.Dockerfile \
		.

.PHONY: docker-all
docker-all: build-arm64 build-amd64 ## Build and push images
	docker buildx build \
		--platform linux/amd64,linux/arm64 \
		-t $(IMAGE) \
		-f localbuild.Dockerfile \
		--push .

##@ Test

.PHONY: unit-test
unit-test: ## Run unit tests
	mkdir -p build/reports
	go run $(GO_TEST) --format pkgname \
		--junitfile build/reports/unit-test.xml -- \
		-race ./... -count=1 -short -cover -coverprofile \
		build/reports/unit-test-coverage.out

##@ Release

.PHONY: release-check
release-check: ## Build a snapshot release without publishing it
	REGISTRY=$(REGISTRY) IMAGE_NAME=$(IMAGE_NAME) \
	SOURCE_URL=https://git.josefssonit.se/s0undy/$(IMAGE_NAME) \
		goreleaser release --snapshot --clean --skip=publish \
		$(RELEASE_FLAGS)

##@ License

.PHONY: license-check
license-check: ## Run go-licenses check against code.
	go run $(GO_LICENSE) check --include_tests \
		--ignore "$(LICENSES_IGNORE_LIST)" ./...

.PHONY: license-report
license-report: ## Create licenses report against code.
	mkdir -p build/reports/licenses
	go run $(GO_LICENSE) report --include_tests \
		--ignore "$(LICENSES_IGNORE_LIST)" ./... \
		> build/reports/licenses/licenses-list.csv
