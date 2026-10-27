# HTTP API 0.1

All responses are JSON except file, thumbnail, and metadata-export endpoints. Errors use `{"error":{"code":"...","message":"..."}}`. IDs are UUIDs. Unknown JSON fields are rejected; JSON requests must use `Content-Type: application/json`.

## Authentication

Use `Authorization: Bearer $AXIOMDAM_TOKEN` for CLI integrations. Browser login is `POST /api/session` with `{"token":"..."}`; a successful response sets a private HttpOnly cookie. Cookie-authenticated writes require `Origin` to equal the configured public origin. Do not put keys in query strings. No CORS access is granted.

| Method | Endpoint | Result |
| --- | --- | --- |
| POST | `/api/session` | Session, upload limit, server version; sets a cookie. |
| GET | `/api/session` | Current session status. |
| DELETE | `/api/session` | Invalidates the current cookie session. |
| GET | `/api/library` | Counts, file types, top 60 tags, custom-field facets, collections, and storage capacity. |
| GET | `/api/storage` | Authenticated filesystem capacity, free bytes/inodes, usage and warning state. |
| GET | `/api/assets` | Filtered paginated assets. |
| POST | `/api/assets` | One multipart `file`; creates or deduplicates an asset. |
| GET / PATCH / DELETE | `/api/assets/{id}` | Fetch / replace metadata / move to trash. |
| POST | `/api/assets/{id}/restore` | Restore from trash; old shares stay revoked. |
| GET | `/api/assets/{id}/file` | Current original; `?download=1` forces attachment. |
| GET | `/api/assets/{id}/thumbnail` | JPEG thumbnail, or 404 if unavailable. |
| GET / POST | `/api/assets/{id}/versions` | History / import one new multipart `file`. |
| GET | `/api/assets/{id}/versions/{version}/file` | Exact immutable original. |
| PUT | `/api/assets/{id}/current-version` | `{"version_id":"..."}`. |
| POST | `/api/collections` | `{"name":"..."}`. |
| DELETE | `/api/collections/{id}` | Remove collection; keep its assets. |
| PUT | `/api/assets/{id}/collections` | Replace membership with `{"collection_ids":["..."]}`. |
| GET / POST | `/api/assets/{id}/relations` | Incoming/outgoing relationships / add `{"target_id":"...","kind":"derived_from"}`. |
| DELETE | `/api/assets/{id}/relations/{relation}` | Unlink a relationship from either endpoint without deleting assets. |
| GET / POST | `/api/assets/{id}/shares` | List shares / create share with `{"expires_in_hours":168}`. |
| DELETE | `/api/assets/{id}/shares/{share}` | Revoke a share permanently. |
| GET | `/api/export` | Streaming `application/x-ndjson` metadata snapshot. |
| GET | `/api/public/shares/{token}` | Public pinned title/version, without private tags or fields. |
| GET | `/api/public/shares/{token}/file` | Public original, enforcing expiry/revocation. |
| GET | `/api/public/shares/{token}/thumbnail` | Public thumbnail with the same checks. |
| GET | `/healthz`, `/readyz` | Liveness / database readiness, no authentication. |

File/thumbnail requests may specify `?version={UUID}` to avoid following current-version changes. File downloads support Range, ETag, and conditional requests, but use `Cache-Control: no-store` so revocation is checked on each new request. In-progress downloads cannot be recalled.

## Upload

```sh
curl --fail-with-body -H "Authorization: Bearer $AXIOMDAM_TOKEN" \
  -F 'file=@cover.png' http://localhost:8080/api/assets
```

Supply `?collection_id={UUID}` to attach an imported asset to a collection. Send exactly one multipart part named `file`; metadata is a separate request. Uploads are bounded to the configured limit, two concurrent jobs, and one image decoder. Empty files are rejected. Responses are `201` for a new asset/version and `200` for duplicates, with `{"asset":{...},"duplicate":false}`. SHA-256 uniqueness and advisory locks prevent duplicate records during concurrent uploads.

Trusted import clients may include `X-Content-SHA256: <64 lowercase hex characters>`. The server compares it with the bytes actually received before creating metadata; mismatch returns `400 source_changed`. The immutable uploaded chunks may remain unreferenced and are eligible for offline GC.

Uploading an existing file into a new-version endpoint returns the existing asset when it belongs to that asset's history; it does not create a duplicate or silently activate an old version. A duplicate belonging to another asset is `409`. An existing asset in trash is returned as a duplicate with `deleted_at` populated; it is not implicitly restored.

## Local Folder Import

Use the CLI image's `import` command through `make import`:

```sh
make dev-up
make import SOURCE="$HOME/Creative Assets" IMPORT_STATE="$HOME/.local/state/axiomdam/creative-assets" IMPORT_ARGS=--dry-run
make import SOURCE="$HOME/Creative Assets" IMPORT_STATE="$HOME/.local/state/axiomdam/creative-assets"
```

The source is recursively scanned in sorted relative-path order. Regular files are streamed one at a time; symlinks and non-regular files are skipped. The source mount is read-only. Imports calculate SHA-256, use the normal server deduplication path, and atomically append/fsync a private JSONL checkpoint after each successful asset. Keep the state directory outside the source and backed up separately; permissions must be private. A checkpoint binds to the canonical source path, API origin, library identity, and collection. Reusing it for a different source/destination is refused.

Rerunning skips a file only when its path, size, hash, and checkpointed server asset still match. If an imported file changes, a source-owned asset gets a new immutable version. If the original import only deduplicated against an unrelated existing asset, a later changed source creates its own asset rather than changing the unrelated asset's history. A permanently purged checkpoint asset is imported again. Interrupted uploads are safe to retry; server-side content hashes deduplicate a request that succeeded just before a client/checkpoint interruption. A final incomplete checkpoint line is truncated on restart; malformed complete records stop the import for manual inspection.

`AXIOMDAM_TOKEN` comes from `.env` and is never echoed. `make import` defaults `IMPORT_API_URL` to `http://web:8080`; set `IMPORT_API_URL=https://assets.example.com` for a remote server. Plain HTTP is accepted only for localhost or the private Compose service `web`. `IMPORT_ARGS='--collection-id UUID'` attaches new assets to a collection. The default scans and uploads; `--dry-run` prints only file count and bytes, and never contacts the API or creates checkpoint state. The command continues after per-file errors, returns a nonzero exit, and retries failed files on the next run. Do not edit the checkpoint manually.

## Search

`GET /api/assets?q=cover&kind=image&tag=campaign&sort=newest&limit=60&offset=0`

- `q`: keyword/full-text or substring search across titles, descriptions, filenames, and tags; up to 512 bytes.
- `kind`: `image`, `video`, `audio`, `design`, `document`, `archive`, `other`.
- `tag`, `collection`: exact tag or collection UUID.
- `field.<key>=<value>`: exact custom-field match. Repeat with different keys to combine filters using AND; a key may appear only once. Up to 10 fields; keys are limited to 64 characters and values to 1000. Values are compared exactly as stored, including spaces and punctuation.
- `favorite=true`, `shared=true`, `trash=true`: optional scopes. Trash replaces the default active-asset scope.
- `after`, `before`: RFC3339 timestamps, inclusive lower and exclusive upper bounds on import time.
- `sort`: `newest` (default), `oldest`, `name`, `size`, `updated`. Ordering has a stable asset-ID tie breaker.
- `limit`: 1-100; `offset`: 0-1000000. Results include `items`, `total`, `limit`, `offset`. The count and page use one repeatable-read snapshot. Page offsets can still shift between separate requests if assets change.

## Metadata

PATCH replaces the complete editable metadata object. It does not merge omitted fields. Current behavior is last-write-wins: fetch current metadata before updating it, and avoid simultaneous editing in different tabs.

```json
{
  "title": "Summer cover",
  "description": "Campaign artwork",
  "tags": ["campaign", "approved"],
  "fields": {"author": "Studio", "license": "Owned"},
  "favorite": true
}
```

Titles: 1-240 characters. Description: at most 10000. Up to 30 tags (1-64 characters each, trimmed and deduplicated) and 30 string fields (keys 1-64, values up to 1000). Collection membership is separate, with at most 30 collections per asset. Trashed assets must be restored before editing or adding versions.

## Custom Field Facets

`GET /api/library` includes `field_facets`: up to 30 active custom-field keys, each with up to 30 most-common exact string values and counts. Facets exclude trashed assets. Ordering is deterministic by field frequency, field name, value frequency, then value. Fields are aggregated independently; other active search filters are not applied to these counts. Use `field.<key>=<value>` on `/api/assets` to filter exact JSONB values. The response is intentionally bounded; a high-cardinality field's less-common values may still be filtered through the API even if not listed in facets.

## Asset Relationships

Relationships are directed between assets. `export derived_from source` records provenance; `material used_in project` records use in a project file that is itself an asset. There is no separate project entity or graph database. Existing version history and collection membership keep their existing meanings.

Creation requires two distinct active assets. Supported kinds are `derived_from` and `used_in`. The source is the asset ID in the endpoint. Duplicates return `409 relation_exists`; a derivation cycle returns `409 relation_cycle`, including concurrent attempts. Invalid kinds/self-links return `400 invalid_relation`; missing or trashed endpoints return 404. Cycles are prohibited for provenance, not for general `used_in` references.

GET returns both directions, with `id`, `source_id`, `target_id`, `kind`, current source/target titles, deleted flags, and creation time. The owner can navigate either endpoint or unlink it. Soft deletion retains relation history, marked as in trash; restore reactivates the existing endpoint without creating new edges. Explicit offline permanent purge removes all touching edges by foreign-key cascade; the preview reports the number of removed relationships. An edge is a reference to an asset identity, not a version snapshot.

All relationship endpoints require owner authentication. Public shares never return relations or related asset IDs. Metadata export adds each source asset's outgoing `relations` array once, while PostgreSQL backups preserve the complete graph. A link does not copy blob bytes or change deduplication.

## Sharing And Retention

Creation accepts 1-720 hours and returns `{"share":{...},"url":"..."}`. The URL is shown only once: only the SHA-256 token digest is stored. Sharing snapshots the current immutable version and title. Tokens have 256 bits of entropy. Unknown, expired, revoked, and trashed shares return the same 404. Expired/revoked share metadata is retained for history; the UI lists the latest 100 links.

Moving to trash never deletes originals or versions. It revokes all existing links in the same transaction; restoring does not reactivate them. There is no HTTP purge API or anonymous upload API. Operators may explicitly purge old trash through the offline `gc` command after verifying a paired backup; see the operations guide. Low filesystem space/inodes causes uploads to return `507 storage_full`; reads remain available.