# Changelog

## Unreleased

- Add **workspaces** to the desktop app: bind a local folder to the library and a background watcher imports the files already there, adds new files, turns edits into new asset versions (SHA-256 checked, so touches keep the asset) and marks files that disappear as missing without trashing them. Each workspace keeps its own collection and is managed in Settings → Workspaces and the sidebar (open folder, rescan, pause/resume, remove, import progress). A corrupt workspace store disables workspaces for that run without blocking the library. Covered by unit tests, real-store integration tests, an end-to-end smoke test and a 2.5 GiB file-version test.
- Replace the Wails v3.1.0 desktop shell with MyGo v1.0.0-beta.6, then move it from MyGo's webview mode to **native UI mode**: the window is drawn by MyGo from Go, with no HTML, JavaScript, frontend build, webview or loopback HTTP server. The workbench (grid/list library, search and filters, asset inspector with previews, metadata, tags, custom fields, collections, versions and relations, import with drag and drop, bulk actions, trash, local storage and AWS sync settings, metadata export) calls the SQLite catalog, Perkeep blob store and cloud sync manager in-process through `desktop/native_bridge.go`; `go tool mygo build` packages the native app. Share-link creation/preview and in-app audio/PDF previews remain webview/Web-deployment features.
- Remove the webview-era desktop pieces: React frontend, generated TypeScript client, chunked JS upload bridge and the token-protected loopback asset server.

- Remove share URLs and request headers from Nginx access logs, suppress request-context error logs, and add a log-privacy regression gate. Historical external logs still require operator review and affected-link revocation.
- Add `make init PORT=... DB_PORT=...` and correct both quick-start guides.
- Report filesystem capacity in the API/workbench, warn before exhaustion, and reject new uploads when the free-space/inode reserve is low.
- Add offline dry-run-first GC, explicit backup confirmation, optional trash retention, shared-chunk verification, data/catalog identity checks, and exclusive maintenance locks. No automatic or HTTP permanent deletion is introduced.
- Add private directed asset relationships (`derived_from`, `used_in`), provenance cycle protection, incoming/outgoing navigation, export, and backup/restore verification.
- Add exact AND-composable custom-field filters and bounded top-value JSONB facets for active assets.
- Add resumable, sorted local-folder imports with read-only traversal, SHA-256 deduplication, per-file durable checkpoints, and changed-file version handling.
- Add migration 002 for catalog identity and migration 003 for relationships. Keep the data directory paired with its database across restores; first upgrade binds an existing complete store before maintenance is permitted.

## 0.1.0 - 2026-10-26

Initial single-owner, self-hosted release.

- Official Perkeep localdisk storage with chunked files and transactional Postgres deduplication.
- Responsive asset grid/list, tags, custom metadata, favorites, collections, and search filters.
- Immutable version history, exact original downloads, restoration, and recoverable trash.
- Expiring and revocable snapshot shares without exposing the private library.
- Private session login, HTTPS origin enforcement, CSRF protection, rate limits, sandboxed active-file downloads, and bounded image processing.
- Embedded frontend binaries for Linux/macOS amd64/arm64; non-root container deployment.
- Real Postgres/race tests, desktop/mobile browser acceptance with WCAG AA checks, dependency audits, license collection, and a verified backup/restore drill.

### Limits

- One owner and one application instance; sessions reset on restart.
- No destructive purge or automatic blob garbage collection. Disk space is not reclaimed by trashing.
- Metadata edits are last-write-wins; the metadata and collection-membership updates are separate operations.
- JPEG/PNG/GIF/WebP thumbnail support. Other files remain downloadable originals; no video transcoding or PSD/Blender rendering.
- No importer plugins, local folder watcher, cloud sync, AI tagging, S3 backend, or collaboration.
- Internet deployment requires operator-managed DNS, HTTPS reverse proxy, edge limits, and backups.