# Changelog

## Unreleased


## 0.2.0 - 2027-01-01

- Add an optional custom endpoint to Desktop S3 sync for compatible services such as Cloudflare R2, Backblaze B2, and MinIO. Remote endpoints require HTTPS; HTTP is limited to localhost. Existing AWS credentials continue to use the standard provider chain, and the original constructor and default AWS sync-state scope remain compatible.
- Generate bounded JPEG thumbnails for the first page of PDFs and a strict SVG subset. Active originals remain download-only; no SVG scripts, external resources, shell converters, or FFmpeg are run.
- Align the bilingual product overview and roadmap around the separate Desktop/Workspaces and Server products. Document that Desktop cloud sync does not synchronize with the Server catalog.
- Include Cera's bundled font license texts in Server and Desktop release artifacts; update Brotli to v1.2.7 for GO-2026-6888.

## 0.1.0 - 2026-10-26

Initial single-owner, self-hosted release.

- Official Perkeep localdisk storage with chunked files and transactional Postgres deduplication.
- Responsive asset grid/list, tags, custom metadata, favorites, collections, and search filters.
- Immutable version history, exact original downloads, restoration, and recoverable trash.
- Expiring and revocable snapshot shares without exposing the private library.
- Private session login, HTTPS origin enforcement, CSRF protection, rate limits, sandboxed active-file downloads, and bounded image processing.
- Embedded frontend binaries for Linux/macOS amd64/arm64; non-root container deployment.
- Native Desktop app with a local SQLite/Perkeep catalog, Workspaces folder watching, AWS S3 sync, versions, relations, and metadata export.
- Server capacity protection, offline dry-run-first garbage collection, directed asset relationships, resumable CLI folder imports, and paired backup/restore checks.
- Real Postgres/race tests, desktop/mobile browser acceptance with WCAG AA checks, dependency audits, license collection, and a verified backup/restore drill.

### Server Limits at 0.1.0

- One owner and one application instance; sessions reset on restart.
- No destructive purge or automatic blob garbage collection. Disk space is not reclaimed by trashing.
- Metadata edits are last-write-wins; the metadata and collection-membership updates are separate operations.
- JPEG/PNG/GIF/WebP raster thumbnails only; other files remain downloadable originals. There is no video transcoding or PSD/Blender rendering.
- Desktop and Server catalogs do not synchronize with each other. Desktop S3 sync supports AWS S3 only in this release.
- The Server has no background folder watcher or S3 storage backend; Desktop provides Workspaces and AWS S3 sync. There are no importer plugins, AI tagging, or collaboration.
- Internet deployment requires operator-managed DNS, HTTPS reverse proxy, edge limits, and backups.