package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const importerTestToken = "local-import-test-token-not-for-production"

type fakeImportAPI struct {
	mutex        sync.Mutex
	assets       map[string]bool
	hashes       map[string]string
	nextAsset    int
	uploads      int
	versions     int
	failNextPost bool
	libraryID    string
}

func newFakeImportAPI() *fakeImportAPI {
	return &fakeImportAPI{assets: map[string]bool{}, hashes: map[string]string{}, libraryID: "test-library"}
}

func (fake *fakeImportAPI) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Header.Get("Authorization") != "Bearer "+importerTestToken {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch {
	case request.Method == http.MethodGet && request.URL.Path == "/api/session":
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(map[string]any{"authenticated": true, "max_upload_bytes": 1 << 20, "library_id": fake.libraryID})
	case request.Method == http.MethodGet && strings.HasPrefix(request.URL.Path, "/api/assets/"):
		fake.mutex.Lock()
		_, exists := fake.assets[strings.TrimPrefix(request.URL.Path, "/api/assets/")]
		fake.mutex.Unlock()
		if !exists {
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(map[string]any{"id": strings.TrimPrefix(request.URL.Path, "/api/assets/")})
	case request.Method == http.MethodPost && (request.URL.Path == "/api/assets" || strings.HasSuffix(request.URL.Path, "/versions")):
		fake.mutex.Lock()
		if fake.failNextPost {
			fake.failNextPost = false
			fake.mutex.Unlock()
			http.Error(writer, "temporary failure", http.StatusServiceUnavailable)
			return
		}
		fake.mutex.Unlock()
		if err := request.ParseMultipartForm(1 << 20); err != nil {
			http.Error(writer, "invalid multipart", http.StatusBadRequest)
			return
		}
		file, _, err := request.FormFile("file")
		if err != nil {
			http.Error(writer, "file required", http.StatusBadRequest)
			return
		}
		content, err := io.ReadAll(file)
		file.Close()
		if err != nil {
			http.Error(writer, "read failed", http.StatusBadRequest)
			return
		}
		digest := sha256.Sum256(content)
		hash := hex.EncodeToString(digest[:])
		if request.Header.Get("X-Content-SHA256") != hash {
			http.Error(writer, "content checksum mismatch", http.StatusBadRequest)
			return
		}
		fake.mutex.Lock()
		defer fake.mutex.Unlock()
		if request.URL.Path != "/api/assets" {
			fake.versions++
			assetID := strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, "/api/assets/"), "/versions")
			if !fake.assets[assetID] {
				http.NotFound(writer, request)
				return
			}
			if duplicateID := fake.hashes[hash]; duplicateID != "" {
				if duplicateID != assetID {
					http.Error(writer, "content conflict", http.StatusConflict)
					return
				}
				writer.WriteHeader(http.StatusOK)
				json.NewEncoder(writer).Encode(map[string]any{"asset": map[string]string{"id": assetID}, "duplicate": true})
				return
			}
			fake.hashes[hash] = assetID
			writer.WriteHeader(http.StatusCreated)
			json.NewEncoder(writer).Encode(map[string]any{"asset": map[string]string{"id": assetID}, "duplicate": false})
			return
		}
		fake.uploads++
		if assetID := fake.hashes[hash]; assetID != "" {
			writer.WriteHeader(http.StatusOK)
			json.NewEncoder(writer).Encode(map[string]any{"asset": map[string]string{"id": assetID}, "duplicate": true})
			return
		}
		fake.nextAsset++
		assetID := "asset-" + strings.TrimSpace(string(rune('0'+fake.nextAsset)))
		fake.assets[assetID] = true
		fake.hashes[hash] = assetID
		writer.WriteHeader(http.StatusCreated)
		json.NewEncoder(writer).Encode(map[string]any{"asset": map[string]string{"id": assetID}, "duplicate": false})
	default:
		http.NotFound(writer, request)
	}
}

func TestImportResumesAndVersionsChangedFiles(t *testing.T) {
	source := t.TempDir()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(filepath.Join(source, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	firstPath := filepath.Join(source, "first.txt")
	secondPath := filepath.Join(source, "nested", "second.txt")
	if err := os.WriteFile(firstPath, []byte("first version"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondPath, []byte("second file"), 0600); err != nil {
		t.Fatal(err)
	}
	fake := newFakeImportAPI()
	server := httptest.NewServer(fake)
	defer server.Close()
	options := Options{Source: source, StateDir: state, APIURL: server.URL, Token: importerTestToken}
	first, err := Run(context.Background(), options, io.Discard)
	if err != nil || first.Scanned != 2 || first.Uploaded != 2 || first.Resumed != 0 {
		t.Fatalf("initial import failed: %+v %v", first, err)
	}
	firstRunUploads := fake.uploads
	resumed, err := Run(context.Background(), options, io.Discard)
	if err != nil || resumed.Resumed != 2 || resumed.Uploaded != 0 || fake.uploads != firstRunUploads {
		t.Fatalf("second run did not resume: %+v uploads=%d err=%v", resumed, fake.uploads, err)
	}
	if err := os.WriteFile(firstPath, []byte("first file changed"), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := Run(context.Background(), options, io.Discard)
	if err != nil || changed.Uploaded != 1 || changed.Resumed != 1 || fake.versions != 1 {
		t.Fatalf("changed source did not create a version: %+v versions=%d err=%v", changed, fake.versions, err)
	}
	if err := os.WriteFile(firstPath, []byte("first version"), 0600); err != nil {
		t.Fatal(err)
	}
	reverted, err := Run(context.Background(), options, io.Discard)
	if err != nil || reverted.Duplicate != 1 || fake.versions != 2 {
		t.Fatalf("reverting to an owned earlier version should deduplicate safely: %+v versions=%d err=%v", reverted, fake.versions, err)
	}
	if err := os.WriteFile(firstPath, []byte("first version changed again"), 0600); err != nil {
		t.Fatal(err)
	}
	changedAgain, err := Run(context.Background(), options, io.Discard)
	if err != nil || changedAgain.Uploaded != 1 || fake.versions != 3 {
		t.Fatalf("path lost ownership after reverting to its own version: %+v versions=%d err=%v", changedAgain, fake.versions, err)
	}
	for _, result := range []struct {
		options Options
		want    string
	}{
		{Options{Source: source, StateDir: state, APIURL: server.URL, Token: "bad-token"}, "AXIOMDAM_TOKEN"},
		{Options{Source: source, StateDir: state, APIURL: server.URL, Token: importerTestToken, CollectionID: "invalid"}, "UUID"},
		{Options{Source: source, StateDir: state, APIURL: "http://example.invalid", Token: importerTestToken}, "HTTPS"},
	} {
		_, err := Run(context.Background(), result.options, io.Discard)
		if err == nil || !strings.Contains(err.Error(), result.want) {
			t.Fatalf("expected %q validation error, got %v", result.want, err)
		}
	}
}

func TestImportRetriesFailedFileWithoutCheckpointing(t *testing.T) {
	source := t.TempDir()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.WriteFile(filepath.Join(source, "retry.txt"), []byte("retry after an outage"), 0600); err != nil {
		t.Fatal(err)
	}
	fake := newFakeImportAPI()
	fake.failNextPost = true
	server := httptest.NewServer(fake)
	defer server.Close()
	options := Options{Source: source, StateDir: state, APIURL: server.URL, Token: importerTestToken}
	failed, err := Run(context.Background(), options, io.Discard)
	root, rootErr := canonicalDirectory(source)
	checkpointState, checkpointErr := openCheckpoint(state, checkpointHeader{Source: root, APIURL: server.URL, LibraryID: fake.libraryID})
	if rootErr != nil || checkpointErr != nil {
		t.Fatalf("could not read retry checkpoint: root=%v checkpoint=%v", rootErr, checkpointErr)
	}
	checkpointState.Close()
	if err == nil || failed.Failed != 1 || len(checkpointState.Entries) != 0 {
		t.Fatalf("failed upload was checkpointed: %+v %v", failed, err)
	}
	retried, err := Run(context.Background(), options, io.Discard)
	if err != nil || retried.Uploaded != 1 || retried.Failed != 0 {
		t.Fatalf("failed file did not retry: %+v %v", retried, err)
	}
}

func TestDeduplicatedSourceDoesNotOwnExistingAssetVersions(t *testing.T) {
	source := t.TempDir()
	stateDirectory := filepath.Join(t.TempDir(), "state")
	filename := filepath.Join(source, "source.txt")
	original := []byte("already exists in the library")
	if err := os.WriteFile(filename, original, 0600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(original)
	fake := newFakeImportAPI()
	fake.assets["preexisting"] = true
	fake.hashes[hex.EncodeToString(digest[:])] = "preexisting"
	server := httptest.NewServer(fake)
	defer server.Close()
	options := Options{Source: source, StateDir: stateDirectory, APIURL: server.URL, Token: importerTestToken}
	first, err := Run(context.Background(), options, io.Discard)
	if err != nil || first.Duplicate != 1 || first.Uploaded != 0 {
		t.Fatalf("initial duplicate import failed: %+v %v", first, err)
	}
	root, err := canonicalDirectory(source)
	if err != nil {
		t.Fatal(err)
	}
	checkpointState, err := openCheckpoint(stateDirectory, checkpointHeader{Source: root, APIURL: server.URL, LibraryID: fake.libraryID})
	if err != nil {
		t.Fatal(err)
	}
	if checkpointState.Entries["source.txt"].Versionable {
		checkpointState.Close()
		t.Fatal("deduplicated source was marked as owner of an existing asset")
	}
	checkpointState.Close()
	if err := os.WriteFile(filename, []byte("source diverged from preexisting asset"), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := Run(context.Background(), options, io.Discard)
	if err != nil || changed.Uploaded != 1 || fake.versions != 0 || !fake.assets["asset-1"] {
		t.Fatalf("changed duplicate source modified an existing asset: %+v versions=%d err=%v", changed, fake.versions, err)
	}
}

func TestChangedVersionThatMatchesAnotherAssetFallsBackToDedup(t *testing.T) {
	source := t.TempDir()
	stateDirectory := filepath.Join(t.TempDir(), "state")
	filename := filepath.Join(source, "source.txt")
	if err := os.WriteFile(filename, []byte("owned source content"), 0600); err != nil {
		t.Fatal(err)
	}
	fake := newFakeImportAPI()
	server := httptest.NewServer(fake)
	defer server.Close()
	options := Options{Source: source, StateDir: stateDirectory, APIURL: server.URL, Token: importerTestToken}
	first, err := Run(context.Background(), options, io.Discard)
	if err != nil || first.Uploaded != 1 {
		t.Fatalf("initial upload failed: %+v %v", first, err)
	}
	newContent := []byte("new content owned by another existing asset")
	digest := sha256.Sum256(newContent)
	fake.mutex.Lock()
	fake.assets["preexisting"] = true
	fake.hashes[hex.EncodeToString(digest[:])] = "preexisting"
	fake.mutex.Unlock()
	if err := os.WriteFile(filename, newContent, 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := Run(context.Background(), options, io.Discard)
	if err != nil || changed.Duplicate != 1 || changed.Uploaded != 0 || fake.assets["asset-2"] {
		t.Fatalf("changed source should safely deduplicate instead of writing another asset's version: %+v err=%v", changed, err)
	}
	root, err := canonicalDirectory(source)
	if err != nil {
		t.Fatal(err)
	}
	state, err := openCheckpoint(stateDirectory, checkpointHeader{Source: root, APIURL: server.URL, LibraryID: fake.libraryID})
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	if record := state.Entries["source.txt"]; record.AssetID != "preexisting" || record.Versionable {
		t.Fatalf("deduplicated version ownership was recorded incorrectly: %+v", record)
	}
}
