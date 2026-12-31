# ViaFrei API — developer entry points. Every target is what CI runs.

GO        ?= go
BIN       := bin/viafrei-api
# A local build is the released version.txt plus -dev; release.yml passes
# the tag's version itself.
VERSION   ?= $(shell tr -d '[:space:]' < version.txt)-dev
COMMIT    ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)
LDFLAGS   := -s -w \
	-X github.com/mavrovde/viafrei-api/internal/buildinfo.version=$(VERSION) \
	-X github.com/mavrovde/viafrei-api/internal/buildinfo.commit=$(COMMIT)

.PHONY: build test test-integration coverage lint openapi-lint local-round generate check-generated fixtures fixtures-verify catalogue report run clean \
	image parity up down logs reset compose-ready compose-test live-e2e docs docs-a11y docs-examples

build: ## Build the binary into bin/
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/viafrei-api

test: ## Unit and handler tests (no container runtime needed)
	$(GO) test -race -shuffle=on -count=1 ./...

# The performance budgets and the sequential-scan check (internal/perf) time
# the queries, so they run alone: beside other packages' databases they
# measure the machine's load, not the query (the budgets stay as they are).
PERF_PKG = ./internal/perf
NON_PERF = $$($(GO) list -tags integration ./... | grep -v '/internal/perf$$')

test-integration: ## Integration tests against a throwaway PostGIS (testcontainers); internal/perf alone after the rest
	$(GO) test -race -count=1 -tags integration $(NON_PERF)
	$(GO) test -race -p 1 -count=1 -tags integration $(PERF_PKG)

coverage: ## Unit + integration + perf + boot profiles merged, gated at 100 % per package (TST-001)
	$(GO) test -count=1 -covermode=atomic -coverpkg=./... -coverprofile=coverage-unit.out ./...
	$(GO) test -count=1 -tags integration -covermode=atomic -coverpkg=./... -coverprofile=coverage-integration.out $(NON_PERF)
	$(GO) test -p 1 -count=1 -tags integration -covermode=atomic -coverpkg=./... -coverprofile=coverage-perf.out $(PERF_PKG)
	scripts/boot-coverage.sh coverage-boot.out
	$(GO) run ./internal/testkit/covergate -min 100 -exclusions test/coverage-exclusions.txt -o coverage.out \
		coverage-unit.out coverage-integration.out coverage-perf.out coverage-boot.out

parity: ## The store's named statements beside the frozen view statements they replaced, as checks-nightly.yml runs them
	scripts/parity-shards.sh coverage-parity.out 6

lint: ## golangci-lint with the repository configuration, over the integration tests too, as CI runs it
	golangci-lint run --build-tags integration --timeout 5m ./...

SPECTRAL = npm exec --yes --ignore-scripts --package=@stoplight/spectral-cli@6.17.0 -- spectral

openapi-lint: ## Spectral over api/openapi.json, as CI runs it: a warning fails, and so does an example that does not validate
	$(SPECTRAL) lint --ruleset .spectral.yaml --fail-severity warn api/openapi.json

local-round: lint openapi-lint check-generated test coverage ## The full local round before a push: what the CI jobs check

generate: ## Regenerate docs/configuration.md, api/openapi.json and the plan check's statement list
	$(GO) run ./cmd/viafrei-api config docs > docs/configuration.md
	$(GO) run ./cmd/viafrei-api openapi > api/openapi.json
	$(GO) run ./internal/plancheck/planlist

check-generated: generate ## Fail when a generated file differs from the committed one
	git diff --exit-code -- docs/configuration.md api/openapi.json internal/plancheck/statements.json

SITE ?= site

docs: ## Build the documentation portal into SITE (default site/), as CI and the Pages release do
	scripts/docs-build.sh $(SITE)

docs-a11y: docs ## Check every page of the built portal against WCAG 2.2 AA and for requests to other hosts (needs Chrome; CHROME_PATH to choose one)
	scripts/docs-a11y.sh $(SITE)
	scripts/docs-offsite.sh $(SITE)

docs-examples: ## Run every documented example against the synthetic fixtures; RECORD=1 rewrites api/examples (DX-003)
	$(GO) test -count=1 -tags integration ./internal/testkit/examplerun $(if $(RECORD),-args -examples.record)

PROFILE ?= tiny
SEED    ?= 1

fixtures: ## Write a synthetic fixture set: make fixtures PROFILE=ci SEED=7 (into testdata/fixtures/PROFILE)
	$(GO) run ./cmd/fixturegen -profile $(PROFILE) -seed $(SEED) -out testdata/fixtures/$(PROFILE)

fixtures-verify: ## Regenerate every recorded set and compare it with test/fixtures/checksums.tsv (TST-014)
	$(GO) run ./cmd/fixturegen -verify test/fixtures/checksums.tsv

WIKI ?= ../viafrei-api.wiki

catalogue: ## Regenerate test/requirements/catalogue.tsv from a wiki checkout: make catalogue WIKI=path
	$(GO) run ./cmd/reqreport catalogue -wiki $(WIKI) > test/requirements/catalogue.tsv.new
	mv test/requirements/catalogue.tsv.new test/requirements/catalogue.tsv

report: ## Requirement report over local unit results: make report (writes requirement-report.md)
	$(GO) test -count=1 -json ./... > test-unit.json
	$(GO) run ./cmd/reqreport check -scope $$(find test/requirements/scope -name '*.txt' | sort -V | tail -n 1) -results unit=test-unit.json -report requirement-report.md

run: build ## Run against VFAPI_DB_URL from the environment
	$(BIN) serve

# ---- container image and the local compose stack (docs/container.md)

IMAGE     ?= viafrei-api:local

image: ## Build the runtime image for this machine's platform
	docker buildx build --load --target runtime --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t $(IMAGE) .

up: ## Build and start the API and the development database; wait until both are healthy
	scripts/compose-guard.sh
	VERSION=$(VERSION) COMMIT=$(COMMIT) docker compose up --detach --build --wait

down: ## Stop the stack and keep the database volume
	docker compose down

logs: ## Follow the stack's logs
	docker compose logs --follow

reset: ## Stop the stack and delete this project's database volume (fixtures reload on the next up)
	docker compose down --volumes --remove-orphans

compose-ready: ## Start the stack, check healthz, readyz and meta, then tear down
	scripts/compose-smoke.sh ready

compose-test: ## Smoke-test the stack: healthz, readyz, meta and a short Schemathesis pass, then tear down
	scripts/compose-smoke.sh

live-e2e: ## Before a release: fuel (ags:, anchor:) and train board refreshes settled by a live refresher of database.pin's release against a provider stub (LIVE_IMAGE=its image, LIVE_SOURCES=its sources/; private image, never CI)
	scripts/live-e2e.sh

clean:
	rm -rf bin
