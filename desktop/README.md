# AxiomDAM Desktop

Cross-platform desktop GUI built with Wails **v3.1.0**. It reuses the React workbench in `../web/src` and calls Go bindings directly. The desktop app does not start or connect to the AxiomDAM HTTP API service and does not require PostgreSQL.

## Local Storage

The app stores its SQLite catalog and official Perkeep localdisk content-addressed blobs on this computer:

- macOS: `~/Library/Application Support/AxiomDAM`
- Windows: `%AppData%\AxiomDAM`
- Linux: the operating system's user config directory under `AxiomDAM`

Set `AXIOMDAM_DESKTOP_DATA_DIR` to use another local directory. Keep the catalog and `blobs/` directory together. Close AxiomDAM before copying the entire data directory for a backup. The Web/API deployment uses its own database and blob directory; this app does not import or sync that server catalog.

To change the location in the app, open **Settings → Local Storage**. It shows the current and default directories and opens the current directory in Finder, File Explorer, or the Linux desktop's default file manager. Enter a destination and choose **Move data and use this location**. The destination must be empty and separate from the current data and settings directories. Finish or cancel active uploads first. AxiomDAM pauses automatic sync, copies the complete local data directory, reopens and verifies the catalog and Perkeep store, then switches to the new location. The old directory is retained as a recovery copy; remove it manually after verifying the migrated library. The selected path is stored outside the data directory and used on the next launch. `AXIOMDAM_DESKTOP_DATA_DIR` takes precedence and makes the path read-only in Settings.

## Optional AWS S3 Sync

Open **Settings** from the lower-left gear, enable cloud sync, then enter an existing S3 bucket, its region, and an optional object prefix. An optional AWS profile selects credentials from the standard AWS shared config/credentials files; environment credentials and supported role providers also work. The app never asks for or stores an access key or secret key. Configure encryption on the bucket itself.

Grant the selected AWS identity `s3:ListBucket` for the bucket and `s3:GetObject`/`s3:PutObject` for the configured prefix. The app does not need `s3:DeleteObject`, does not create buckets, and never deletes old generations or blobs. Configure AWS credentials and S3 lifecycle/retention policies outside AxiomDAM; old catalog generations and unreferenced blobs can increase bucket storage over time.

The cloud manifest is published with an S3 conditional write. Catalog snapshots are immutable generations; Perkeep blobs use their content references as object keys. Automatic sync checks every 45 seconds while the app is open. An empty installation pulls the existing cloud catalog; local changes upload as a new generation. If both this computer and another device changed since the last shared generation, sync stops with a conflict instead of choosing a winner. **Upload this computer** and **Download cloud copy** are explicit actions; downloading first preserves a local SQLite recovery snapshot.

The cloud catalog and local AWS profile selection are separate from the server deployment. S3 sync does not connect to, import from, or publish to the AxiomDAM HTTP/Postgres service. All devices must use the same bucket, region, prefix, and cloud library. Keep an independent backup of the bucket and each computer's local data directory.

The UI includes the shared workbench features: multi-file upload and deduplication, grid/list browsing, search and facets, tags and custom fields, collections, versions, relations, trash/restore, capacity status, metadata export, and optional S3 sync. File bytes stream from the local Perkeep store through the Wails asset handler; metadata operations use the embedded SQLite catalog.

Share records remain version-pinned, expiring, and revocable, with an in-app preview. Because this edition has no network listener and stores data only on this computer, its share links work only in this local installation; they are not public links for other devices. Use the server deployment for externally accessible sharing.

## Build And Run

Install Go 1.27.3 or newer, Node.js 22.12 or newer, and the platform's Wails prerequisites. Pin the Wails CLI:

```sh
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
wails3 doctor
```

From the repository root, use the Make target to rebuild the shared Web UI before packaging. For direct Wails development, change into this directory:

```sh
make desktop-dev
make desktop-build
make desktop-test
```

To regenerate bindings after changing Go service methods, run `make desktop-bindings` from the repository root.

macOS releases target macOS 13 or newer and require Xcode Command Line Tools. Windows builds require the WebView2 runtime. Linux builds require GTK 3 and WebKit2GTK 4.1 development libraries. Build each native package on its target platform; experimental CGO-free Wails backends are not assumed for release builds.

The `dist/.keep` file lets Go tests compile from a clean checkout before the frontend is built. Production builds replace the contents of `frontend/dist` with the bundled React UI.
