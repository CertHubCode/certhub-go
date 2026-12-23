.PHONY: help update generate check test test-live lint fmt version

# =============================================================================
# certhub-go: Go SDK for the public CertHub API.
#
#   make update     copy the public specs from a certhub-python checkout and regenerate
#   make generate   regenerate api/ and apis_gen.go from the committed specs/ (no network)
#   make check      CI: fail when the generated code is not what specs/ generate
#   make test       unit tests (fake CertHub, no network) and generator tests
#   make test-live  against a real environment, see live_test.go
#
# The generator lives in its own module (tools/), so customers never download it.
# =============================================================================

.DEFAULT_GOAL := help
PYTHON ?= ../certhub-python
GO ?= go

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

update: ## Copy schemas/ and apis.toml from certhub-python (PYTHON=<checkout>) and regenerate
	@test -f $(PYTHON)/apis.toml || (echo "No certhub-python checkout at $(PYTHON): make update PYTHON=<path>" >&2; exit 1)
	cp $(PYTHON)/schemas/*.json specs/
	cp $(PYTHON)/apis.toml specs/apis.toml
	git -C $(PYTHON) rev-parse HEAD > specs/SOURCE
	$(MAKE) generate
	@git --no-pager diff --stat -- specs api apis_gen.go || true

generate: ## Regenerate api/ and apis_gen.go from specs/ (no network)
	cd tools && $(GO) run ./gen -root ..

check: ## Fail if the committed generated code is not what specs/ generate
	cd tools && $(GO) run ./gen -root .. -check

test: ## Unit tests (no network) and generator tests
	$(GO) test -race ./...
	cd tools && $(GO) test ./...

test-live: ## Live tests (CERTHUB_API_KEY, CERTHUB_ENVIRONMENT, CERTHUB_LIVE_PRODUCT_ID; CERTHUB_LIVE_WRITE=1 to write)
	CERTHUB_LIVE=1 $(GO) test -run Live -v -count=1 .

lint: ## gofmt and go vet
	@test -z "$$(gofmt -l .)" || (gofmt -l .; echo "Run make fmt" >&2; exit 1)
	$(GO) vet ./...
	cd tools && $(GO) vet ./...

fmt: ## gofmt -w
	gofmt -w .

version: ## Print the SDK version (Version in client.go)
	@grep -E '^const Version' client.go | cut -d'"' -f2
