// Package nativeui is AxiomDAM's desktop interface in MyGo's native UI: the
// window is drawn by MyGo itself from Go, with no web page, no frontend build
// and no webview. It reuses the local SQLite catalog, the Perkeep blob store
// and the cloud sync manager of the desktop shell through API, which the
// executable supplies.
package nativeui

import (
	"context"
	"io"
	"time"

	"github.com/axiomdam/axiomdam/desktop/cloudsync"
	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/desktop/workspace"
	"github.com/axiomdam/axiomdam/internal/blobstore"
)

// Session is what the window knows about the local library.
type Session struct {
	Version        string
	LibraryID      string
	MaxUploadBytes int64
}

// LibraryData is the library summary and the disk capacity together, as the
// sidebar, the settings sheet and the storage banner read it.
type LibraryData struct {
	localstore.Library
	Storage blobstore.Capacity
	Session Session
}

// StorageLocation is where the catalog and originals live on this computer.
type StorageLocation struct {
	Directory          string
	DefaultDirectory   string
	EnvironmentManaged bool
	PreviousDirectory  string
}

// UploadResult reports one imported file: the asset it landed on, and whether
// its content was already in the library (no new version was written).
type UploadResult struct {
	Asset     localstore.Asset
	Duplicate bool
}

// API is the data layer under the native UI. Every call may block on SQLite,
// the blob store or the network and runs off the main thread; the UI wraps
// them in goroutines and publishes the results on the UI thread itself. The
// executable's adapter implements it over the desktop service.
type API interface {
	// Library reports the counts, facets and collections of the library,
	// with the disk capacity of the storage directory.
	Library(ctx context.Context) (LibraryData, error)

	// ListAssets returns one page of assets for a filter.
	ListAssets(ctx context.Context, filter localstore.Filter) (localstore.Page, error)

	// GetAsset returns one asset with its current version and collections.
	GetAsset(ctx context.Context, id string) (localstore.Asset, error)

	// UpdateAsset replaces the editable metadata of an asset.
	UpdateAsset(ctx context.Context, id string, metadata localstore.Metadata) (localstore.Asset, error)

	// TrashAsset moves an asset to the trash and revokes its shared links.
	TrashAsset(ctx context.Context, id string) error

	// RestoreAsset restores an asset from the trash.
	RestoreAsset(ctx context.Context, id string) (localstore.Asset, error)

	// Versions lists the version history of an asset, newest first.
	Versions(ctx context.Context, id string) ([]localstore.Version, error)

	// MakeCurrent makes a version of an asset the current one.
	MakeCurrent(ctx context.Context, id, versionID string) (localstore.Asset, error)

	// SetCollections replaces the collections an asset belongs to.
	SetCollections(ctx context.Context, id string, collectionIDs []string) (localstore.Asset, error)

	// Relations lists the relationships of an asset.
	Relations(ctx context.Context, id string) ([]localstore.Relation, error)

	// CreateRelation relates an asset to another one.
	CreateRelation(ctx context.Context, assetID, targetID, kind string) (localstore.Relation, error)

	// RemoveRelation removes a relationship.
	RemoveRelation(ctx context.Context, assetID, relationID string) error

	// CreateCollection creates a collection.
	CreateCollection(ctx context.Context, name string) (localstore.Collection, error)

	// DeleteCollection deletes a collection; its assets stay in the library.
	DeleteCollection(ctx context.Context, id string) error

	// ImportFile imports a file of this computer, or adds it as a new version
	// of versionOf when that is not empty, into collectionID when that is not
	// empty. progress, when set, is called with the bytes read and the size of
	// the file while it is imported.
	ImportFile(ctx context.Context, path, collectionID, versionOf string, progress func(done, total int64)) (UploadResult, error)

	// Thumbnail returns the JPEG thumbnail of a version.
	Thumbnail(ctx context.Context, version localstore.Version) ([]byte, error)

	// OpenOriginal opens the bytes of a version for reading, seeking and
	// closing: previews stream from the blob store, and saves copy them out.
	OpenOriginal(ctx context.Context, version localstore.Version) (io.ReadSeekCloser, error)

	// ExportMetadata writes the library metadata export as NDJSON.
	ExportMetadata(ctx context.Context, w io.Writer) error

	// StorageLocation reports where the local library lives.
	StorageLocation(ctx context.Context) (StorageLocation, error)

	// OpenStorageDirectory opens the storage directory in the system's file
	// manager.
	OpenStorageDirectory(ctx context.Context) error

	// MigrateStorage copies the library to directory, verifies it and switches
	// to it.
	MigrateStorage(ctx context.Context, directory string) (StorageLocation, error)

	// CloudSettings reports the saved AWS sync settings.
	CloudSettings(ctx context.Context) (cloudsync.Settings, error)

	// SaveCloudSettings saves the AWS sync settings on this computer.
	SaveCloudSettings(ctx context.Context, settings cloudsync.Settings) error

	// CloudStatus reports the cloud sync state.
	CloudStatus(ctx context.Context) (cloudsync.Status, error)

	// TestCloud verifies the S3 bucket connection.
	TestCloud(ctx context.Context) error

	// RunCloudSync runs the sync in mode "auto", "upload" or "download".
	RunCloudSync(ctx context.Context, mode string) (cloudsync.Status, error)

	// ListWorkspaces returns the local directories bound to the library, with
	// their watcher state.
	ListWorkspaces(ctx context.Context) ([]workspace.Workspace, error)

	// CreateWorkspace binds path to the library under name and starts
	// indexing it.
	CreateWorkspace(ctx context.Context, name, path string) (workspace.Workspace, error)

	// RemoveWorkspace stops watching a workspace; its collection and assets
	// stay in the library.
	RemoveWorkspace(ctx context.Context, id string) error

	// SetWorkspacePaused pauses or resumes a workspace.
	SetWorkspacePaused(ctx context.Context, id string, paused bool) (workspace.Workspace, error)

	// ScanWorkspace asks for an immediate rescan of a workspace.
	ScanWorkspace(ctx context.Context, id string) error

	// OpenWorkspaceFolder opens the workspace's directory in the system file
	// manager.
	OpenWorkspaceFolder(ctx context.Context, id string) error
}

// Kinds are the file kinds the sidebar filters by.
var Kinds = []struct {
	ID    string
	Label string
}{
	{ID: "image", Label: "Images"},
	{ID: "video", Label: "Videos"},
	{ID: "audio", Label: "Audio"},
	{ID: "design", Label: "Design files"},
	{ID: "document", Label: "Documents"},
	{ID: "archive", Label: "Archives"},
	{ID: "other", Label: "Other"},
}

// Sections are the library views of the sidebar.
var Sections = []struct {
	ID    string
	Label string
}{
	{ID: "all", Label: "All assets"},
	{ID: "favorites", Label: "Favorites"},
	{ID: "shared", Label: "Shared assets"},
	{ID: "trash", Label: "Trash"},
}

// SortOptions are the asset orders the toolbar offers.
var SortOptions = []struct {
	ID    string
	Label string
}{
	{ID: "newest", Label: "Newest first"},
	{ID: "oldest", Label: "Oldest first"},
	{ID: "name", Label: "Name A-Z"},
	{ID: "size", Label: "Largest first"},
	{ID: "updated", Label: "Recently updated"},
}

// kindLabel names a kind for the page heading.
func kindLabel(kind string) string {
	for _, option := range Kinds {
		if option.ID == kind {
			return option.Label
		}
	}
	return ""
}

// sectionLabel names a section for the page heading.
func sectionLabel(section string) string {
	for _, option := range Sections {
		if option.ID == section {
			return option.Label
		}
	}
	return ""
}

// sortLabel names an order for the toolbar.
func sortLabel(sort string) string {
	for _, option := range SortOptions {
		if option.ID == sort {
			return option.Label
		}
	}
	return SortOptions[0].Label
}

// dateAt parses a YYYY-MM-DD date into the UTC instant it starts at, or the
// next day's when next is true (for exclusive upper bounds), as the web
// workbench builds its date filters.
func dateAt(value string, next bool) *time.Time {
	if value == "" {
		return nil
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return nil
	}
	if next {
		parsed = parsed.AddDate(0, 0, 1)
	}
	return &parsed
}

// errText turns an error into the message the UI shows.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
