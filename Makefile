SHELL := /bin/bash

GOCACHE ?= $(CURDIR)/.tmp/go-build
STATICCHECK_CACHE ?= $(CURDIR)/.tmp/staticcheck
GO := env GOCACHE=$(GOCACHE) go
BINARY := bin/chat
TEMPL := tools/templ/bin/templ
SHADCN_TEMPL := tools/shadcn-templ/bin/shadcn-templ
MODD := tools/modd/bin/modd
STATICCHECK := tools/staticcheck/bin/staticcheck
GOVULNCHECK := tools/govulncheck/bin/govulncheck
GO_TOOLS := $(TEMPL) $(SHADCN_TEMPL) $(MODD) $(STATICCHECK) $(GOVULNCHECK)
VERSION ?= dev
COMMIT ?= unknown
BUILD_DATE ?= unknown
LDFLAGS := -s -w \
	-X main.version=$(VERSION) \
	-X main.commit=$(COMMIT) \
	-X main.date=$(BUILD_DATE)

.PHONY: setup tools models dev up down roles run-with-env generate assets fmt vet lint architecture vuln shadcn-templ-latest test test-integration test-contract build build-server docker-build verify

setup: .env
	$(GO) mod download
	$(MAKE) tools
	npm ci
	$(MAKE) models

tools: $(GO_TOOLS)

$(TEMPL): go.mod go.sum Makefile
	mkdir -p $(dir $@)
	env GOBIN=$(CURDIR)/$(dir $@) GOCACHE=$(GOCACHE) go install github.com/a-h/templ/cmd/templ

$(SHADCN_TEMPL): go.mod go.sum Makefile
	mkdir -p $(dir $@)
	env GOBIN=$(CURDIR)/$(dir $@) GOCACHE=$(GOCACHE) go install github.com/axadrn/shadcn-templ/v2/cmd/shadcn-templ

$(MODD): go.mod go.sum Makefile
	mkdir -p $(dir $@)
	env CGO_ENABLED=1 GOBIN=$(CURDIR)/$(dir $@) GOCACHE=$(GOCACHE) go install github.com/cortesi/modd/cmd/modd

$(STATICCHECK): go.mod go.sum Makefile
	mkdir -p $(dir $@)
	env GOBIN=$(CURDIR)/$(dir $@) GOCACHE=$(GOCACHE) go install honnef.co/go/tools/cmd/staticcheck

$(GOVULNCHECK): go.mod go.sum Makefile
	mkdir -p $(dir $@)
	env GOBIN=$(CURDIR)/$(dir $@) GOCACHE=$(GOCACHE) go install golang.org/x/vuln/cmd/govulncheck

.env:
	cp .env.dist .env

# Downloads and verifies the go-anon pseudonymization models of
# CHAT_PSEUDONYMIZATION_LANGUAGES into CHAT_PSEUDONYMIZATION_MODELS_DIR; files
# already present are kept.
models: .env
	$(MAKE) run-with-env CMD="go run ./cmd/chat pseudonymization fetch"

dev: $(MODD)
	$(MAKE) assets
	$(MAKE) generate
	$(MAKE) up
	$(MAKE) roles
	$(MAKE) run-with-env CMD="go run ./cmd/chat migrate up"
	$(MAKE) run-with-env CMD="$(CURDIR)/$(MODD)"

up:
	$(MAKE) run-with-env CMD="docker compose up -d --wait"

down:
	$(MAKE) run-with-env CMD="docker compose down"

roles: .env
	$(MAKE) run-with-env CMD='docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U $${POSTGRES_USER} -d $${POSTGRES_DB} -f /docker-entrypoint-initdb.d/010-ensure-roles.dev.sql'

run-with-env: .env
	@test -n "$(strip $(CMD))" || { echo 'usage: make run-with-env CMD="command"'; exit 1; }
	@set -euo pipefail; \
	set -a; \
	source ./.env; \
	set +a; \
	$(value CMD)

generate: $(TEMPL) $(SHADCN_TEMPL)
	env GOCACHE=$(GOCACHE) $(TEMPL) generate
	$(SHADCN_TEMPL) bundle --silent

assets:
	npm run assets:vendor
	npm run css:build

# The shadcn-templ primitives in http/ui keep their upstream formatting.
fmt: $(TEMPL)
	$(GO) fmt ./...
	for path in internal/adapter/driving/http/*.templ internal/adapter/driving/http/components; do $(TEMPL) fmt "$$path" || exit 1; done

vet:
	$(GO) vet ./...

lint: $(STATICCHECK)
	env GOCACHE=$(GOCACHE) STATICCHECK_CACHE=$(STATICCHECK_CACHE) $(STATICCHECK) ./...

architecture:
	env GOCACHE=$(GOCACHE) ./scripts/check-core-dependencies.sh

vuln: $(GOVULNCHECK)
	env GOCACHE=$(GOCACHE) $(GOVULNCHECK) ./...

shadcn-templ-latest:
	@update=$$($(GO) list -m -u -f '{{with .Update}}{{.Version}}{{end}}' github.com/axadrn/shadcn-templ/v2); \
	if [ -n "$$update" ]; then echo "github.com/axadrn/shadcn-templ/v2 $$update is available"; exit 1; fi

test:
	$(GO) test ./...

# -count=1 because the result depends on a database the Go test cache cannot see.
test-integration:
	@set -euo pipefail; \
	trap 'docker compose --profile test stop postgres-test; docker compose --profile test rm -f -v postgres-test' EXIT; \
	docker compose --profile test up -d --wait postgres-test; \
	test_port="$${POSTGRES_TEST_PORT:-55439}"; \
	CHAT_TEST_DATABASE_URL="postgres://chat:chat@localhost:$${test_port}/chat?sslmode=disable" \
		$(GO) test -count=1 -tags=integration ./internal/adapter/driven/persistence

COVENANT_DIR ?= ../app-covenant

test-contract: assets generate
	./scripts/test-contract.sh "$(COVENANT_DIR)"

build: assets generate
	$(MAKE) build-server

build-server:
	mkdir -p $(dir $(BINARY))
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/chat

docker-build:
	docker build \
		--build-arg VERSION=$(VERSION) \
		--build-arg COMMIT=$(COMMIT) \
		--build-arg BUILD_DATE=$(BUILD_DATE) \
		-t chat:local .

verify: assets generate fmt vet lint architecture vuln test test-integration
	$(MAKE) build-server
