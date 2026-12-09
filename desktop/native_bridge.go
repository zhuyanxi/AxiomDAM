package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/axiomdam/axiomdam/desktop/cloudsync"
	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/desktop/nativeui"
	"github.com/axiomdam/axiomdam/internal/media"
)

// desktopAPI adapts the desktop service to the native UI's data layer: the
// workbench calls these methods from its own goroutines, so each one takes the
// service's read lock (the lock a data directory migration takes for writing)
// and talks to the local store, the blob store and the cloud sync manager
// directly. No HTTP, no JSON, no web front end is involved.
type desktopAPI struct {
	service *DesktopService
}

// newDesktopAPI makes the adapter the window's native UI runs on.
func newDesktopAPI(service *DesktopService) *desktopAPI {
	return &desktopAPI{service: service}
}

// read runs fn while holding the service's data lock.
func (api *desktopAPI) read(fn func() error) error {
	api.service.dataMutex.RLock()
	defer api.service.dataMutex.RUnlock()
	return fn()
}

// Library reports the counts, facets and collections of the library, with the
// storage capacity and session facts.
func (api *desktopAPI) Library(ctx context.Context) (nativeui.LibraryData, error) {
	service := api.service
	var data nativeui.LibraryData
	err := api.read(func() error {
		library, err := service.store.Library(ctx)
		if err != nil {
			return err
		}
		capacity, err := service.capacity()
		if err != nil {
			return err
		}
		data = nativeui.LibraryData{
			Library: library,
			Storage: capacity,
			Session: nativeui.Session{
				Version:        desktopVersion,
				LibraryID:      service.store.Identity(),
				MaxUploadBytes: service.maxUploadBytes,
			},
		}
		return nil
	})
	return data, err
}

// ListAssets returns one page of assets for a filter.
func (api *desktopAPI) ListAssets(ctx context.Context, filter localstore.Filter) (localstore.Page, error) {
	var page localstore.Page
	err := api.read(func() error {
		result, err := api.service.store.List(ctx, filter)
		page = result
		return err
	})
	return page, err
}

// GetAsset returns one asset.
func (api *desktopAPI) GetAsset(ctx context.Context, id string) (localstore.Asset, error) {
	var asset localstore.Asset
	err := api.read(func() error {
		result, err := api.service.store.Get(ctx, id)
		asset = result
		return err
	})
	return asset, err
}

// UpdateAsset replaces the editable metadata of an asset.
func (api *desktopAPI) UpdateAsset(ctx context.Context, id string, metadata localstore.Metadata) (localstore.Asset, error) {
	if err := metadata.Validate(); err != nil {
		return localstore.Asset{}, err
	}
	var asset localstore.Asset
	err := api.read(func() error {
		result, err := api.service.store.Update(ctx, id, metadata)
		asset = result
		return err
	})
	return asset, err
}

// TrashAsset moves an asset to the trash.
func (api *desktopAPI) TrashAsset(ctx context.Context, id string) error {
	return api.read(func() error { return api.service.store.Trash(ctx, id) })
}

// RestoreAsset restores an asset from the trash.
func (api *desktopAPI) RestoreAsset(ctx context.Context, id string) (localstore.Asset, error) {
	var asset localstore.Asset
	err := api.read(func() error {
		result, err := api.service.store.Restore(ctx, id)
		asset = result
		return err
	})
	return asset, err
}

// Versions lists the version history of an asset.
func (api *desktopAPI) Versions(ctx context.Context, id string) ([]localstore.Version, error) {
	var versions []localstore.Version
	err := api.read(func() error {
		result, err := api.service.store.Versions(ctx, id)
		versions = result
		return err
	})
	return versions, err
}

// MakeCurrent makes a version current.
func (api *desktopAPI) MakeCurrent(ctx context.Context, id, versionID string) (localstore.Asset, error) {
	var asset localstore.Asset
	err := api.read(func() error {
		result, err := api.service.store.MakeCurrent(ctx, id, versionID)
		asset = result
		return err
	})
	return asset, err
}

// SetCollections replaces the collections of an asset.
func (api *desktopAPI) SetCollections(ctx context.Context, id string, collectionIDs []string) (localstore.Asset, error) {
	if len(collectionIDs) > 30 {
		return localstore.Asset{}, fmt.Errorf("an asset joins at most 30 collections")
	}
	var asset localstore.Asset
	err := api.read(func() error {
		result, err := api.service.store.SetCollections(ctx, id, collectionIDs)
		asset = result
		return err
	})
	return asset, err
}

// Relations lists the relationships of an asset.
func (api *desktopAPI) Relations(ctx context.Context, id string) ([]localstore.Relation, error) {
	var relations []localstore.Relation
	err := api.read(func() error {
		result, err := api.service.store.Relations(ctx, id)
		relations = result
		return err
	})
	return relations, err
}

// CreateRelation relates an asset to another one.
func (api *desktopAPI) CreateRelation(ctx context.Context, assetID, targetID, kind string) (localstore.Relation, error) {
	var relation localstore.Relation
	err := api.read(func() error {
		result, err := api.service.store.CreateRelation(ctx, assetID, targetID, kind)
		relation = result
		return err
	})
	return relation, err
}

// RemoveRelation removes a relationship.
func (api *desktopAPI) RemoveRelation(ctx context.Context, assetID, relationID string) error {
	return api.read(func() error { return api.service.store.RemoveRelation(ctx, assetID, relationID) })
}

// CreateCollection creates a collection.
func (api *desktopAPI) CreateCollection(ctx context.Context, name string) (localstore.Collection, error) {
	var collection localstore.Collection
	err := api.read(func() error {
		result, err := api.service.store.CreateCollection(ctx, name)
		collection = result
		return err
	})
	return collection, err
}

// DeleteCollection deletes a collection.
func (api *desktopAPI) DeleteCollection(ctx context.Context, id string) error {
	return api.read(func() error { return api.service.store.DeleteCollection(ctx, id) })
}

// importedFile is what one import wrote into the library. The window only
// needs the asset and the duplicate flag; the workspace watcher also needs the
// content hash and size to record in its entries.
type importedFile struct {
	Asset     localstore.Asset
	Duplicate bool
	SHA256    string
	Size      int64
}

// ImportFile imports a file of this computer into the library, as a new asset
// or as a new version of versionOf, optionally into collectionID, under the
// window's upload limit.
func (api *desktopAPI) ImportFile(ctx context.Context, path, collectionID, versionOf string, progress func(done, total int64)) (nativeui.UploadResult, error) {
	imported, err := api.service.importFile(ctx, path, collectionID, versionOf, api.service.maxUploadBytes, progress)
	if err != nil {
		return nativeui.UploadResult{}, err
	}
	return nativeui.UploadResult{Asset: imported.Asset, Duplicate: imported.Duplicate}, nil
}

// importFile imports a file of this computer into the library, as a new asset
// or as a new version of versionOf, optionally into collectionID. It is the
// chunk-upload pipeline of the webview shell without the wire: prepare the
// media, store the original and the thumbnail as blobs, verify the checksum
// and ingest the catalog entry. It streams the file instead of buffering it,
// and it takes the service's read lock, so a storage migration cannot swap the
// store or the blob store under it. maxBytes bounds the file for the caller:
// the window keeps its configured upload limit, the workspace watcher passes
// its own much larger one.
func (service *DesktopService) importFile(ctx context.Context, path, collectionID, versionOf string, maxBytes int64, progress func(done, total int64)) (importedFile, error) {
	filename, err := safeUploadFilename(filepath.Base(path))
	if err != nil {
		return importedFile{}, err
	}
	if collectionID != "" && !desktopUUIDPattern.MatchString(collectionID) {
		return importedFile{}, fmt.Errorf("invalid collection identifier")
	}
	if versionOf != "" && !desktopUUIDPattern.MatchString(versionOf) {
		return importedFile{}, fmt.Errorf("invalid asset identifier")
	}
	info, err := os.Stat(path)
	if err != nil {
		return importedFile{}, err
	}
	if !info.Mode().IsRegular() {
		return importedFile{}, fmt.Errorf("%s is not a regular file", filename)
	}
	if info.Size() == 0 {
		return importedFile{}, fmt.Errorf("%s is empty", filename)
	}
	if info.Size() > maxBytes {
		return importedFile{}, fmt.Errorf("%s exceeds the %s upload limit", filename, humanBytes(maxBytes))
	}
	service.dataMutex.RLock()
	defer service.dataMutex.RUnlock()
	capacity, err := service.capacity()
	if err != nil {
		return importedFile{}, fmt.Errorf("storage capacity could not be checked: %w", err)
	}
	if capacity.State == "critical" {
		return importedFile{}, fmt.Errorf("storage reserve is low; free space before importing")
	}
	prepared, thumbnail, err := media.Prepare(ctx, path, filename)
	if err != nil {
		return importedFile{}, fmt.Errorf("prepare %s: %w", filename, err)
	}
	file, err := os.Open(path)
	if err != nil {
		return importedFile{}, err
	}
	hasher := sha256.New()
	source := io.Reader(io.TeeReader(file, hasher))
	if progress != nil {
		source = &progressReader{reader: source, total: info.Size(), progress: progress}
	}
	original, putErr := service.blobs.Put(ctx, source)
	closeErr := file.Close()
	if err := errors.Join(putErr, closeErr); err != nil {
		return importedFile{}, err
	}
	if hex.EncodeToString(hasher.Sum(nil)) != original.Hash {
		return importedFile{}, fmt.Errorf("%s changed while it was imported", filename)
	}
	thumbnailRef := ""
	if len(thumbnail) > 0 {
		stored, err := service.blobs.Put(ctx, bytes.NewReader(thumbnail))
		if err != nil {
			return importedFile{}, err
		}
		thumbnailRef = stored.Ref
	}
	asset, duplicate, err := service.store.Ingest(ctx, localstore.IngestInput{
		BlobRef:      original.Ref,
		SHA256:       original.Hash,
		Size:         original.Size,
		Filename:     filename,
		MIMEType:     prepared.MIMEType,
		Kind:         prepared.Kind,
		Width:        prepared.Width,
		Height:       prepared.Height,
		ThumbnailRef: thumbnailRef,
		VersionOf:    versionOf,
		CollectionID: collectionID,
	})
	if err != nil {
		return importedFile{}, err
	}
	return importedFile{Asset: asset, Duplicate: duplicate, SHA256: original.Hash, Size: original.Size}, nil
}

// Thumbnail returns the thumbnail bytes of a version.
func (api *desktopAPI) Thumbnail(ctx context.Context, version localstore.Version) ([]byte, error) {
	if version.ThumbnailRef == "" {
		return nil, fmt.Errorf("this version has no thumbnail")
	}
	var data []byte
	err := api.read(func() error {
		reader, err := api.service.blobs.Open(ctx, version.ThumbnailRef)
		if err != nil {
			return err
		}
		defer reader.Close()
		data, err = io.ReadAll(reader)
		return err
	})
	return data, err
}

// OpenOriginal opens the bytes of a version.
func (api *desktopAPI) OpenOriginal(ctx context.Context, version localstore.Version) (io.ReadSeekCloser, error) {
	api.service.dataMutex.RLock()
	defer api.service.dataMutex.RUnlock()
	return api.service.blobs.Open(ctx, version.BlobRef)
}

// ExportMetadata writes the metadata export.
func (api *desktopAPI) ExportMetadata(ctx context.Context, w io.Writer) error {
	return api.read(func() error { return api.service.store.Export(ctx, w) })
}

// StorageLocation reports where the library lives.
func (api *desktopAPI) StorageLocation(ctx context.Context) (nativeui.StorageLocation, error) {
	var location nativeui.StorageLocation
	err := api.read(func() error {
		current := api.service.storageLocation("")
		location = nativeui.StorageLocation{
			Directory:          current.Directory,
			DefaultDirectory:   current.DefaultDirectory,
			EnvironmentManaged: current.EnvironmentManaged,
			PreviousDirectory:  current.PreviousDirectory,
		}
		return nil
	})
	return location, err
}

// OpenStorageDirectory opens the library's directory in the file manager.
func (api *desktopAPI) OpenStorageDirectory(ctx context.Context) error {
	return api.read(func() error { return openStorageDirectory(api.service.dataDir) })
}

// MigrateStorage copies the library to directory and switches to it.
func (api *desktopAPI) MigrateStorage(ctx context.Context, directory string) (nativeui.StorageLocation, error) {
	current, err := api.service.migrateStorageDirectory(directory)
	if err != nil {
		return nativeui.StorageLocation{}, err
	}
	return nativeui.StorageLocation{
		Directory:          current.Directory,
		DefaultDirectory:   current.DefaultDirectory,
		EnvironmentManaged: current.EnvironmentManaged,
		PreviousDirectory:  current.PreviousDirectory,
	}, nil
}

// CloudSettings reports the saved AWS sync settings.
func (api *desktopAPI) CloudSettings(ctx context.Context) (cloudsync.Settings, error) {
	return api.service.cloudSync.Settings()
}

// SaveCloudSettings saves the AWS sync settings.
func (api *desktopAPI) SaveCloudSettings(ctx context.Context, settings cloudsync.Settings) error {
	return api.service.cloudSync.SaveSettings(settings)
}

// CloudStatus reports the cloud sync state.
func (api *desktopAPI) CloudStatus(ctx context.Context) (cloudsync.Status, error) {
	status := api.service.cloudSync.Status()
	settings, err := api.service.cloudSync.Settings()
	if err != nil {
		status.LastError = err.Error()
		return status, nil
	}
	status.Enabled = settings.Enabled
	return status, nil
}

// TestCloud verifies the S3 bucket connection.
func (api *desktopAPI) TestCloud(ctx context.Context) error {
	return api.service.cloudSync.TestConnection(ctx)
}

// RunCloudSync runs the sync in mode auto, upload or download.
func (api *desktopAPI) RunCloudSync(ctx context.Context, mode string) (cloudsync.Status, error) {
	return api.service.cloudSync.Sync(ctx, mode, mode == "download")
}

// progressReader reports how much of a file was read.
type progressReader struct {
	reader   io.Reader
	done     int64
	total    int64
	progress func(done, total int64)
}

// Read reads and reports the progress.
func (r *progressReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 {
		r.done += int64(n)
		if r.progress != nil {
			r.progress(r.done, r.total)
		}
	}
	return n, err
}

// humanBytes formats a byte count for messages.
func humanBytes(bytes int64) string {
	value := float64(bytes)
	units := []string{"B", "KB", "MB", "GB"}
	index := 0
	for value >= 1024 && index < len(units)-1 {
		value /= 1024
		index++
	}
	return fmt.Sprintf("%.0f %s", value, units[index])
}
