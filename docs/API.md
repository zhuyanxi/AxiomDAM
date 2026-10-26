# HTTP API 0.1

All responses are JSON except file, thumbnail, and metadata-export endpoints. Errors use `{"error":{"code":"...","message":"..."}}`. IDs are UUIDs. Unknown JSON fields are rejected; JSON requests must use `Content-Type: application/json`.

## Authentication

Use `Authorization: Bearer $AXIOMDAM_TOKEN` for CLI integrations. Browser login is `POST /api/session` with `{"token":"..."}`; a successful response sets a private HttpOnly cookie. Cookie-authenticated writes require `Origin` to equal the configured public origin. Do not put keys in query strings. No CORS access is granted.

| Method | Endpoint | Result |
| --- | --- | --- |
| POST | `/api/session` | Session, upload limit, server version; sets a cookie. |
| GET | `/api/session` | Current session status. |
| DELETE | `/api/session` | Invalidates the current cookie session. |
| GET | `/api/library` | Counts, file types, top 60 tags, collections. |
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

Uploading an existing file into a new-version endpoint returns the existing asset when it belongs to that asset's history; it does not create a duplicate or silently activate an old version. A duplicate belonging to another asset is `409`. An existing asset in trash is returned as a duplicate with `deleted_at` populated; it is not implicitly restored.

## Search

`GET /api/assets?q=cover&kind=image&tag=campaign&sort=newest&limit=60&offset=0`

- `q`: keyword/full-text or substring search across titles, descriptions, filenames, and tags; up to 512 bytes.
- `kind`: `image`, `video`, `audio`, `design`, `document`, `archive`, `other`.
- `tag`, `collection`: exact tag or collection UUID.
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

## Sharing And Retention

Creation accepts 1-720 hours and returns `{"share":{...},"url":"..."}`. The URL is shown only once: only the SHA-256 token digest is stored. Sharing snapshots the current immutable version and title. Tokens have 256 bits of entropy. Unknown, expired, revoked, and trashed shares return the same 404. Expired/revoked share metadata is retained for history; the UI lists the latest 100 links.

Trash never deletes originals or versions. It revokes all existing links in the same transaction. Restoring does not reactivate them. There is intentionally no destructive purge or unauthenticated upload API in 0.1.