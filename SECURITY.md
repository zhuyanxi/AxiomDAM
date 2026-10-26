# Security Policy

## Supported Releases

Only the latest `0.1.x` release receives fixes. AxiomDAM is a single-owner application, not a multitenant hosting platform. All authenticated sessions and API keys have full access to the library. Anyone holding a live share URL can view and download that share's original. A shared file is not DRM-protected, and revocation cannot recall an already downloaded file or terminate bytes already streaming to a client.

## Reporting

Do not put credentials, private assets, or exploitable details in a public issue. Use the repository's GitHub Security Advisory private reporting feature after it has been enabled by the repository owner. If private reporting is unavailable, open a minimal issue asking for a private contact without including reproduction details.

## Deployment Requirements

- Use HTTPS at a trusted reverse proxy and set the exact `AXIOMDAM_PUBLIC_URL`. Never expose Postgres or the app's plain HTTP listener directly to the Internet.
- Use a randomly generated owner key. Keep `.env`, backups, browser traces, and the blob volume private. Do not use CI test keys for a deployed server.
- Run one app instance. Sessions are in memory, expire after 12 hours, and disappear on restart. Compose does not publish the API port: only the Nginx `web` service can reach it. Compose enables `AXIOMDAM_TRUST_PROXY_HEADERS` for this private hop; Nginx overwrites `X-Real-IP` with its direct peer address, and the API trusts that header only when explicitly enabled. Native deployments default to not trusting proxy headers.
- When an external HTTPS proxy sits in front of the Compose web service, rate-limit identity is that proxy's direct address unless it is explicitly configured as a trusted real-IP source in Nginx. Set per-client rate limits at the public edge. Public file bandwidth and storage capacity must be limited there.
- Sessions use HttpOnly, SameSite=Strict cookies; HTTPS enables Secure and a `__Host-` prefix. Cookie-authenticated writes require a matching Origin. Bearer clients may omit Origin.
- HTML, SVG, PDF, and other active formats are download-only with a sandbox policy and `nosniff`. Image previews are decoded under size and pixel bounds. No FFmpeg, shell converters, or user-supplied commands execute.
- Uploads are bounded per request and to two concurrent jobs; image decoding runs one at a time. Disk quota, overall storage quota, malware scanning, and upstream denial-of-service defense remain operator responsibilities. Do not open imports to anonymous users.
- Backup the catalog and Perkeep data together. Raw Perkeep chunks alone do not restore titles, versions, tags, or share state. The store is not encrypted at rest: use encrypted disks and encrypted offsite backups.

Dependency checks run in CI. Keep Go, Node build images, PostgreSQL, and reverse-proxy images patched.