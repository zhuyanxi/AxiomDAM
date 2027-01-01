# AxiomDAM

[English](README.md) | [简体中文](README.zh-CN.md)

A self-hosted creative asset library. Your originals stay in an official Perkeep content-addressed store; your titles, tags, custom fields, collections, versions, and shares live in Postgres.

## Included In 0.1

- Streaming uploads, SHA-256 deduplication, and Perkeep chunked storage.
- Resumable local-folder imports with read-only scanning and durable checkpoints.
- Responsive grid/list views, favorites, collections, tags, custom fields, and bulk actions.
- Search across titles, filenames, descriptions, and tags; type, tag, collection, and date filters.
- Exact custom-field filtering with aggregated, bounded facets.
- EXIF-oriented JPEG/PNG/GIF/WebP thumbnails plus bounded first-page PDF and SVG-subset thumbnails. Video and audio playback for browser-supported formats.
- Immutable version history, original downloads with HTTP Range, and version restoration.
- Directed `derived_from` and `used_in` asset relationships with incoming/outgoing navigation and provenance cycle protection.
- Expiring, revocable share links pinned to a specific version and title.
- Recoverable trash; trashing permanently revokes existing share links.
- Filesystem capacity warnings and offline, dry-run-first garbage collection with explicit trash retention.
- Private owner login, HttpOnly sessions, CSRF protection, bounded uploads, rate limits, and metadata export.

The Server/Web product is a **single-owner, single-instance** service. It does not implement collaboration, background filesystem watching, AI analysis, cloud importers, Adobe plugins, S3 storage, or graph databases. Desktop has its own local-first catalog, watched-folder Workspaces, and optional S3-compatible sync; it does not connect to or sync with the Server catalog. Perkeep's official storage libraries are embedded; a separate Perkeep daemon is not required. Postgres is the Server's authoritative search index. Unsupported formats are preserved as downloadable originals, not converted into misleading previews.

## Quick Start

Requirements: Docker with Compose v2 and GNU Make. Node.js is not required for the container workflow; Docker builds both images.

```sh
make docker-images
make init
docker compose up -d --wait
```

`make init` creates the private `.env` after building the images, running the initializer as your current host user so the file remains yours. To build only, run `make docker-images VERSION=0.2.0`.

### Run the Published Server Images

Download and extract the matching `axiomdam_0.2.0_<os>_<arch>.tar.gz` from [GitHub Releases](https://github.com/zhuyanxi/AxiomDAM/releases). In the extracted directory, generate private credentials and start the published containers without building locally:

```sh
./axiomdam init
AXIOMDAM_VERSION=v0.2.0 \
AXIOMDAM_BACKEND_IMAGE=ghcr.io/zhuyanxi/axiomdam-api \
AXIOMDAM_FRONTEND_IMAGE=ghcr.io/zhuyanxi/axiomdam-web \
docker compose up -d --wait
```

Compose pulls the images automatically when they are not present locally. Anonymous pulls require both GHCR packages to be **Public**. After the first publish, check each package page and, if needed, change its visibility in package settings. This change cannot be reversed. Until a package is public, authenticate to GHCR with a token that has `read:packages` permission.

## Desktop GUI

The MyGo v1.0.0-beta.6 desktop app uses MyGo's **native UI mode**: MyGo draws the window from Go, with no webview and no frontend build. It stores its SQLite catalog and Perkeep blobs on this computer and does not use the HTTP API service or PostgreSQL. Local folders can be bound as **Workspaces**, where a watcher imports new files and turns edits into new asset versions automatically. Optional S3-compatible sync supports AWS S3, R2, B2, and MinIO endpoints, uses the standard AWS credential chain, and detects concurrent-edit conflicts. The desktop library also generates bounded PDF first-page and SVG-subset thumbnails. Build/run steps, endpoint configuration, and S3 permissions are in [desktop/README.md](desktop/README.md). Desktop share links are a Web-deployment feature; use the server deployment for links accessible on other devices.

## Screenshots

| Asset library | Version history |
| --- | --- |
| ![AxiomDAM desktop asset library](docs/images/library-grid.png) | ![Immutable asset version history](docs/images/asset-versions.png) |

| Asset provenance | Watched workspaces |
| --- | --- |
| ![Directed asset provenance relationships](docs/images/asset-provenance.png) | ![Desktop workspaces monitoring local folders](docs/images/workspaces.png) |

## Import Local Folders

After the stack is running, scan a folder and import its files through the API:

```sh
make import SOURCE="$HOME/Creative Assets" IMPORT_STATE="$HOME/.local/state/axiomdam/creative-assets" IMPORT_ARGS=--dry-run
make import SOURCE="$HOME/Creative Assets" IMPORT_STATE="$HOME/.local/state/axiomdam/creative-assets"
```

The source is read-only. Checkpoint state is private, must live outside the source folder, and is bound to the source path, API origin, library, and collection. Re-running skips unchanged files; changed files created by this import become new versions. Files that only deduplicated against another existing asset remain independent if their contents later change. Removing a source file never deletes a library asset. See [docs/API.md](docs/API.md#local-folder-import) for failure recovery and options.

Open `http://localhost:8080`. The access key is `AXIOMDAM_TOKEN` in the generated `.env`. This file is private (`0600`), ignored by Git and Docker, and is never overwritten by `init`. Do not publish it. Choose other ports with `make init PORT=8188 DB_PORT=54330` instead of `make init` before initialization; no local Go binary is required.

For a downloaded release binary, run `./axiomdam init` and `docker compose up -d db --wait`, then `./axiomdam serve`. No Node.js is needed: the frontend is embedded in the binary. Keep the generated `.env` in the working directory, or supply environment variables directly.

## Development And Tests

Import a local folder through the API. Choose a checkpoint directory outside the source; it stores only file metadata and server asset IDs, not file contents.

```sh
make dev-up
make import SOURCE="$HOME/Creative Assets" IMPORT_STATE="$HOME/.local/state/axiomdam/creative-assets" IMPORT_ARGS=--dry-run
make import SOURCE="$HOME/Creative Assets" IMPORT_STATE="$HOME/.local/state/axiomdam/creative-assets"
```

The scanner is read-only, skips symlinks, hashes files, deduplicates through the API, and resumes from a private checkpoint. Changed files become new versions only when the original path owns that asset; otherwise they create a separate asset. See [docs/API.md](docs/API.md#local-folder-import) for recovery and collection options.

Removing a source file never deletes a library asset. To import into a remote HTTPS deployment, set `IMPORT_API_URL=https://assets.example.com`.

```sh
docker compose up -d db --wait
./bin/axiomdam serve
```

The Go server serves the production frontend. During frontend development, Vite can proxy to the Go server, but browser writes intentionally require the configured origin. Use the production build on the configured public URL for full authenticated workflows.

```sh
make test
AXIOMDAM_TEST_DATABASE_URL='postgres://axiomdam:YOUR_PASSWORD@localhost:54328/axiomdam?sslmode=disable' make test-integration
npm --prefix web exec playwright install chromium
npm --prefix web run test:e2e
make check
node scripts/backup-drill.mjs
```

Postgres integration tests create isolated temporary schemas and require permission to create schemas. Tests never truncate an existing catalog. Browser tests use the configured running application, import uniquely named assets, and move those test assets to trash afterward. Use a dedicated database for fully disposable tests. See [docs/OPERATIONS.md](docs/OPERATIONS.md) for backup, restore, public HTTPS deployment, and upgrades, and [docs/API.md](docs/API.md) for the HTTP contract.

For browser acceptance tests, first run `make dev-up`; the test browser uses the same-origin Nginx frontend and its `/api` proxy. For native backend development, `docker compose up -d db --wait` and `./bin/axiomdam serve` still expose the embedded frontend. Local-folder imports are resumable and read-only; removing files from the source never deletes DAM assets. See [docs/API.md](docs/API.md#local-folder-import) for checkpoint and recovery behavior.

The optional restore drill requires the local Compose installation and briefly stops application writes. It creates an isolated disposable project, verifies restored metadata, asset relationships, share state, and original SHA-256, then removes only its own containers and volumes. Its two fixtures are moved to trash in the source library. Run it on an acceptance deployment to avoid adding test data to a personal library.

## Configuration

| Variable | Default / Requirement |
| --- | --- |
| `AXIOMDAM_TOKEN` | Required; at least 32 characters. `init` generates 256 random bits. |
| `DATABASE_URL` | Required for native mode; Compose uses its private Postgres service. |
| `AXIOMDAM_PUBLIC_URL` | `http://localhost:8080`; HTTPS required for non-loopback hosts. |
| `AXIOMDAM_ADDR` | `127.0.0.1:8080`; Compose binds internally to `0.0.0.0:8080`. |
| `AXIOMDAM_DATA_DIR` | `./data`; Compose uses a persistent `/data` volume. |
| `AXIOMDAM_MAX_UPLOAD_MB` | `512`; configurable from 1 to 2048. |
| `AXIOMDAM_MIN_FREE_MB` | `1024`; free-space floor plus staged/CAS copies of two concurrent uploads, configurable from 64 to 1048576. |
| `AXIOMDAM_STORAGE_WARN_PERCENT` | `85`; usage warning threshold, configurable from 50 to 99. |
| `AXIOMDAM_PORT` | Compose host port, `8080`. Bound to loopback only. |
| `POSTGRES_PORT` | Compose local Postgres port, `54328`. Bound to loopback only. |
| `AXIOMDAM_VERSION` | Compose image tag, `0.2.0`. |
| `AXIOMDAM_BACKEND_IMAGE` | Backend image name, `axiomdam-api`. |
| `AXIOMDAM_FRONTEND_IMAGE` | Frontend image name, `axiomdam-web`. |
| `AXIOMDAM_TRUST_PROXY_HEADERS` | `false`; Compose enables it only for its private Nginx-to-API hop. |

`make docker-images` builds both local images using the same version. Compose runs these images directly and never builds them implicitly; `make dev-up` builds both images and starts the stack. Only the Nginx frontend and Postgres ports are bound to host loopback; the API is reachable only on the Compose network. Environment variables override `.env`. Migrations run transactionally at startup under a database advisory lock. Sessions last 12 hours and are invalidated when the app restarts. Keep exactly one application instance running.

## Release

CI verifies Go tests with Postgres, the frontend production build, browser workflows, and dependency vulnerabilities. Tagging `v*` builds Linux/macOS server binaries, native desktop packages (macOS/Windows/Linux), checksum files, third-party notices, and separate `axiomdam-api` and `axiomdam-web` OCI images in GitHub Container Registry. Publishing requires your own Git repository and GitHub Actions credentials; no external publication happens during local setup.

## License, Brand, And Contributing

MIT licensed; see [LICENSE](LICENSE). Third-party components retain their respective licenses; see [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). The MIT License does not grant trademark or official-branding rights; modified distributions and third-party services must follow [TRADEMARK.md](TRADEMARK.md). This project is maintained on a best-effort basis; see [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.