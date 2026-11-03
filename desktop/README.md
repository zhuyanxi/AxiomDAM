# AxiomDAM Desktop

Cross-platform desktop GUI built with Wails **v3.1.0**. It reuses the React workbench in `../web/src` and calls Go bindings directly. The desktop app does not start or connect to the AxiomDAM HTTP API service and does not require PostgreSQL.

## Local Storage

The app stores its SQLite catalog and official Perkeep localdisk content-addressed blobs on this computer:

- macOS: `~/Library/Application Support/AxiomDAM`
- Windows: `%AppData%\AxiomDAM`
- Linux: the operating system's user config directory under `AxiomDAM`

Set `AXIOMDAM_DESKTOP_DATA_DIR` to use another local directory. Keep the catalog and `blobs/` directory together. Close AxiomDAM before copying the entire data directory for a backup. The Web/API deployment uses its own database and blob directory; this app does not import or sync that server catalog.

The UI includes the shared workbench features: multi-file upload and deduplication, grid/list browsing, search and facets, tags and custom fields, collections, versions, relations, trash/restore, capacity status, and metadata export. File bytes stream from the local Perkeep store through the Wails asset handler; all metadata operations use the embedded SQLite catalog.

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
