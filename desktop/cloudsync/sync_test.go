package cloudsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/internal/blobstore"
)

type memoryObject struct {
	data []byte
	etag string
}

type memoryObjects struct {
	mutex   sync.Mutex
	bucket  string
	objects map[string]memoryObject
}

func newMemoryObjects() *memoryObjects {
	return &memoryObjects{bucket: "creative-assets-test", objects: map[string]memoryObject{}}
}

func (store *memoryObjects) HeadBucket(_ context.Context, bucket string) error {
	if bucket != store.bucket {
		return errors.New("bucket not found")
	}
	return nil
}

func (store *memoryObjects) GetObject(_ context.Context, bucket, key string) (Object, error) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	if bucket != store.bucket {
		return Object{}, errors.New("bucket not found")
	}
	object, exists := store.objects[key]
	if !exists {
		return Object{}, ErrObjectNotFound
	}
	return Object{Body: io.NopCloser(bytes.NewReader(object.data)), ETag: object.etag, Size: int64(len(object.data))}, nil
}

func (store *memoryObjects) PutObject(_ context.Context, bucket, key string, body io.Reader, size int64, _, ifMatch, ifNoneMatch string) (string, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return "", err
	}
	if int64(len(data)) != size {
		return "", errors.New("content length mismatch")
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()
	if bucket != store.bucket {
		return "", errors.New("bucket not found")
	}
	previous, exists := store.objects[key]
	if ifNoneMatch == "*" && exists {
		return "", errors.New("PreconditionFailed")
	}
	if ifMatch != "" && (!exists || previous.etag != ifMatch) {
		return "", errors.New("PreconditionFailed")
	}
	digest := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(digest[:]) + `"`
	store.objects[key] = memoryObject{data: data, etag: etag}
	return etag, nil
}

func (store *memoryObjects) List(_ context.Context, bucket, prefix string, visit func(string) error) error {
	store.mutex.Lock()
	keys := []string{}
	for key := range store.objects {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	store.mutex.Unlock()
	if bucket != store.bucket {
		return errors.New("bucket not found")
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := visit(key); err != nil {
			return err
		}
	}
	return nil
}

type testDevice struct {
	store *localstore.Store
	blobs *blobstore.Store
	cloud *Manager
	data  string
}

func newTestDevice(t *testing.T, remote ObjectStore) testDevice {
	t.Helper()
	data := filepath.Join(t.TempDir(), "device data")
	store, err := localstore.Open(t.Context(), filepath.Join(data, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	blobs, err := blobstore.New(filepath.Join(data, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	roots, err := store.BlobRoots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := blobs.Bind(t.Context(), store.Identity(), roots, true); err != nil {
		t.Fatal(err)
	}
	settings := Settings{Enabled: true, Bucket: "creative-assets-test", Region: "us-east-1", Prefix: "test-library", AutoSync: true}
	if err := SaveSettings(filepath.Join(data, "cloud-sync-settings.json"), settings); err != nil {
		t.Fatal(err)
	}
	return testDevice{store: store, blobs: blobs, cloud: NewManager(data, store, blobs, func(context.Context, Settings) (ObjectStore, error) { return remote, nil }), data: data}
}

func addTestAsset(t *testing.T, device testDevice, title, filename, content string) string {
	t.Helper()
	stored, err := device.blobs.Put(t.Context(), strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	asset, _, err := device.store.Ingest(t.Context(), localstore.IngestInput{
		BlobRef: stored.Ref, SHA256: stored.Hash, Size: stored.Size, Filename: filename,
		MIMEType: "text/plain", Kind: "document",
	})
	if err != nil {
		t.Fatal(err)
	}
	metadata := localstore.Metadata{Title: title, Tags: []string{"sync"}}
	if _, err := device.store.Update(t.Context(), asset.ID, metadata); err != nil {
		t.Fatal(err)
	}
	return asset.ID
}

func TestCloudSyncPushPullAndConflictProtection(t *testing.T) {
	remote := newMemoryObjects()
	first := newTestDevice(t, remote)
	assetID := addTestAsset(t, first, "First device", "first.txt", "blob from first device")
	firstUpload, err := first.cloud.Sync(t.Context(), "auto", false)
	if err != nil || firstUpload.Phase != "synced" || firstUpload.UploadBlobs == 0 {
		t.Fatalf("initial upload failed: %+v %v", firstUpload, err)
	}
	firstLocalIdentity := first.store.Identity()

	second := newTestDevice(t, remote)
	secondLocalIdentity := second.store.Identity()
	if secondLocalIdentity == firstLocalIdentity {
		t.Fatal("test devices should have distinct local Perkeep identities")
	}
	secondDownload, err := second.cloud.Sync(t.Context(), "auto", false)
	if err != nil || secondDownload.Phase != "synced" || secondDownload.DownloadBlobs == 0 {
		t.Fatalf("new device download failed: %+v %v", secondDownload, err)
	}
	secondRevision, err := second.store.Revision(t.Context())
	if err != nil || secondRevision != secondDownload.LocalRevision {
		t.Fatalf("downloaded catalog revision drifted: store=%d status=%d err=%v", secondRevision, secondDownload.LocalRevision, err)
	}
	if second.store.Identity() != secondLocalIdentity {
		t.Fatal("cloud sync replaced the second device's local catalog identity")
	}
	page, err := second.store.List(t.Context(), localstore.Filter{})
	if err != nil || page.Total != 1 || page.Items[0].ID != assetID || page.Items[0].Title != "First device" {
		t.Fatalf("second device did not receive the remote catalog: %+v %v", page, err)
	}
	reader, err := second.blobs.Open(t.Context(), page.Items[0].CurrentVersion.BlobRef)
	if err != nil {
		t.Fatal(err)
	}
	data, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if err := errors.Join(readErr, closeErr); err != nil || string(data) != "blob from first device" {
		t.Fatalf("second device blob contents mismatch: %q %v", data, err)
	}
	if err := second.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := localstore.Open(t.Context(), filepath.Join(second.data, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	roots, err := reopened.BlobRoots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	reopenedBlobs, err := blobstore.New(filepath.Join(second.data, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	if err := reopenedBlobs.Bind(t.Context(), reopened.Identity(), roots, true); err != nil {
		t.Fatalf("second device could not reopen its local CAS/catalog pair: %v", err)
	}
	_ = reopened.Close()
	second.store, err = localstore.Open(t.Context(), filepath.Join(second.data, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.store.Close() })
	second.blobs = reopenedBlobs
	second.cloud = NewManager(second.data, second.store, reopenedBlobs, func(context.Context, Settings) (ObjectStore, error) { return remote, nil })
	if _, err := second.store.Update(t.Context(), assetID, localstore.Metadata{Title: "Second device edit", Tags: []string{"sync"}}); err != nil {
		t.Fatal(err)
	}
	secondUpload, err := second.cloud.Sync(t.Context(), "auto", false)
	if err != nil || secondUpload.Phase != "synced" {
		t.Fatalf("second device upload failed: %+v %v", secondUpload, err)
	}
	firstPull, err := first.cloud.Sync(t.Context(), "auto", false)
	if err != nil || firstPull.Phase != "synced" {
		t.Fatalf("first device did not receive second device changes: %+v %v", firstPull, err)
	}
	asset, err := first.store.Get(t.Context(), assetID)
	if err != nil || asset.Title != "Second device edit" {
		t.Fatalf("bidirectional sync did not update first device: %+v %v", asset, err)
	}
	if _, err := first.store.Update(t.Context(), assetID, localstore.Metadata{Title: "First concurrent edit", Tags: []string{"sync"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := second.store.Update(t.Context(), assetID, localstore.Metadata{Title: "Second concurrent edit", Tags: []string{"sync"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := first.cloud.Sync(t.Context(), "auto", false); err != nil {
		t.Fatalf("first concurrent upload failed: %v", err)
	}
	conflict, err := second.cloud.Sync(t.Context(), "auto", false)
	if !errors.Is(err, ErrConflict) || !conflict.Conflict {
		t.Fatalf("concurrent edits were not reported as a conflict: %+v %v", conflict, err)
	}
	asset, err = second.store.Get(t.Context(), assetID)
	if err != nil || asset.Title != "Second concurrent edit" {
		t.Fatalf("conflict overwrote local unsynced data: %+v %v", asset, err)
	}
}

func TestSettingsNeverContainCredentialsAndValidateBucket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cloud-sync-settings.json")
	settings := Settings{Enabled: true, Bucket: "axiomdam-library", Region: "us-west-2", Endpoint: "https://account-id.r2.cloudflarestorage.com", Profile: "creative", Prefix: "private/dam", AutoSync: true}
	if err := SaveSettings(path, settings); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadSettings(path)
	if err != nil || loaded != settings {
		t.Fatalf("settings round trip failed: %+v %v", loaded, err)
	}
	otherProfile := settings
	otherProfile.Profile = "alternate-credentials"
	if settings.Scope() != otherProfile.Scope() {
		t.Fatal("changing local AWS credentials should not create a different remote sync scope")
	}
	info, err := os.Stat(path)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("settings file permissions are not private: %v %v", info, err)
	}
	if _, err := (Settings{Enabled: true, Bucket: "Not A Bucket", Region: "us-west-2"}).Validate(); err == nil {
		t.Fatal("invalid bucket name was accepted")
	}
}

func TestSettingsValidateS3CompatibleEndpoints(t *testing.T) {
	tests := []struct {
		name     string
		endpoint string
		want     string
		wantErr  bool
	}{
		{name: "R2", endpoint: "https://account-id.r2.cloudflarestorage.com/", want: "https://account-id.r2.cloudflarestorage.com"},
		{name: "B2", endpoint: "https://s3.us-west-004.backblazeb2.com", want: "https://s3.us-west-004.backblazeb2.com"},
		{name: "local MinIO", endpoint: "http://localhost:9000/", want: "http://localhost:9000"},
		{name: "remote HTTP", endpoint: "http://minio.example.com:9000", wantErr: true},
		{name: "embedded credentials", endpoint: "https://user:secret@example.com", wantErr: true},
		{name: "endpoint path", endpoint: "https://example.com/s3", wantErr: true},
		{name: "endpoint query", endpoint: "https://example.com?token=secret", wantErr: true},
		{name: "unsupported scheme", endpoint: "ftp://example.com", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			settings := Settings{Enabled: true, Bucket: "creative-assets-test", Region: "us-east-1", Endpoint: test.endpoint}
			got, err := settings.Validate()
			if test.wantErr {
				if err == nil {
					t.Fatalf("endpoint %q was accepted", test.endpoint)
				}
				return
			}
			if err != nil || got.Endpoint != test.want {
				t.Fatalf("endpoint normalized to %q, err=%v; want %q", got.Endpoint, err, test.want)
			}
		})
	}
}

func TestSyncScopeIncludesS3Endpoint(t *testing.T) {
	aws := Settings{Bucket: "assets", Region: "auto", Prefix: "axiomdam"}
	legacyValue := strings.Join([]string{aws.Bucket, aws.Region, aws.Prefix}, "\n")
	legacyDigest := sha256.Sum256([]byte(legacyValue))
	if aws.Scope() != hex.EncodeToString(legacyDigest[:]) {
		t.Fatal("default AWS S3 settings no longer match their existing sync-state scope")
	}
	r2 := aws
	r2.Endpoint = "https://account-id.r2.cloudflarestorage.com"
	if aws.Scope() == r2.Scope() {
		t.Fatal("changing the S3 endpoint must select a separate local sync state")
	}
}

func TestS3CompatibleEndpointUsesPathStyleRequests(t *testing.T) {
	var requestPath string
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requestPath = request.URL.Path
		response.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	t.Setenv("AWS_ACCESS_KEY_ID", "test-access-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret-key")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")

	store, err := NewS3ObjectStoreWithEndpoint(t.Context(), "us-east-1", "", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.HeadBucket(t.Context(), "creative-assets-test"); err != nil {
		t.Fatalf("custom endpoint request failed: %v", err)
	}
	if requestPath != "/creative-assets-test" {
		t.Fatalf("request path %q, want path-style bucket path", requestPath)
	}
}

func TestCatalogSnapshotIdentityMappingPreservesLocalBinding(t *testing.T) {
	remote := newMemoryObjects()
	device := newTestDevice(t, remote)
	addTestAsset(t, device, "Portable asset", "portable.txt", "portable bytes")
	remoteIdentity := device.store.Identity()
	snapshot := filepath.Join(t.TempDir(), "catalog.sqlite")
	if _, err := device.store.Snapshot(t.Context(), snapshot); err != nil {
		t.Fatal(err)
	}
	localIdentity := "local-device-identity"
	if err := localstore.RewriteSnapshotIdentity(t.Context(), snapshot, remoteIdentity, localIdentity); err != nil {
		t.Fatal(err)
	}
	identity, err := localstore.SnapshotIdentity(t.Context(), snapshot)
	if err != nil || identity != localIdentity {
		t.Fatalf("snapshot identity was not remapped: %q %v", identity, err)
	}
	if device.store.Identity() != remoteIdentity {
		t.Fatal("rewriting a snapshot modified the active local catalog")
	}
}
