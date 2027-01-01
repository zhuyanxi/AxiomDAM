# Operations

## Public HTTPS Deployment

1. Run `axiomdam init` on the server and keep `.env` private. Set `AXIOMDAM_PUBLIC_URL=https://assets.example.com` to your real hostname. Leave the Compose host binding on `127.0.0.1`.
2. Build both images with `make docker-images`, then start with `docker compose up -d --wait`. Compose does not build images. Point a host-managed HTTPS reverse proxy at the Nginx frontend on `127.0.0.1:8080` (or your configured `AXIOMDAM_PORT`). Preserve the browser's Origin header. The API is private to the Compose network; do not publish its port.
3. A minimal Caddy site is:

```caddyfile
assets.example.com {
    request_body {
        max_size 513MB
    }
    reverse_proxy 127.0.0.1:8080
}
```

4. Configure DNS and firewall ports 80/443 for certificate issuance and HTTPS. Keep the app and Postgres ports closed externally. Add edge per-client limits and a storage quota. Set reverse-proxy request timeouts to accommodate large uploads.
5. Verify `/readyz` and sign in over the real HTTPS origin. Cookies must have Secure, HttpOnly, SameSite=Strict, and `__Host-` naming. `AXIOMDAM_PUBLIC_URL` must be the exact browser origin, including a nonstandard port if used. Arbitrary paths and HTTP on non-loopback hosts are rejected.

For verified GHCR images, set `AXIOMDAM_BACKEND_IMAGE=ghcr.io/OWNER/REPOSITORY-api`, `AXIOMDAM_FRONTEND_IMAGE=ghcr.io/OWNER/REPOSITORY-web`, and `AXIOMDAM_VERSION=v0.2.0` in `.env`. Then run `docker compose pull` and `docker compose up -d --wait`. Do not deploy `latest` without reviewing an upgrade.

## Data Layout

- `blobs` volume: official Perkeep localdisk CAS under `/data/blobs`, temporary bounded uploads under `/data/tmp`.
- `postgres` volume: Postgres 18 data under `/var/lib/postgresql` (not the pre-18 `/var/lib/postgresql/data` mount point).
- Native mode stores the same CAS under `AXIOMDAM_DATA_DIR` and needs a Postgres connection.
- Trash is reversible until an operator explicitly purges it using offline maintenance. Failed/interrupted imports can leave unreferenced immutable chunks; garbage collection never runs automatically. Monitor disk usage and retain verified backups before maintenance.
- `original_bytes` counts unique original versions, including trash, but excludes thumbnails, schema overhead, unreferenced chunks, and database storage. It is not a disk-space or dedup-savings meter.

## Consistent Backup

Stop writes while backing up both stores. Stopping the application does not stop Postgres. Do not use `docker compose down -v`.

```sh
umask 077
mkdir -p backup
docker compose stop web app
docker compose exec -T db pg_dump -U axiomdam -d axiomdam -Fc > backup/catalog.dump
app_container=$(docker compose ps -a -q app)
blob_volume=$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' "$app_container")
docker run --rm -v "$blob_volume:/data:ro" -v "$PWD/backup:/backup" alpine:3.23 tar -czf /backup/perkeep.tar.gz -C /data .
docker compose start --wait app web
```

If any backup command fails, restart the app, discard that incomplete backup, and retry; do not restore a partial pair. Save a protected copy of `.env` separately. Encrypt backups before moving them off the host. A metadata NDJSON export is useful for portability, but is **not** a complete backup and does not include blob bytes or share credentials.

## Restore

Restore into a fresh deployment using the **same application version**. Never unpack an archive over a running store or overwrite an existing working installation as a test.

1. Restore the protected `.env`; choose unused local ports if testing alongside the original.
2. Run `docker compose up -d db --wait`. Restore `catalog.dump`:

```sh
docker compose exec -T db pg_restore -U axiomdam -d axiomdam --exit-on-error < backup/catalog.dump
```

3. Create the app's volume and container without starting it using `docker compose create app`. Discover its `/data` volume with the same `docker inspect` command used for backup, then unpack:

```sh
docker run --rm -v "$blob_volume:/data" -v "$PWD/backup:/backup:ro" alpine:3.23 tar -xzf /backup/perkeep.tar.gz -C /data
docker compose up -d web --wait
```

4. Check `/readyz`, catalog counts, tags, collections, trash, version history, and downloaded SHA-256 checksums. Verify expired/revoked shares remain inaccessible. The API image runs as UID/GID 65532; preserve numeric archive ownership or set that ownership on the restored app volume. The Nginx frontend runs as UID/GID 101. Restarting invalidates all owner sessions, but existing share state persists.
5. For a drill on the same host, use `docker compose -p axiomdam-restore` consistently and override both app and database ports. The CLI project name also gives the drill separate volumes. Remove only the drill's volumes after verification.

## Upgrades And Recovery

For a repeatable local recovery drill from the source checkout, run `node scripts/backup-drill.mjs` after `npm --prefix web ci`. It requires the configured Compose application on localhost and the existing built images. It briefly stops writes, creates a disposable restore project with automatically assigned ports, verifies metadata, collection membership, a real `used_in` relationship, share state, and original SHA-256, then removes that restore project's containers and volumes. It never restores over the source store. Its two uniquely named fixtures are moved to trash in the source library; run the drill on a dedicated acceptance deployment when you do not want test fixtures in your personal library.

Back up first, stop the app, pull/build the chosen version, then `docker compose up -d --wait`. Startup migrations are transactional and protected by an advisory lock. Review migration compatibility before deploying. Rolling back a binary does not undo database migrations; restore the matching backup pair when a migration is incompatible. Do not run multiple app replicas against the same volume.

Rotate the owner key by replacing `AXIOMDAM_TOKEN` and restarting the app. Rotating `POSTGRES_PASSWORD` in `.env` alone does not change an initialized database password: alter the database role using a secure Postgres administrative session, then update client configuration. Never print credentials into application logs or issue reports.

## Capacity And Safe Cleanup

`GET /api/storage` requires owner authentication and reports filesystem capacity, available bytes/inodes, usage percentage, and `ok`, `warning`, or `critical`. The workbench checks every minute. `AXIOMDAM_STORAGE_WARN_PERCENT` defaults to 85 (50-99). `AXIOMDAM_MIN_FREE_MB` defaults to 1024 (64-1048576); staged and CAS copies of two concurrent maximum-sized uploads are reserved in addition to that floor (four times the upload limit). When available bytes fall below that reserve, or fewer than 1024 inodes remain, new uploads return `507 storage_full`. Existing downloads continue. These are filesystem measurements, not an account quota; other processes sharing the filesystem affect them too. Monitor Postgres separately and alert on backup age, readiness, disk bytes, and inodes at the host level.

Use a verified matching Postgres + Perkeep backup from the procedure above before permanent deletion. Stop both web and app; leave Postgres running. New app versions bind the blob volume to a stable catalog identity at startup. Both a data-directory lock and a catalog maintenance lease prevent a running instance from racing cleanup. A mismatched or unbound volume is refused. Start the upgraded application once with the correct paired data before first maintenance; do not remove its binding file to bypass this check.

```sh
docker compose stop web app
make gc
make gc GC_ARGS='--purge-trash-after 720h'
```

Both commands are dry-run. The first preserves all trash; the second also previews purging assets trashed for more than 30 days. The report gives asset IDs, versions, relationships to be removed, orphan chunk count, and reclaimable bytes. Retention must be at least 24 hours and is measured from the time an asset entered trash, not its import time. Active assets and newer trash are always retained. Purging an endpoint removes its incoming and outgoing relationship edges, not the other assets.

Only after verifying the backup and reviewing the preview, apply the same options:

```sh
make gc GC_ARGS='--purge-trash-after 720h --delete --backup-confirmed'
docker compose start --wait app web
```

Without `--purge-trash-after`, even `--delete` removes only unreferenced chunks and never asset/version records. GC verifies every retained file's schema/chunk dependencies and checksums before any deletion. Missing or corrupted retained data aborts the plan. Metadata deletion commits before orphan chunks are removed; interruption can leave recoverable orphan chunks, not live references to deleted chunks. Rerun the preview after a failure. Every run recomputes its own plan; there is no externally supplied deletion manifest. Never delete the lock, binding file, or arbitrary CAS files manually. A purged asset, its versions, and its shares can only be recovered from backup. Restart the app even if maintenance fails.

Abandoned regular `tmp/upload-*` files from interrupted processes are also counted in the preview and removed only during explicit apply. Directory-rooted filesystem operations prevent escaping the configured data directory, and other temporary files/symlinks are not removed. A running upload cannot be collected because maintenance requires exclusive access.

Keep backup copies and a tested restore procedure outside the volume being cleaned. `--backup-confirmed` is an explicit operator acknowledgement, not an automated proof that offsite backups are usable. The cleanup does not touch database backups, and does not reclaim space inside Postgres immediately; use normal Postgres maintenance for that.

## Log Privacy

Nginx access logs contain only time, a fixed route category, HTTP method, status, response size, and duration. They never include the URI, query string, IP, Referer, User-Agent, or authorization headers. Request-context Nginx error logs are suppressed because they can contain raw requests; startup errors remain on stderr. Diagnose request failures using status counts, readiness checks, and the API's structured errors. External HTTPS proxies and log collectors must apply equivalent redaction.

Older deployments logged complete share URLs. Recreating the web container stops that behavior but does not remove exported or archived logs. Restrict access to historical Docker/proxy/collector logs, revoke any still-active shares whose URLs may have been exposed, and remove obsolete log copies according to your retention policy. Do not publish logs when reporting an issue. Existing links are not silently revoked by an upgrade.

Run `make test-log-privacy` against a local Compose instance after `npm --prefix web ci`. The regression sends random invalid tokens in paths, queries, and request headers, then verifies they never appear in web logs while status categories remain observable. It does not access real shares.

## Monitoring

```sh
docker compose ps
docker compose logs --tail=100 web app
docker compose exec app /axiomdam healthcheck
```

The frontend `/healthz` checks Nginx liveness; `/readyz` proxies to the API and checks Postgres. API and Nginx access logs are structured JSON with the privacy policy above. Compose rotates log files. Monitor the actual volume filesystem for free bytes/inodes and database backups separately. A full disk should be treated as a write outage; do not delete arbitrary CAS chunks to recover space.