.PHONY: build frontend docker-images init import gc test test-integration test-log-privacy e2e check dev-up dev-down desktop-dev desktop-build desktop-run desktop-doctor desktop-test desktop-smoke desktop-test-workspace desktop-test-heavy

VERSION ?= 0.1.0
IMAGE_PREFIX ?= axiomdam
BACKEND_IMAGE ?= $(IMAGE_PREFIX)-api
FRONTEND_IMAGE ?= $(IMAGE_PREFIX)-web
PORT ?= 8080
DB_PORT ?= 54328
GC_ARGS ?=
SOURCE ?=
IMPORT_STATE ?=
IMPORT_API_URL ?= http://web:8080
IMPORT_ARGS ?=

frontend:
	npm --prefix web ci
	npm --prefix web run build

build: frontend
	go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o bin/axiomdam ./cmd/axiomdam

docker-images:
	docker build --target backend-runtime --build-arg VERSION=$(VERSION) -t $(BACKEND_IMAGE):$(VERSION) .
	docker build --target frontend-runtime -t $(FRONTEND_IMAGE):$(VERSION) .

init: docker-images
	docker run --rm --user $$(id -u):$$(id -g) -v "$(CURDIR):/workspace" -w /workspace $(BACKEND_IMAGE):$(VERSION) init --port "$(PORT)" --database-port "$(DB_PORT)"

gc:
	docker compose run --rm --no-deps app gc $(GC_ARGS)

import:
	@test -n "$(SOURCE)" || (printf '%s\n' 'Set SOURCE=/path/to/folder' && exit 1)
	@test -d "$(SOURCE)" || (printf '%s\n' 'SOURCE must be a readable directory' && exit 1)
	@test -n "$(IMPORT_STATE)" || (printf '%s\n' 'Set IMPORT_STATE=/path/to/private/checkpoints' && exit 1)
	@source_dir="$$(cd "$(SOURCE)" && pwd -P)" && state_dir="$$(mkdir -p "$(IMPORT_STATE)" && chmod 700 "$(IMPORT_STATE)" && cd "$(IMPORT_STATE)" && pwd -P)" && AXIOMDAM_BACKEND_IMAGE=$(BACKEND_IMAGE) AXIOMDAM_VERSION=$(VERSION) docker compose run --rm --no-deps --user "$$(id -u):$$(id -g)" -v "$$source_dir:$$source_dir:ro" -v "$$state_dir:$$state_dir" app import --source "$$source_dir" --state-dir "$$state_dir" --api-url "$(IMPORT_API_URL)" $(IMPORT_ARGS)

test:
	npm --prefix web test
	go test -race ./internal/blobstore ./internal/config ./internal/datalock ./internal/ingest ./internal/media ./cmd/axiomdam
	cd desktop && go test -race ./...

test-integration:
	@test -n "$(AXIOMDAM_TEST_DATABASE_URL)" || (printf '%s\n' 'Set AXIOMDAM_TEST_DATABASE_URL first' && exit 1)
	go test -race ./internal/catalog ./internal/httpapi

e2e:
	npm --prefix web run test:e2e

test-log-privacy:
	node scripts/check-log-privacy.mjs

check:
	@test -z "$$(gofmt -l cmd internal web/embed.go)" || (gofmt -l cmd internal web/embed.go && exit 1)
	go vet ./cmd/axiomdam ./internal/... ./web
	npm --prefix web run typecheck
	cd desktop && go vet ./...
	cd desktop && go tool mygo vet

desktop-dev:
	cd desktop && go tool mygo dev

desktop-build:
	cd desktop && go tool mygo build $(DESKTOP_BUILD_ARGS)

desktop-run:
	cd desktop && go run .

desktop-doctor:
	cd desktop && go tool mygo doctor

desktop-test:
	cd desktop && go test -race ./...

desktop-smoke:
	cd desktop && go test ./ -run 'TestWorkspaceSmoke' -count=1 -v

desktop-test-workspace:
	cd desktop && go test ./workspace -count=1
	cd desktop && go test ./ -run 'TestWorkspace' -count=1 -v

# Modifying a 2.5 GiB file as a new version; point HEAVY_DIR at a volume with
# at least 8 GB free (the test skips itself otherwise).
desktop-test-heavy:
	@test -n "$(HEAVY_DIR)" || (printf '%s\n' 'Set HEAVY_DIR=/path/on/a/volume/with/8GB-plus-free' && exit 1)
	cd desktop && TMPDIR="$(HEAVY_DIR)" AXIOMDAM_WORKSPACE_HEAVY=1 go test ./ -run TestWorkspaceLargeFileVersion -count=1 -v -timeout 25m

dev-up: docker-images
	AXIOMDAM_BACKEND_IMAGE=$(BACKEND_IMAGE) AXIOMDAM_FRONTEND_IMAGE=$(FRONTEND_IMAGE) AXIOMDAM_VERSION=$(VERSION) docker compose up -d --wait

dev-down:
	docker compose down