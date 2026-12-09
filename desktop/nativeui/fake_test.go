package nativeui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/axiomdam/axiomdam/desktop/cloudsync"
	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/desktop/workspace"
	"github.com/axiomdam/axiomdam/internal/blobstore"
)

// fakeAPI is an in-memory data layer for the view tests and the rendered
// snapshots: the same shapes as the real adapter, small enough to fill by hand.
type fakeAPI struct {
	mu             sync.Mutex
	library        LibraryData
	assets         []localstore.Asset
	collections    []localstore.Collection
	versions       map[string][]localstore.Version
	relations      []localstore.Relation
	thumbnails     map[string][]byte
	thumbErr       error
	updated        []string
	workspaces     []workspace.Workspace
	workspaceCalls []string
}

// newFakeAPI makes a small library: an image, a video, a document, a design
// file, an audio file and a second image, with tags, collections and versions.
func newFakeAPI() *fakeAPI {
	now := time.Date(2026, 11, 20, 10, 30, 0, 0, time.UTC)
	collection := localstore.Collection{ID: "col-campaign", Name: "Campaign 2026", Count: 2}
	other := localstore.Collection{ID: "col-brand", Name: "Brand", Count: 1}
	assets := []localstore.Asset{
		fakeAsset("asset-dawn", "Mountain dawn", "image", "mountain-dawn.jpg", 2_400_000, 6400, 4267, now, 0),
		fakeAsset("asset-teaser", "Launch teaser", "video", "launch-teaser.mp4", 48_000_000, 1920, 1080, now.Add(-48*time.Hour), 0),
		fakeAsset("asset-brief", "Campaign brief", "document", "campaign-brief.pdf", 320_000, 0, 0, now.Add(-96*time.Hour), 0),
		fakeAsset("asset-brand", "Brand marks", "design", "brand-marks.ai", 1_800_000, 0, 0, now.Add(-120*time.Hour), 0),
		fakeAsset("asset-loop", "Ambient loop", "audio", "ambient-loop.wav", 8_200_000, 0, 0, now.Add(-160*time.Hour), 0),
		fakeAsset("asset-portrait", "Studio portrait", "image", "studio-portrait.png", 3_100_000, 3000, 4000, now.Add(-200*time.Hour), 0),
	}
	assets[0].Favorite = true
	assets[0].Tags = []string{"campaign", "editorial"}
	assets[0].Fields = map[string]string{"Client": "Northwind", "Usage": "Web"}
	assets[0].Collections = []localstore.Collection{collection, other}
	assets[2].Tags = []string{"brief"}
	assets[2].Collections = []localstore.Collection{collection}
	assets[1].DeletedAt = nil
	versions := map[string][]localstore.Version{}
	for _, asset := range assets {
		version := asset.CurrentVersion
		versions[asset.ID] = []localstore.Version{version, {
			ID:        version.ID + "-v1",
			Number:    1,
			BlobRef:   version.BlobRef + "-v1",
			Filename:  "original-" + version.Filename,
			MIMEType:  version.MIMEType,
			Kind:      version.Kind,
			Size:      version.Size - 1000,
			CreatedAt: version.CreatedAt.Add(-72 * time.Hour),
		}}
	}
	return &fakeAPI{
		library: LibraryData{
			Library: localstore.Library{
				AssetCount:    6,
				VersionCount:  12,
				FavoriteCount: 1,
				TrashCount:    0,
				SharedCount:   0,
				OriginalBytes: 63_820_000,
				Kinds: map[string]int{
					"image": 2, "video": 1, "document": 1, "design": 1, "audio": 1,
				},
				Tags: []localstore.TagCount{
					{Name: "campaign", Count: 1}, {Name: "editorial", Count: 1}, {Name: "brief", Count: 1},
				},
				FieldFacets: []localstore.FieldFacet{
					{Key: "Client", Values: []localstore.FieldValueFacet{{Value: "Northwind", Count: 1}}},
					{Key: "Usage", Values: []localstore.FieldValueFacet{{Value: "Web", Count: 1}}},
				},
				Collections: []localstore.Collection{collection, other},
			},
			Storage: mustCapacity(),
			Session: Session{Version: "0.1.0", LibraryID: "library-test", MaxUploadBytes: 512 << 20},
		},
		assets:      assets,
		collections: []localstore.Collection{collection, other},
		versions:    versions,
		thumbnails:  map[string][]byte{},
	}
}

// mustCapacity makes a healthy capacity for the fake library.
func mustCapacity() blobstore.Capacity {
	return blobstore.Capacity{
		TotalBytes:     1_000_000_000_000,
		AvailableBytes: 640_000_000_000,
		UsedPercent:    36,
		State:          "ok",
	}
}

// fakeAsset makes an asset of a kind.
func fakeAsset(id, title, kind, filename string, size int64, width, height int, created time.Time, _ int) localstore.Asset {
	version := localstore.Version{
		ID:           id + "-v1",
		Number:       2,
		BlobRef:      "blob-" + id,
		SHA256:       "sha256-" + id,
		Filename:     filename,
		MIMEType:     kindMIME(kind),
		Kind:         kind,
		Size:         size,
		Width:        width,
		Height:       height,
		CreatedAt:    created,
		ThumbnailRef: "thumb-" + id,
		HasThumbnail: true,
	}
	return localstore.Asset{
		ID:             id,
		Title:          title,
		Description:    "A sample asset for the native workbench.",
		Tags:           nil,
		Fields:         nil,
		CurrentVersion: version,
		CreatedAt:      created,
		UpdatedAt:      created,
	}
}

// kindMIME maps a kind to a MIME type.
func kindMIME(kind string) string {
	switch kind {
	case "image":
		return "image/jpeg"
	case "video":
		return "video/mp4"
	case "audio":
		return "audio/wav"
	case "document":
		return "application/pdf"
	case "design":
		return "application/postscript"
	default:
		return "application/octet-stream"
	}
}

// Library reports the library summary.
func (api *fakeAPI) Library(ctx context.Context) (LibraryData, error) {
	return api.library, nil
}

// ListAssets filters, sorts and pages the fake assets.
func (api *fakeAPI) ListAssets(ctx context.Context, filter localstore.Filter) (localstore.Page, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	items := make([]localstore.Asset, 0, len(api.assets))
	for _, asset := range api.assets {
		if filter.Trash != (asset.DeletedAt != nil) {
			continue
		}
		if filter.Favorite && !asset.Favorite {
			continue
		}
		if filter.Shared {
			continue
		}
		if filter.Kind != "" && asset.CurrentVersion.Kind != filter.Kind {
			continue
		}
		if filter.Tag != "" && !contains(asset.Tags, filter.Tag) {
			continue
		}
		if filter.Collection != "" && !hasCollection(asset.Collections, filter.Collection) {
			continue
		}
		if filter.Query != "" && !strings.Contains(strings.ToLower(asset.Title), strings.ToLower(filter.Query)) {
			continue
		}
		items = append(items, asset)
	}
	sort.SliceStable(items, func(left, right int) bool {
		switch filter.Sort {
		case "name":
			return strings.ToLower(items[left].Title) < strings.ToLower(items[right].Title)
		case "size":
			return items[left].CurrentVersion.Size > items[right].CurrentVersion.Size
		case "oldest":
			return items[left].CreatedAt.Before(items[right].CreatedAt)
		default:
			return items[left].CreatedAt.After(items[right].CreatedAt)
		}
	})
	total := len(items)
	if filter.Offset > 0 {
		if filter.Offset >= len(items) {
			items = nil
		} else {
			items = items[filter.Offset:]
		}
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = pageSize
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return localstore.Page{Items: items, Total: total, Limit: limit, Offset: filter.Offset}, nil
}

// GetAsset returns one fake asset.
func (api *fakeAPI) GetAsset(ctx context.Context, id string) (localstore.Asset, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	for _, asset := range api.assets {
		if asset.ID == id {
			return asset, nil
		}
	}
	return localstore.Asset{}, fmt.Errorf("asset %s not found", id)
}

// UpdateAsset replaces the metadata of a fake asset.
func (api *fakeAPI) UpdateAsset(ctx context.Context, id string, metadata localstore.Metadata) (localstore.Asset, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	for index := range api.assets {
		if api.assets[index].ID != id {
			continue
		}
		api.assets[index].Title = metadata.Title
		api.assets[index].Description = metadata.Description
		api.assets[index].Tags = metadata.Tags
		api.assets[index].Fields = metadata.Fields
		api.assets[index].Favorite = metadata.Favorite
		api.assets[index].UpdatedAt = api.assets[index].UpdatedAt.Add(time.Hour)
		api.updated = append(api.updated, id)
		return api.assets[index], nil
	}
	return localstore.Asset{}, fmt.Errorf("asset %s not found", id)
}

// TrashAsset trashes a fake asset.
func (api *fakeAPI) TrashAsset(ctx context.Context, id string) error {
	api.mu.Lock()
	defer api.mu.Unlock()
	for index := range api.assets {
		if api.assets[index].ID == id {
			now := time.Now()
			api.assets[index].DeletedAt = &now
			return nil
		}
	}
	return fmt.Errorf("asset %s not found", id)
}

// RestoreAsset restores a fake asset.
func (api *fakeAPI) RestoreAsset(ctx context.Context, id string) (localstore.Asset, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	for index := range api.assets {
		if api.assets[index].ID == id {
			api.assets[index].DeletedAt = nil
			return api.assets[index], nil
		}
	}
	return localstore.Asset{}, fmt.Errorf("asset %s not found", id)
}

// Versions lists the fake version history.
func (api *fakeAPI) Versions(ctx context.Context, id string) ([]localstore.Version, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	return api.versions[id], nil
}

// MakeCurrent makes a fake version current.
func (api *fakeAPI) MakeCurrent(ctx context.Context, id, versionID string) (localstore.Asset, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	for index := range api.assets {
		if api.assets[index].ID != id {
			continue
		}
		for _, version := range api.versions[id] {
			if version.ID == versionID {
				api.assets[index].CurrentVersion = version
				return api.assets[index], nil
			}
		}
	}
	return localstore.Asset{}, fmt.Errorf("version %s not found", versionID)
}

// SetCollections replaces the fake collections of an asset.
func (api *fakeAPI) SetCollections(ctx context.Context, id string, collectionIDs []string) (localstore.Asset, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	for index := range api.assets {
		if api.assets[index].ID != id {
			continue
		}
		collections := make([]localstore.Collection, 0, len(collectionIDs))
		for _, collectionID := range collectionIDs {
			for _, collection := range api.collections {
				if collection.ID == collectionID {
					collections = append(collections, collection)
				}
			}
		}
		api.assets[index].Collections = collections
		return api.assets[index], nil
	}
	return localstore.Asset{}, fmt.Errorf("asset %s not found", id)
}

// Relations lists the fake relationships of an asset.
func (api *fakeAPI) Relations(ctx context.Context, id string) ([]localstore.Relation, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	var relations []localstore.Relation
	for _, relation := range api.relations {
		if relation.SourceID == id || relation.TargetID == id {
			relations = append(relations, relation)
		}
	}
	return relations, nil
}

// CreateRelation adds a fake relationship.
func (api *fakeAPI) CreateRelation(ctx context.Context, assetID, targetID, kind string) (localstore.Relation, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	relation := localstore.Relation{
		ID: fmt.Sprintf("rel-%d", len(api.relations)+1), SourceID: assetID, TargetID: targetID,
		Kind: kind, SourceTitle: "Source", TargetTitle: "Target", CreatedAt: time.Now(),
	}
	api.relations = append(api.relations, relation)
	return relation, nil
}

// RemoveRelation removes a fake relationship.
func (api *fakeAPI) RemoveRelation(ctx context.Context, assetID, relationID string) error {
	api.mu.Lock()
	defer api.mu.Unlock()
	for index := range api.relations {
		if api.relations[index].ID == relationID {
			api.relations = append(api.relations[:index], api.relations[index+1:]...)
			return nil
		}
	}
	return fmt.Errorf("relation %s not found", relationID)
}

// CreateCollection creates a fake collection.
func (api *fakeAPI) CreateCollection(ctx context.Context, name string) (localstore.Collection, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	collection := localstore.Collection{ID: fmt.Sprintf("col-%d", len(api.collections)+1), Name: name}
	api.collections = append(api.collections, collection)
	return collection, nil
}

// DeleteCollection deletes a fake collection.
func (api *fakeAPI) DeleteCollection(ctx context.Context, id string) error {
	api.mu.Lock()
	defer api.mu.Unlock()
	for index := range api.collections {
		if api.collections[index].ID == id {
			api.collections = append(api.collections[:index], api.collections[index+1:]...)
			return nil
		}
	}
	return fmt.Errorf("collection %s not found", id)
}

// ImportFile adds a fake asset for a file of this computer, or reports the
// asset already in the library as a duplicate. It stats the file and calls
// progress, as the real adapter does.
func (api *fakeAPI) ImportFile(ctx context.Context, path, collectionID, versionOf string, progress func(done, total int64)) (UploadResult, error) {
	info, err := os.Stat(path)
	if err != nil {
		return UploadResult{}, err
	}
	if !info.Mode().IsRegular() {
		return UploadResult{}, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	if info.Size() == 0 {
		return UploadResult{}, fmt.Errorf("%s is empty", filepath.Base(path))
	}
	if progress != nil {
		progress(0, info.Size())
		progress(info.Size()/2, info.Size())
		progress(info.Size(), info.Size())
	}
	if err := ctx.Err(); err != nil {
		return UploadResult{}, err
	}
	name := filepath.Base(path)
	api.mu.Lock()
	defer api.mu.Unlock()
	for _, asset := range api.assets {
		if asset.CurrentVersion.Filename == name {
			return UploadResult{Asset: asset, Duplicate: true}, nil
		}
	}
	kind := "other"
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".heic":
		kind = "image"
	case ".mp4", ".mov", ".webm", ".mkv":
		kind = "video"
	case ".wav", ".mp3", ".m4a", ".flac":
		kind = "audio"
	case ".pdf", ".doc", ".docx", ".txt", ".md":
		kind = "document"
	case ".ai", ".psd", ".sketch", ".fig", ".svg":
		kind = "design"
	case ".zip", ".tar", ".gz", ".rar":
		kind = "archive"
	}
	created := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	asset := fakeAsset(fmt.Sprintf("asset-import-%d", len(api.assets)+1),
		strings.TrimSuffix(name, filepath.Ext(name)), kind, name, info.Size(), 0, 0, created, 0)
	if collectionID != "" {
		for _, collection := range api.collections {
			if collection.ID == collectionID {
				asset.Collections = []localstore.Collection{collection}
				break
			}
		}
	}
	api.assets = append(api.assets, asset)
	api.versions[asset.ID] = []localstore.Version{asset.CurrentVersion}
	api.library.AssetCount++
	api.library.VersionCount++
	api.library.OriginalBytes += info.Size()
	if api.library.Kinds == nil {
		api.library.Kinds = map[string]int{}
	}
	api.library.Kinds[kind]++
	return UploadResult{Asset: asset}, nil
}

// Thumbnail renders a small colored JPEG for a fake version, so the rendered
// screens show real pictures.
func (api *fakeAPI) Thumbnail(ctx context.Context, version localstore.Version) ([]byte, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	if api.thumbErr != nil {
		return nil, api.thumbErr
	}
	if data, ok := api.thumbnails[version.ThumbnailRef]; ok {
		return data, nil
	}
	width, height := 96, 64
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	seed := len(version.BlobRef) * 37
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			canvas.Set(x, y, color.RGBA{
				R: uint8((x*2 + seed) % 255),
				G: uint8((y*3 + seed*2) % 255),
				B: uint8((x + y + seed*3) % 255),
				A: 255,
			})
		}
	}
	var buffer bytes.Buffer
	if err := jpeg.Encode(&buffer, canvas, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	data := buffer.Bytes()
	api.thumbnails[version.ThumbnailRef] = data
	return data, nil
}

// OpenOriginal returns some fake bytes.
func (api *fakeAPI) OpenOriginal(ctx context.Context, version localstore.Version) (io.ReadSeekCloser, error) {
	return readSeekNopCloser{bytes.NewReader([]byte("fake original " + version.Filename))}, nil
}

// ExportMetadata writes nothing.
func (api *fakeAPI) ExportMetadata(ctx context.Context, w io.Writer) error { return nil }

// StorageLocation reports a fake location.
func (api *fakeAPI) StorageLocation(ctx context.Context) (StorageLocation, error) {
	return StorageLocation{
		Directory:        "/Users/person/Library/Application Support/AxiomDAM",
		DefaultDirectory: "/Users/person/Library/Application Support/AxiomDAM",
	}, nil
}

// OpenStorageDirectory does nothing.
func (api *fakeAPI) OpenStorageDirectory(ctx context.Context) error { return nil }

// MigrateStorage reports the same location.
func (api *fakeAPI) MigrateStorage(ctx context.Context, directory string) (StorageLocation, error) {
	return StorageLocation{Directory: directory, DefaultDirectory: directory}, nil
}

// CloudSettings returns disabled sync.
func (api *fakeAPI) CloudSettings(ctx context.Context) (cloudsync.Settings, error) {
	return cloudsync.Settings{Prefix: "axiomdam"}, nil
}

// SaveCloudSettings does nothing.
func (api *fakeAPI) SaveCloudSettings(ctx context.Context, settings cloudsync.Settings) error {
	return nil
}

// CloudStatus returns an idle status.
func (api *fakeAPI) CloudStatus(ctx context.Context) (cloudsync.Status, error) {
	return cloudsync.Status{Phase: "idle"}, nil
}

// TestCloud does nothing.
func (api *fakeAPI) TestCloud(ctx context.Context) error { return nil }

// RunCloudSync returns an idle status.
func (api *fakeAPI) RunCloudSync(ctx context.Context, mode string) (cloudsync.Status, error) {
	return cloudsync.Status{Phase: "idle", Message: "Not configured"}, nil
}

// ListWorkspaces returns the fake workspaces.
func (api *fakeAPI) ListWorkspaces(ctx context.Context) ([]workspace.Workspace, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.workspaceCalls = append(api.workspaceCalls, "list")
	return append([]workspace.Workspace(nil), api.workspaces...), nil
}

// CreateWorkspace adds a fake workspace, and the collection that holds its
// files as the real adapter's collection factory does, then records the call.
func (api *fakeAPI) CreateWorkspace(ctx context.Context, name, path string) (workspace.Workspace, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.workspaceCalls = append(api.workspaceCalls, "create:"+name)
	target := workspace.Workspace{
		ID:           fmt.Sprintf("ws-%d", len(api.workspaces)+1),
		Name:         name,
		Path:         path,
		CollectionID: fmt.Sprintf("col-ws-%d", len(api.workspaces)+1),
		CreatedAt:    time.Now(),
		Phase:        "idle",
	}
	collection := localstore.Collection{ID: target.CollectionID, Name: name}
	api.collections = append(api.collections, collection)
	api.library.Collections = append(api.library.Collections, collection)
	api.workspaces = append(api.workspaces, target)
	return target, nil
}

// RemoveWorkspace removes a fake workspace.
func (api *fakeAPI) RemoveWorkspace(ctx context.Context, id string) error {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.workspaceCalls = append(api.workspaceCalls, "remove:"+id)
	for index := range api.workspaces {
		if api.workspaces[index].ID == id {
			api.workspaces = append(api.workspaces[:index], api.workspaces[index+1:]...)
			return nil
		}
	}
	return fmt.Errorf("workspace %s not found", id)
}

// SetWorkspacePaused pauses a fake workspace.
func (api *fakeAPI) SetWorkspacePaused(ctx context.Context, id string, paused bool) (workspace.Workspace, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.workspaceCalls = append(api.workspaceCalls, fmt.Sprintf("paused:%s:%v", id, paused))
	for index := range api.workspaces {
		if api.workspaces[index].ID == id {
			api.workspaces[index].Paused = paused
			if paused {
				api.workspaces[index].Phase = "paused"
			} else {
				api.workspaces[index].Phase = "idle"
			}
			return api.workspaces[index], nil
		}
	}
	return workspace.Workspace{}, fmt.Errorf("workspace %s not found", id)
}

// ScanWorkspace records a fake rescan request.
func (api *fakeAPI) ScanWorkspace(ctx context.Context, id string) error {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.workspaceCalls = append(api.workspaceCalls, "scan:"+id)
	return nil
}

// OpenWorkspaceFolder records a fake open request.
func (api *fakeAPI) OpenWorkspaceFolder(ctx context.Context, id string) error {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.workspaceCalls = append(api.workspaceCalls, "open:"+id)
	return nil
}

// readSeekNopCloser adds Close to a bytes.Reader.
type readSeekNopCloser struct{ *bytes.Reader }

// Close closes nothing.
func (readSeekNopCloser) Close() error { return nil }

// contains reports whether the slice holds the value.
func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

// hasCollection reports whether the asset joins the collection.
func hasCollection(collections []localstore.Collection, id string) bool {
	for _, collection := range collections {
		if collection.ID == id {
			return true
		}
	}
	return false
}
