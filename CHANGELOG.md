# Changelog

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