# Changelog

## Unreleased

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