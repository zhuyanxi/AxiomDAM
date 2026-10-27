.PHONY: build frontend docker-images init gc test test-integration test-log-privacy e2e check dev-up dev-down

VERSION ?= 0.1.0
IMAGE_PREFIX ?= axiomdam
BACKEND_IMAGE ?= $(IMAGE_PREFIX)-api
FRONTEND_IMAGE ?= $(IMAGE_PREFIX)-web
PORT ?= 8080
DB_PORT ?= 54328
GC_ARGS ?=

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

test:
	npm --prefix web test
	go test -race ./internal/blobstore ./internal/config ./internal/datalock ./internal/media ./cmd/axiomdam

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

dev-up: docker-images
	AXIOMDAM_BACKEND_IMAGE=$(BACKEND_IMAGE) AXIOMDAM_FRONTEND_IMAGE=$(FRONTEND_IMAGE) AXIOMDAM_VERSION=$(VERSION) docker compose up -d --wait

dev-down:
	docker compose down