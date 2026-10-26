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

For verified GHCR images, set `AXIOMDAM_BACKEND_IMAGE=ghcr.io/OWNER/REPOSITORY-api`, `AXIOMDAM_FRONTEND_IMAGE=ghcr.io/OWNER/REPOSITORY-web`, and `AXIOMDAM_VERSION=v0.1.0` in `.env`. Then run `docker compose pull` and `docker compose up -d --wait`. Do not deploy `latest` without reviewing an upgrade.

## Data Layout

- `blobs` volume: official Perkeep localdisk CAS under `/data/blobs`, temporary bounded uploads under `/data/tmp`.
- `postgres` volume: Postgres 18 data under `/var/lib/postgresql` (not the pre-18 `/var/lib/postgresql/data` mount point).
- Native mode stores the same CAS under `AXIOMDAM_DATA_DIR` and needs a Postgres connection.
- Assets and versions are never physically removed in 0.1. Trash is reversible. Failed/interrupted imports can leave unreferenced immutable chunks; no automatic garbage collection runs. Monitor disk usage and retain backups before maintenance.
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

For a repeatable local recovery drill from the source checkout, run `node scripts/backup-drill.mjs` after `npm --prefix web ci`. It requires the configured Compose application on localhost and the existing built image. It briefly stops writes, creates a disposable restore project with automatically assigned ports, verifies metadata and byte-level integrity, then removes that restore project's containers and volumes. It never restores over the source store.

Back up first, stop the app, pull/build the chosen version, then `docker compose up -d --wait`. Startup migrations are transactional and protected by an advisory lock. Review migration compatibility before deploying. Rolling back a binary does not undo database migrations; restore the matching backup pair when a migration is incompatible. Do not run multiple app replicas against the same volume.

Rotate the owner key by replacing `AXIOMDAM_TOKEN` and restarting the app. Rotating `POSTGRES_PASSWORD` in `.env` alone does not change an initialized database password: alter the database role using a secure Postgres administrative session, then update client configuration. Never print credentials into application logs or issue reports.

## Monitoring

```sh
docker compose ps
docker compose logs --tail=100 web app
docker compose exec app /axiomdam healthcheck
```

The frontend `/healthz` checks Nginx liveness; `/readyz` proxies to the API and checks Postgres. Logs are structured JSON on the API and access logs on Nginx; neither logs share tokens or access keys. Compose rotates log files. Monitor the actual volume filesystem for free bytes/inodes and database backups separately. A full disk should be treated as a write outage; do not delete arbitrary CAS chunks to recover space.