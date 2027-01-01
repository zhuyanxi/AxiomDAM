package cloudsync

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/aws/smithy-go"
	"github.com/axiomdam/axiomdam/desktop/localstore"
	"perkeep.org/pkg/blob"
)

const manifestSchemaVersion = 1

var ErrConflict = errors.New("cloud and local catalogs both changed; no data was overwritten")

var libraryIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var generationPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

type Catalog interface {
	Identity() string
	Revision(context.Context) (int64, error)
	IsEmpty(context.Context) (bool, error)
	Snapshot(context.Context, string) (int64, error)
	RestoreSnapshot(context.Context, string, string) (string, error)
}

type BlobStore interface {
	ListBlobRefs(context.Context, func(string) error) error
	FetchBlob(context.Context, string) (io.ReadCloser, int64, error)
	ReceiveBlob(context.Context, string, io.Reader) error
}

type StoreFactory func(context.Context, Settings) (ObjectStore, error)

type Manager struct {
	dataDir  string
	catalog  Catalog
	blobs    BlobStore
	factory  StoreFactory
	mutex    sync.Mutex
	workers  sync.WaitGroup
	statusMu sync.RWMutex
	status   Status
}

func NewManager(dataDir string, catalogStore Catalog, blobStore BlobStore, factory StoreFactory) *Manager {
	return &Manager{
		dataDir: dataDir,
		catalog: catalogStore,
		blobs:   blobStore,
		factory: factory,
		status:  Status{Phase: "idle"},
	}
}

func NewDefaultManager(dataDir string, catalogStore Catalog, blobStore BlobStore) *Manager {
	return NewManager(dataDir, catalogStore, blobStore, func(ctx context.Context, settings Settings) (ObjectStore, error) {
		return NewS3ObjectStoreWithEndpoint(ctx, settings.Region, settings.Profile, settings.Endpoint)
	})
}

func (manager *Manager) Settings() (Settings, error) {
	return LoadSettings(filepath.Join(manager.dataDir, "cloud-sync-settings.json"))
}

func (manager *Manager) SaveSettings(settings Settings) error {
	return SaveSettings(filepath.Join(manager.dataDir, "cloud-sync-settings.json"), settings)
}

func (manager *Manager) Status() Status {
	manager.statusMu.RLock()
	defer manager.statusMu.RUnlock()
	return manager.status
}

func (manager *Manager) setStatus(status Status) {
	manager.statusMu.Lock()
	manager.status = status
	manager.statusMu.Unlock()
}

func (manager *Manager) TestConnection(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	settings, err := manager.Settings()
	if err != nil {
		return err
	}
	if !settings.Enabled {
		return errors.New("enable cloud sync and save its settings first")
	}
	remote, err := manager.factory(ctx, settings)
	if err != nil {
		return errors.New("could not load AWS credentials or initialize S3")
	}
	if err := remote.HeadBucket(ctx, settings.Bucket); err != nil {
		return errors.New("could not access the configured S3 bucket; check bucket, region, profile, and IAM permissions")
	}
	return nil
}

func (manager *Manager) RunAutoSync(ctx context.Context) {
	ticker := time.NewTicker(45 * time.Second)
	defer ticker.Stop()
	for {
		settings, err := manager.Settings()
		if err == nil && settings.Enabled && settings.AutoSync {
			_, _ = manager.Sync(ctx, "auto", false)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (manager *Manager) Sync(ctx context.Context, mode string, confirmReplace bool) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	status := Status{Phase: "connecting"}
	manager.setStatus(status)
	if mode != "auto" && mode != "upload" && mode != "download" {
		err := errors.New("sync mode must be auto, upload, or download")
		return manager.fail(status, err, false)
	}
	settings, err := manager.Settings()
	if err != nil {
		return manager.fail(status, err, false)
	}
	if !settings.Enabled {
		err := errors.New("cloud sync is disabled")
		return manager.fail(status, err, false)
	}
	remote, err := manager.factory(ctx, settings)
	if err != nil {
		err = errors.New("could not load AWS credentials or initialize S3")
		return manager.fail(status, err, false)
	}
	if err := remote.HeadBucket(ctx, settings.Bucket); err != nil {
		return manager.fail(status, errors.New("could not access the configured S3 bucket"), false)
	}
	manifestKey := objectKey(settings.Prefix, "manifest.json")
	manifest, etag, exists, err := manager.readManifest(ctx, remote, settings.Bucket, manifestKey)
	if err != nil {
		return manager.fail(status, err, false)
	}
	localRevision, err := manager.catalog.Revision(ctx)
	if err != nil {
		return manager.fail(status, errors.New("could not read local catalog revision"), false)
	}
	localEmpty, err := manager.catalog.IsEmpty(ctx)
	if err != nil {
		return manager.fail(status, errors.New("could not inspect local catalog"), false)
	}
	statePath := filepath.Join(manager.dataDir, "cloud-sync-state", settings.Scope()+".json")
	state, err := loadState(statePath)
	if err != nil {
		return manager.fail(status, err, false)
	}
	if state.Scope != "" && state.Scope != settings.Scope() {
		state = SyncState{}
	}
	if !exists {
		if state.Generation != "" {
			err := fmt.Errorf("remote manifest is missing for the previously synced generation %s", state.Generation)
			return manager.fail(status, err, true)
		}
		if mode == "download" {
			err := errors.New("no remote AxiomDAM catalog exists in this bucket and prefix")
			return manager.fail(status, err, false)
		}
		return manager.upload(ctx, remote, settings, statePath, manifestKey, "", false, manager.catalog.Identity(), status)
	}
	if manifest.SchemaVersion != manifestSchemaVersion || !generationPattern.MatchString(manifest.Generation) ||
		!libraryIDPattern.MatchString(manifest.LibraryID) || len(manifest.CatalogSHA256) != sha256.Size*2 {
		err := errors.New("remote manifest is invalid or uses an unsupported schema")
		return manager.fail(status, err, false)
	}
	expectedCatalogKey := objectKey(libraryPrefix(settings.Prefix, manifest.LibraryID), "catalogs/"+manifest.Generation+".sqlite")
	if manifest.CatalogKey != expectedCatalogKey {
		err := errors.New("remote manifest catalog key is outside its library prefix")
		return manager.fail(status, err, false)
	}
	if state.LibraryID != "" && state.LibraryID != manifest.LibraryID {
		return manager.fail(status, ErrConflict, true)
	}
	status.Generation = manifest.Generation
	status.RemoteRevision = manifest.Revision
	if localEmpty && mode != "upload" {
		return manager.download(ctx, remote, settings, statePath, manifest, status, false)
	}
	if state.Generation == "" {
		if manager.catalog.Identity() == manifest.LibraryID && localRevision == manifest.Revision {
			state = SyncState{Scope: settings.Scope(), LibraryID: manifest.LibraryID, Generation: manifest.Generation, Revision: localRevision}
			if err := saveState(statePath, state); err != nil {
				return manager.fail(status, err, false)
			}
			status.Phase = "synced"
			status.LocalRevision = localRevision
			status.Message = "Local catalog already matches the cloud catalog"
			manager.setStatus(status)
			return status, nil
		}
		if mode != "download" {
			return manager.fail(status, errors.New("this local catalog has not been linked to the remote library; download it or choose a new bucket/prefix"), true)
		}
	}
	if mode == "download" {
		if !confirmReplace && !localEmpty && localRevision != state.Revision {
			err := errors.New("confirm replacing this computer's unsynced catalog before downloading")
			return manager.fail(status, err, true)
		}
		return manager.download(ctx, remote, settings, statePath, manifest, status, !localEmpty)
	}
	if mode == "upload" {
		return manager.upload(ctx, remote, settings, statePath, manifestKey, etag, true, manifest.LibraryID, status)
	}
	if state.Generation == manifest.Generation {
		if localRevision == state.Revision {
			status.Phase = "synced"
			status.LocalRevision = localRevision
			status.Message = "Local and cloud catalogs are in sync"
			status.LastSyncAt = state.LastSyncAt
			manager.setStatus(status)
			return status, nil
		}
		return manager.upload(ctx, remote, settings, statePath, manifestKey, etag, true, state.LibraryID, status)
	}
	if localRevision == state.Revision {
		return manager.download(ctx, remote, settings, statePath, manifest, status, false)
	}
	return manager.fail(status, ErrConflict, true)
}

func (manager *Manager) upload(ctx context.Context, remote ObjectStore, settings Settings, statePath, manifestKey, manifestETag string, manifestExists bool, cloudLibraryID string, status Status) (Status, error) {
	status.Phase = "uploading"
	status.Message = "Uploading changed catalog data"
	manager.setStatus(status)
	if cloudLibraryID == "" {
		cloudLibraryID = manager.catalog.Identity()
	}
	dataPrefix := libraryPrefix(settings.Prefix, cloudLibraryID)
	remoteKeys := map[string]struct{}{}
	if err := remote.List(ctx, settings.Bucket, objectKey(dataPrefix, "blobs/"), func(key string) error {
		remoteKeys[key] = struct{}{}
		return nil
	}); err != nil {
		return manager.fail(status, errors.New("could not list cloud blob objects"), false)
	}
	uploadReference := func(reference string) error {
		key := objectKey(dataPrefix, "blobs/"+reference)
		if _, ok := remoteKeys[key]; ok {
			return nil
		}
		content, size, err := manager.blobs.FetchBlob(ctx, reference)
		if err != nil {
			return fmt.Errorf("read local Perkeep blob %s: %w", reference, err)
		}
		defer content.Close()
		if _, err := remote.PutObject(ctx, settings.Bucket, key, content, size, "application/octet-stream", "", "*"); err != nil && !isPreconditionFailure(err) {
			return fmt.Errorf("upload Perkeep blob %s: %w", reference, err)
		}
		remoteKeys[key] = struct{}{}
		status.UploadBlobs++
		manager.setStatus(status)
		return nil
	}
	if err := manager.blobs.ListBlobRefs(ctx, uploadReference); err != nil {
		return manager.fail(status, err, false)
	}
	generation, err := newGeneration()
	if err != nil {
		return manager.fail(status, err, false)
	}
	catalogPath, err := os.CreateTemp(manager.dataDir, ".cloud-catalog-*.sqlite")
	if err != nil {
		return manager.fail(status, err, false)
	}
	catalogSnapshotPath := catalogPath.Name()
	if err := catalogPath.Close(); err != nil {
		os.Remove(catalogSnapshotPath)
		return manager.fail(status, err, false)
	}
	if err := os.Remove(catalogSnapshotPath); err != nil {
		return manager.fail(status, err, false)
	}
	defer os.Remove(catalogSnapshotPath)
	localRevision, err := manager.catalog.Snapshot(ctx, catalogSnapshotPath)
	if err != nil {
		return manager.fail(status, err, false)
	}
	if err := localstore.RewriteSnapshotIdentity(ctx, catalogSnapshotPath, manager.catalog.Identity(), cloudLibraryID); err != nil {
		return manager.fail(status, err, false)
	}
	if err := manager.blobs.ListBlobRefs(ctx, uploadReference); err != nil {
		return manager.fail(status, fmt.Errorf("upload blobs referenced by catalog snapshot: %w", err), false)
	}
	catalogHash, catalogSize, err := hashFile(catalogSnapshotPath)
	if err != nil {
		return manager.fail(status, err, false)
	}
	catalogKey := objectKey(dataPrefix, "catalogs/"+generation+".sqlite")
	catalogFile, err := os.Open(catalogSnapshotPath)
	if err != nil {
		return manager.fail(status, err, false)
	}
	_, putErr := remote.PutObject(ctx, settings.Bucket, catalogKey, catalogFile, catalogSize, "application/vnd.sqlite3", "", "*")
	closeErr := catalogFile.Close()
	if err := errors.Join(putErr, closeErr); err != nil && !isPreconditionFailure(err) {
		return manager.fail(status, fmt.Errorf("upload catalog snapshot: %w", err), false)
	}
	manifest := Manifest{
		SchemaVersion: manifestSchemaVersion,
		LibraryID:     cloudLibraryID,
		Generation:    generation,
		Revision:      localRevision,
		CatalogKey:    catalogKey,
		CatalogSHA256: catalogHash,
		UpdatedAt:     time.Now().UTC(),
	}
	manifestData, err := json.Marshal(manifest)
	if err != nil {
		return manager.fail(status, err, false)
	}
	manifestFile := filepath.Join(manager.dataDir, ".cloud-manifest-"+generation+".json")
	if err := os.WriteFile(manifestFile, manifestData, 0600); err != nil {
		return manager.fail(status, err, false)
	}
	defer os.Remove(manifestFile)
	body, err := os.Open(manifestFile)
	if err != nil {
		return manager.fail(status, err, false)
	}
	conditionMatch, conditionNone := "", ""
	if manifestExists {
		conditionMatch = manifestETag
		if conditionMatch == "" {
			body.Close()
			return manager.fail(status, errors.New("remote manifest has no ETag; refusing an unsafe overwrite"), true)
		}
	} else {
		conditionNone = "*"
	}
	_, putErr = remote.PutObject(ctx, settings.Bucket, manifestKey, body, int64(len(manifestData)), "application/json", conditionMatch, conditionNone)
	closeErr = body.Close()
	if err := errors.Join(putErr, closeErr); err != nil {
		return manager.fail(status, errors.Join(ErrConflict, err), true)
	}
	now := time.Now().UTC()
	state := SyncState{Scope: settings.Scope(), LibraryID: cloudLibraryID, Generation: generation, Revision: localRevision, LastSyncAt: now}
	if err := saveState(statePath, state); err != nil {
		return manager.fail(status, fmt.Errorf("cloud catalog was published but local sync state could not be saved: %w", err), false)
	}
	status.Phase = "synced"
	status.Generation = generation
	status.LocalRevision = localRevision
	status.RemoteRevision = localRevision
	status.LastSyncAt = now
	status.Message = "Local catalog uploaded to S3"
	manager.setStatus(status)
	return status, nil
}

func (manager *Manager) download(ctx context.Context, remote ObjectStore, settings Settings, statePath string, manifest Manifest, status Status, preserveLocal bool) (Status, error) {
	status.Phase = "downloading"
	status.Message = "Downloading cloud catalog data"
	manager.setStatus(status)
	if preserveLocal {
		backupDir := filepath.Join(manager.dataDir, "cloud-sync-recovery")
		backupPath := filepath.Join(backupDir, fmt.Sprintf("local-%d.sqlite", time.Now().UTC().UnixNano()))
		if _, err := manager.catalog.Snapshot(ctx, backupPath); err != nil {
			return manager.fail(status, fmt.Errorf("preserve local catalog before download: %w", err), false)
		}
	}
	dataPrefix := libraryPrefix(settings.Prefix, manifest.LibraryID)
	catalogObject, err := remote.GetObject(ctx, settings.Bucket, manifest.CatalogKey)
	if err != nil {
		return manager.fail(status, errors.New("could not download remote catalog snapshot"), false)
	}
	catalogFile, err := os.CreateTemp(manager.dataDir, ".cloud-remote-*.sqlite")
	if err != nil {
		catalogObject.Body.Close()
		return manager.fail(status, err, false)
	}
	catalogPath := catalogFile.Name()
	defer os.Remove(catalogPath)
	digest := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(catalogFile, digest), catalogObject.Body)
	closeErr := errors.Join(catalogObject.Body.Close(), catalogFile.Sync(), catalogFile.Close())
	if err := errors.Join(copyErr, closeErr); err != nil {
		return manager.fail(status, err, false)
	}
	if hex.EncodeToString(digest.Sum(nil)) != manifest.CatalogSHA256 {
		return manager.fail(status, errors.New("downloaded catalog checksum does not match the manifest"), false)
	}
	identity, err := localstore.SnapshotIdentity(ctx, catalogPath)
	if err != nil || identity != manifest.LibraryID {
		return manager.fail(status, errors.New("downloaded catalog identity does not match the manifest"), false)
	}
	revision, err := localstore.SnapshotRevision(ctx, catalogPath)
	if err != nil || revision != manifest.Revision {
		return manager.fail(status, errors.New("downloaded catalog revision does not match the manifest"), false)
	}
	rootRefs, err := localstore.SnapshotBlobRoots(ctx, catalogPath)
	if err != nil {
		return manager.fail(status, errors.New("could not enumerate catalog blob roots"), false)
	}
	localRefs := map[string]struct{}{}
	if err := manager.blobs.ListBlobRefs(ctx, func(reference string) error {
		localRefs[reference] = struct{}{}
		return nil
	}); err != nil {
		return manager.fail(status, errors.New("could not enumerate local Perkeep blobs"), false)
	}
	remoteRefs := map[string]struct{}{}
	blobPrefix := objectKey(dataPrefix, "blobs/")
	if err := remote.List(ctx, settings.Bucket, blobPrefix, func(key string) error {
		if !strings.HasPrefix(key, blobPrefix) {
			return errors.New("S3 returned an object outside the requested blob prefix")
		}
		reference := strings.TrimPrefix(key, blobPrefix)
		if _, valid := blob.Parse(reference); !valid {
			return errors.New("remote blob object has an invalid Perkeep reference")
		}
		remoteRefs[reference] = struct{}{}
		if _, exists := localRefs[reference]; exists {
			return nil
		}
		content, err := remote.GetObject(ctx, settings.Bucket, key)
		if err != nil {
			return fmt.Errorf("download Perkeep blob %s: %w", reference, err)
		}
		receiveErr := manager.blobs.ReceiveBlob(ctx, reference, content.Body)
		closeErr := content.Body.Close()
		if err := errors.Join(receiveErr, closeErr); err != nil {
			return fmt.Errorf("verify Perkeep blob %s: %w", reference, err)
		}
		status.DownloadBlobs++
		manager.setStatus(status)
		return nil
	}); err != nil {
		return manager.fail(status, fmt.Errorf("download cloud Perkeep blobs: %w", err), false)
	}
	for _, reference := range rootRefs {
		if _, exists := remoteRefs[reference]; !exists {
			return manager.fail(status, fmt.Errorf("remote catalog references missing blob %s", reference), false)
		}
	}
	localIdentity := manager.catalog.Identity()
	if err := localstore.RewriteSnapshotIdentity(ctx, catalogPath, manifest.LibraryID, localIdentity); err != nil {
		return manager.fail(status, err, false)
	}
	if _, err := manager.catalog.RestoreSnapshot(ctx, catalogPath, localIdentity); err != nil {
		return manager.fail(status, err, false)
	}
	now := time.Now().UTC()
	state := SyncState{Scope: settings.Scope(), LibraryID: manifest.LibraryID, Generation: manifest.Generation, Revision: manifest.Revision, LastSyncAt: now}
	if err := saveState(statePath, state); err != nil {
		return manager.fail(status, fmt.Errorf("remote catalog restored but local sync state could not be saved: %w", err), false)
	}
	status.Phase = "synced"
	status.Generation = manifest.Generation
	status.LocalRevision = manifest.Revision
	status.RemoteRevision = manifest.Revision
	status.LastSyncAt = now
	status.Message = "Cloud catalog downloaded to this computer"
	manager.setStatus(status)
	return status, nil
}

func (manager *Manager) readManifest(ctx context.Context, remote ObjectStore, bucket, key string) (Manifest, string, bool, error) {
	object, err := remote.GetObject(ctx, bucket, key)
	if errors.Is(err, ErrObjectNotFound) {
		return Manifest{}, "", false, nil
	}
	if err != nil {
		return Manifest{}, "", false, errors.New("could not read the cloud catalog manifest")
	}
	defer object.Body.Close()
	var manifest Manifest
	if err := json.NewDecoder(io.LimitReader(object.Body, 1<<20)).Decode(&manifest); err != nil {
		return Manifest{}, "", false, errors.New("cloud catalog manifest is invalid")
	}
	return manifest, object.ETag, true, nil
}

func (manager *Manager) fail(status Status, err error, conflict bool) (Status, error) {
	status.Phase = "error"
	status.Conflict = conflict
	if conflict {
		status.Phase = "conflict"
		status.Message = ErrConflict.Error()
	} else {
		status.Message = err.Error()
	}
	status.LastError = err.Error()
	manager.setStatus(status)
	return status, err
}

func (manager *Manager) StartAutoSync(ctx context.Context) {
	manager.workers.Add(1)
	go func() {
		defer manager.workers.Done()
		manager.syncIfEnabled(ctx)
		ticker := time.NewTicker(45 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				manager.syncIfEnabled(ctx)
			}
		}
	}()
}

func (manager *Manager) Wait() {
	manager.workers.Wait()
	manager.mutex.Lock()
	manager.mutex.Unlock()
}

func (manager *Manager) syncIfEnabled(ctx context.Context) {
	settings, err := manager.Settings()
	if err == nil && settings.Enabled && settings.AutoSync {
		_, _ = manager.Sync(ctx, "auto", false)
	}
}

func objectKey(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "/" + name
}

func libraryPrefix(prefix, libraryID string) string {
	base := objectKey(prefix, "libraries")
	return objectKey(base, libraryID)
}

func newGeneration() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

func hashFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	digest := sha256.New()
	size, err := io.Copy(digest, file)
	return hex.EncodeToString(digest.Sum(nil)), size, err
}

func isPreconditionFailure(err error) bool {
	var apiError smithy.APIError
	if errors.As(err, &apiError) {
		switch apiError.ErrorCode() {
		case "PreconditionFailed", "ConditionalRequestConflict":
			return true
		}
	}
	return false
}
