# AxiomDAM Desktop

Cross-platform desktop GUI built with MyGo **v1.0.0-beta.6** in **native UI mode**. The window is drawn by MyGo itself from Go — there is no HTML, no JavaScript, no frontend build, no webview and no loopback HTTP server. The workbench calls the local SQLite catalog, the Perkeep blob store and the cloud sync manager directly, through the adapter in `native_bridge.go`. The desktop app does not start or connect to the AxiomDAM HTTP API service and does not require PostgreSQL.

## The window

The native workbench covers:

- Library navigation by section (all assets, favorites, shared, trash), file type, collection and tag, with live counts from the catalog.
- A virtualized grid or row list of assets with real thumbnails, selection, pagination and context menus.
- Search plus file type, tag, custom-field and date filters, sort orders, and a "Clear filters" action.
- An asset inspector with an image/video preview, first-page PDF and SVG thumbnails, editable title, description, favorite, tags, custom fields and collections; version history (make a version current, import a new version, save any version); and derived-from/used-in relationships.
- Import with the system file panel or OS drag and drop, per-file status, progress, duplicates, retry and cancellation.
- Bulk trash/restore, add to collection, collection create/delete, and the trash workflow.
- Workspaces: bind a local folder to the library; a background watcher imports the files already there, adds new files, turns edits into new versions and marks files that disappear as missing, with a collection per workspace, pause/resume/rescan/remove and import progress.
- Library settings: metadata summary and NDJSON export, the local storage location (open it, move the library), and optional S3-compatible sync (settings, connection test, sync now, upload/download with confirmations).
- Native menu bar, keyboard shortcuts, system light/dark theme, and toasts for results and failures.

Files are read in-process from the Perkeep blob store, so nothing listens on the network. The window is a single Go binary of a few megabytes; it opens at once and does not need a web engine at run time.

Not in this pass: creating and previewing share links (the local preview links were a webview-only feature; the Shared section still lists assets that have active share records), in-app audio or design previews (those show a note; PDFs show a generated first-page thumbnail but have no multipage viewer; video uses the system media framework), and an adjustable splitter for the inspector and sidebar.

## Workspaces

A workspace binds a local folder to the library. Open **Settings → Workspaces** (or **File → Add Workspace…**, or the **New workspace** item in the sidebar), name the workspace and choose a folder. The files already in it are imported as assets into a collection named after the workspace (a unique variant, such as `Name (workspace)`, if that collection name is already taken); after that the folder is watched:

- A new file becomes a new asset in the workspace's collection.
- A file whose content changed becomes a **new version** of the asset it was imported as. The content is hashed with SHA-256, so a file that was only touched (same bytes, new timestamp) keeps its asset and only records the new time; changing a file back to an older version's bytes makes that version current again rather than adding a duplicate.
- A file that disappears is marked **missing**; the asset and its versions stay in the library and the Shared/Favorites state is untouched. When the file returns with the same content the flag clears; if it returns with different content it is imported as a new version.
- Hidden files and directories (names starting with `.`), symlinks, and the app's own data directory are skipped.

The watcher polls every 2 seconds instead of using platform notifications, so it behaves the same on every OS and catches changes made while AxiomDAM was closed (the first scan after launch reconciles them). A file that just appeared or changed is only imported once it has looked the same on two consecutive polls, so a file still being copied is not imported half-written and a change is normally picked up within 2–4 seconds. Empty files are ignored until they have content; renaming or moving a file inside the folder appears as a missing file plus a new one (AxiomDAM does not follow renames). Large files are streamed: workspace imports are not bound by the manual upload limit, only by the disk-space reserve the importer enforces. The settings tab shows each workspace's state (Watching, Scanning, Importing with byte progress, Paused, Error), the files/missing/versions counts, the last scan and any error, with **Open folder**, **Rescan**, **Pause/Resume** and **Remove** actions. Removing a workspace stops watching the folder; its collection and the assets already imported stay in the library.

Workspace state lives in the app data directory (`workspaces/workspaces.json` and one entry file per workspace); a corrupt workspace store disables workspaces for that run, with the error shown in the tab, but never stops the library from opening. The setting `AXIOMDAM_WORKSPACE_POLL_MS` (10–60000, default 2000) tunes the poll interval for development and tests.

## Local Storage

The app stores its SQLite catalog and official Perkeep localdisk content-addressed blobs on this computer:

- macOS: `~/Library/Application Support/AxiomDAM`
- Windows: `%AppData%\AxiomDAM`
- Linux: the operating system's user config directory under `AxiomDAM`

Set `AXIOMDAM_DESKTOP_DATA_DIR` to use another local directory. Keep the catalog and `blobs/` directory together. Close AxiomDAM before copying the entire data directory for a backup. The Web/API deployment uses its own database and blob directory; this app does not import or sync that server catalog.

To change the location in the app, open **Settings → Local storage**. It shows the current and default directories and opens the current directory in Finder, File Explorer, or the Linux desktop's default file manager. Enter a destination and choose **Move data and use this location**. The destination must be empty and separate from the current data and settings directories. Finish or cancel active imports first. AxiomDAM pauses automatic sync, copies the complete local data directory, reopens and verifies the catalog and Perkeep store, then switches to the new location. The old directory is retained as a recovery copy; remove it manually after verifying the migrated library. The selected path is stored outside the data directory and used on the next launch. `AXIOMDAM_DESKTOP_DATA_DIR` takes precedence and makes the path read-only in Settings.

## Optional S3-Compatible Sync

Open **Settings → Cloud sync**, enable cloud sync, then enter an existing S3 bucket, its region, and an optional object prefix. Leave the S3-compatible endpoint blank for AWS S3, or enter an HTTPS endpoint for Cloudflare R2, Backblaze B2, or a remote MinIO service. HTTP endpoints are allowed only on localhost for development MinIO. Compatible endpoints use path-style requests. An optional AWS profile selects credentials from the standard AWS shared config/credentials files; environment credentials and supported role providers also work. The app never asks for or stores an access key or secret key. Configure encryption on the bucket itself.

Grant the selected AWS identity `s3:ListBucket` for the bucket and `s3:GetObject`/`s3:PutObject` for the configured prefix. The app does not need `s3:DeleteObject`, does not create buckets, and never deletes old generations or blobs. Configure AWS credentials and S3 lifecycle/retention policies outside AxiomDAM; old catalog generations and unreferenced blobs can increase bucket storage over time.

The cloud manifest is published with an S3 conditional write. Catalog snapshots are immutable generations; Perkeep blobs use their content references as object keys. Automatic sync checks every 45 seconds while the app is open. An empty installation pulls the existing cloud catalog; local changes upload as a new generation. If both this computer and another device changed since the last shared generation, sync stops with a conflict instead of choosing a winner. **Upload this computer** and **Download cloud copy** are explicit actions; downloading first preserves a local SQLite recovery snapshot.

The cloud catalog and local AWS profile selection are separate from the server deployment. S3 sync does not connect to, import from, or publish to the AxiomDAM HTTP/Postgres service. All devices must use the same bucket, region, prefix, and cloud library. Keep an independent backup of the bucket and each computer's local data directory.

## Sharing

Share records are still version-pinned, expiring and revocable in the catalog, and the Shared section counts and lists assets with active records. The native UI does not create or manage share links: the previous preview links were served by the webview frontend and its loopback asset server, which native UI mode removes. Use the server deployment or the web build for links that other devices can open.

## Build And Run

Install Go 1.27.5 or newer. MyGo is pure Go: no cgo, no platform SDK, and no Node.js or frontend toolchain is needed for the desktop app. MyGo draws the native UI with Metal on macOS, Direct3D 11 on Windows and OpenGL on Linux, so nothing beyond the operating system is required at run time (GTK 4 on Linux).

The MyGo CLI is pinned as a Go tool in `go.mod`, so a clean checkout needs no separate installation:

```sh
cd desktop
go tool mygo doctor
```

From the repository root:

```sh
make desktop-dev      # live-reloading development app
make desktop-build    # production app bundle and installer
# make desktop-build DESKTOP_BUILD_ARGS=-skip-dmg
make desktop-test     # Go tests
make desktop-smoke    # end-to-end workspace smoke test (fast, real store)
make desktop-test-workspace  # workspace unit + integration tests
make desktop-test-heavy HEAVY_DIR=/path/on/a/big/volume   # 2.5 GiB file version test
```

`go tool mygo vet` (also run by `make check`) reports native-UI mistakes such as signals read once in a view body.

Builds are written to `desktop/bin/<os>-<arch>/`: `AxiomDAM.app` and a DMG on macOS, an executable and NSIS installer on Windows, and an executable with `install.sh`, `.deb`, `.rpm` and PKGBUILD artifacts on Linux. Use `go tool mygo build -skip-dmg` where `hdiutil` cannot mount a writable image, such as some external volumes. macOS releases target macOS 13 or newer through `mygo.json`.

## Code layout

- `main.go` — entrypoint: opens the local service, wraps it in the native API adapter, sets the menu and opens one native window.
- `native_bridge.go` — the `nativeui.API` adapter over the SQLite catalog, the Perkeep blob store, cloud sync and the system file panels. `ImportFile` is the old upload pipeline without the wire: prepare the media, store original and thumbnail blobs, verify the checksum, ingest the catalog entry.
- `nativeui/` — the views: `app.go` (state, data loads, selection, navigation), `shell.go`, `library.go`, `filters.go`, `inspector*.go`, `workspaces.go`, `upload.go`, `collections.go`, `settings.go`, with MyGo native UI tests that render and click the real views (`go test ./nativeui`), and PNG render helpers for reviewing layouts without a window.
- `workspace/` — the folder watcher: polling scans, the tracked-file store under the data directory, stability gating, SHA-256 change detection and version imports, with unit tests. `workspace_bridge.go` connects it to the library importer and collection factory and exposes it to the window.
- `localstore/` — the SQLite catalog; `cloudsync/` — the S3 sync manager; `storage.go`/`service.go` — data-directory resolution, capacity and lifecycle.
