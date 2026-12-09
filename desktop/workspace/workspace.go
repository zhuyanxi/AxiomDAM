// Package workspace watches local directories ("workspaces") that a user
// binds to the library: a scan imports the files it finds, and later polls
// detect files that appear, change or disappear. A changed file is imported as
// a new version of the asset it was imported as; a removed file is only marked
// missing, so the library never loses an asset because the disk changed.
//
// A workspace is persisted in <dataDir>/workspaces/workspaces.json, and the
// files it tracks, keyed by their slash-separated path relative to the
// workspace root, in <dataDir>/workspaces/entries/<id>.json. Files are matched
// by their content hash: a file whose size and modify time changed but whose
// SHA-256 did not (a touch, a copy with the same bytes) keeps its asset and
// records the new timestamp without importing a version.
//
// The watcher polls rather than using platform notifications, so it behaves
// the same on every OS and catches changes made while the app was closed. A
// file that just appeared or changed must look the same on two consecutive
// polls before it is touched, so a file still being copied is not imported
// half-written.
package workspace

import (
	"context"
	"errors"
	"sync"
	"time"
)

// DefaultPollInterval is how often the manager checks its workspaces.
const DefaultPollInterval = 2 * time.Second

var (
	// ErrNotFound reports a workspace id that is not known.
	ErrNotFound = errors.New("workspace not found")
	// ErrConflict reports a name or a directory already used by a workspace.
	ErrConflict = errors.New("workspace name or directory already in use")
	// ErrInvalidPath reports a directory that cannot be watched.
	ErrInvalidPath = errors.New("workspace directory is not usable")
	// ErrClosed reports a manager that has been closed.
	ErrClosed = errors.New("workspace manager is closed")
)

// Workspace is a local directory bound to the library.
type Workspace struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Path         string    `json:"path"`
	CollectionID string    `json:"collection_id"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	LastScanAt   time.Time `json:"last_scan_at"`
	// Paused stops the watcher for this workspace until it is resumed.
	Paused bool `json:"paused"`
	// Phase is what the watcher is doing now: idle, scanning, importing,
	// paused or error.
	Phase string `json:"phase"`
	// Importing is the path, relative to the root, of the file being
	// imported, and ImportDone/ImportTotal its progress in bytes.
	Importing   string `json:"importing,omitempty"`
	ImportDone  int64  `json:"import_done,omitempty"`
	ImportTotal int64  `json:"import_total,omitempty"`
	LastError   string `json:"last_error,omitempty"`
	Files       int    `json:"files"`    // files tracked as present
	Missing     int    `json:"missing"`  // files tracked but gone from the directory
	Versions    int    `json:"versions"` // versions imported by the watcher so far

	LastEvent   string    `json:"last_event,omitempty"`
	LastEventAt time.Time `json:"last_event_at,omitempty"`
}

// Entry is one file a workspace tracked, keyed by its path relative to the
// workspace root with slash separators.
type Entry struct {
	Path    string `json:"path"`
	AssetID string `json:"asset_id"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	// ModTime is the file's modification time in Unix nanoseconds.
	ModTime int64 `json:"mod_time"`
	// Missing is set while the file is gone from the directory.
	Missing   bool      `json:"missing,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ImportResult is what Deps.Import reports after importing one file.
type ImportResult struct {
	AssetID   string
	SHA256    string
	Size      int64
	Duplicate bool
}

// Change reports what one scan changed in a workspace, for the window to
// toast and refresh on.
type Change struct {
	WorkspaceID string
	Name        string
	Added       int // new files imported as new assets
	Updated     int // changed files imported as new versions
	Removed     int // files that disappeared
	Errors      int
	Message     string // human summary, e.g. `Workspace "Shoots": 3 files changed`
	Err         string // last error, if any
}

// Deps are what the watcher needs from the application.
type Deps struct {
	// Import imports one file as a new asset (versionOf empty) or as a new
	// version of versionOf, into collectionID when that is not empty. It is
	// called on the watcher goroutine and cancelled when the manager closes or
	// the workspace is paused or removed.
	Import func(ctx context.Context, path, collectionID, versionOf string, progress func(done, total int64)) (ImportResult, error)
	// CreateCollection makes the collection that holds a workspace's assets,
	// with a name derived from name and unique in the library.
	CreateCollection func(ctx context.Context, name string) (id string, err error)
	// Interval is how often the watcher polls; zero means DefaultPollInterval.
	Interval time.Duration
	// OnChange, when set, is called after a scan changed something. It runs on
	// the watcher goroutine, so it must not block for long.
	OnChange func(Change)
}

// Manager watches the workspaces of one library and persists them under
// dataDir. It is safe to use from any goroutine.
type Manager struct {
	dataDir          string
	dataDirCanonical string
	deps             Deps

	mu       sync.Mutex
	closed   bool
	interval time.Duration
	// retryDelay is how long a workspace sits out after a failed scan; it is a
	// field rather than a constant so tests can shorten it.
	retryDelay time.Duration
	workspaces []*managedWorkspace
	byID       map[string]*managedWorkspace

	// createMu serializes Create so two concurrent creations cannot both
	// accept the same name or directory while one is calling the collection
	// factory.
	createMu sync.Mutex

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	// wake wakes the watcher immediately for a Scan, a new workspace or a
	// resume. One buffered token is enough: the watcher scans everything that
	// is due once it wakes.
	wake chan struct{}
	// closeDone is closed when the first Close finished saving, so concurrent
	// or repeated Close calls all return the same result and no caller sees
	// the manager before the state is written.
	closeDone chan struct{}
	closeErr  error

	// testHookScan, when set, runs on the watcher goroutine after a scan
	// finished. It exists so the unit tests can drive the watcher one poll at
	// a time instead of sleeping, which keeps them deterministic.
	testHookScan func(id string)
}
