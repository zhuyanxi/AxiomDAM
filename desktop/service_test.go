package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

func testDesktopService(t *testing.T) *DesktopService {
	t.Helper()
	t.Setenv("AXIOMDAM_DESKTOP_DATA_DIR", filepath.Join(t.TempDir(), "private library"))
	service, err := NewDesktopService()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := service.shutdown(); err != nil {
			t.Error(err)
		}
	})
	return service
}

func TestDesktopBridgePersistsUploadsAndServesLocalFiles(t *testing.T) {
	service := testDesktopService(t)
	content := []byte("AxiomDAM desktop local asset\n")
	collectionResponse := service.Request("POST", "/api/collections", `{"name":"Desktop test"}`)
	if collectionResponse.Status != http.StatusCreated {
		t.Fatalf("collection creation failed: %+v", collectionResponse)
	}
	var collection struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(collectionResponse.Body), &collection); err != nil {
		t.Fatal(err)
	}
	if collection.ID == "" {
		t.Fatal("local collection did not receive an ID")
	}
	job, err := service.UploadStart("desktop asset.txt", collection.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.UploadChunk(job, base64.StdEncoding.EncodeToString(content)); err != nil {
		t.Fatal(err)
	}
	uploaded, err := service.UploadFinish(job)
	if err != nil || uploaded.Status != http.StatusOK {
		t.Fatalf("local upload failed: %+v %v", uploaded, err)
	}
	var result struct {
		Asset     localstore.Asset `json:"asset"`
		Duplicate bool             `json:"duplicate"`
	}
	if err := json.Unmarshal([]byte(uploaded.Body), &result); err != nil {
		t.Fatal(err)
	}
	if result.Asset.ID == "" || result.Duplicate || len(result.Asset.Collections) != 1 {
		t.Fatalf("unexpected local upload result: %+v", result)
	}
	page := service.Request("GET", "/api/assets?q=desktop%20asset&collection="+collection.ID, "")
	var assets localstore.Page
	if err := json.Unmarshal([]byte(page.Body), &assets); err != nil || page.Status != http.StatusOK || assets.Total != 1 {
		t.Fatalf("local search failed: %+v %v", assets, err)
	}
	duplicate, err := service.UploadStart("renamed copy.txt", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.UploadChunk(duplicate, base64.StdEncoding.EncodeToString(content)); err != nil {
		t.Fatal(err)
	}
	deduplicated, err := service.UploadFinish(duplicate)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(deduplicated.Body, `"duplicate":true`) {
		t.Fatalf("same local content was not deduplicated: %s", deduplicated.Body)
	}
	handler := newDesktopAssetHandler(service, http.NotFoundHandler())
	request := httptest.NewRequest(http.MethodGet, "/api/assets/"+result.Asset.ID+"/file?version="+result.Asset.CurrentVersion.ID+"&download=1", nil)
	request.Header.Set("Range", "bytes=0-6")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusPartialContent || recorder.Body.String() != "AxiomDA" {
		t.Fatalf("local CAS range download failed: status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	shareResponse := service.Request("POST", "/api/assets/"+result.Asset.ID+"/shares", `{"expires_in_hours":24}`)
	var shareResult struct {
		Share localstore.Share `json:"share"`
		URL   string           `json:"url"`
	}
	if shareResponse.Status != http.StatusCreated || json.Unmarshal([]byte(shareResponse.Body), &shareResult) != nil {
		t.Fatalf("local share creation failed: %+v", shareResponse)
	}
	public := service.Request("GET", "/api/public/shares/"+strings.TrimPrefix(shareResult.URL, "/s/"), "")
	var snapshot localstore.PublicShare
	if public.Status != http.StatusOK || json.Unmarshal([]byte(public.Body), &snapshot) != nil || snapshot.Version.ID != result.Asset.CurrentVersion.ID {
		t.Fatalf("local pinned share could not be resolved: %+v %+v", public, snapshot)
	}
	if err := service.store.Trash(t.Context(), result.Asset.ID); err != nil {
		t.Fatal(err)
	}
	public = service.Request("GET", "/api/public/shares/"+strings.TrimPrefix(shareResult.URL, "/s/"), "")
	if public.Status != http.StatusNotFound {
		t.Fatalf("trash did not revoke the local share: %+v", public)
	}
	trashed := service.Request("GET", "/api/assets?trash=true&q=desktop%20asset", "")
	if trashed.Status != http.StatusOK || !strings.Contains(trashed.Body, `"total":1`) {
		t.Fatalf("trash list did not retain the local asset: %+v", trashed)
	}
	restored := service.Request("POST", "/api/assets/"+result.Asset.ID+"/restore", "")
	if restored.Status != http.StatusOK {
		t.Fatalf("local restore failed: %+v", restored)
	}
}

func TestDesktopShareRouteServesTheEmbeddedApp(t *testing.T) {
	service := testDesktopService(t)
	static := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/" {
			t.Errorf("share route was not rewritten to the embedded app entry: %q", request.URL.Path)
		}
		writer.WriteHeader(http.StatusOK)
	})
	handler := newDesktopAssetHandler(service, static)
	request := httptest.NewRequest(http.MethodGet, "/s/local-share-token", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("local share route failed: status=%d", recorder.Code)
	}
}

func TestDesktopCloudSyncSettingsRoutes(t *testing.T) {
	service := testDesktopService(t)
	loaded := service.Request("GET", "/api/cloud-sync/settings", "")
	if loaded.Status != http.StatusOK || !strings.Contains(loaded.Body, `"enabled":false`) {
		t.Fatalf("default sync settings failed: %+v", loaded)
	}
	settings := `{"enabled":true,"bucket":"axiomdam-library","region":"us-west-2","prefix":"private/dam","profile":"creator","auto_sync":true}`
	saved := service.Request("PUT", "/api/cloud-sync/settings", settings)
	if saved.Status != http.StatusOK || !strings.Contains(saved.Body, `"auto_sync":true`) {
		t.Fatalf("sync settings save failed: %+v", saved)
	}
	status := service.Request("GET", "/api/cloud-sync/status", "")
	if status.Status != http.StatusOK || !strings.Contains(status.Body, `"enabled":true`) {
		t.Fatalf("sync status did not reflect saved settings: %+v", status)
	}
	invalid := service.Request("PUT", "/api/cloud-sync/settings", `{"enabled":true,"bucket":"Bad Bucket","region":"us-west-2"}`)
	if invalid.Status != http.StatusBadRequest {
		t.Fatalf("invalid S3 bucket was accepted: %+v", invalid)
	}
}

func TestDesktopLocalLibraryWorkflowIntegration(t *testing.T) {
	service := testDesktopService(t)
	if response := service.Request("GET", "/api/session", ""); response.Status != http.StatusOK {
		t.Fatalf("local session smoke check failed: %+v", response)
	}
	if response := service.Request("GET", "/api/storage", ""); response.Status != http.StatusOK {
		t.Fatalf("storage capacity query failed: %+v", response)
	}

	createdCollection := service.Request("POST", "/api/collections", `{"name":"Campaign"}`)
	var collection localstore.Collection
	if createdCollection.Status != http.StatusCreated || json.Unmarshal([]byte(createdCollection.Body), &collection) != nil {
		t.Fatalf("collection creation failed: %+v", createdCollection)
	}

	originalBytes := testPNG(t, color.RGBA{R: 220, G: 40, B: 30, A: 255})
	original := uploadDesktopTestAsset(t, service, "campaign.png", originalBytes, collection.ID, "")
	if original.CurrentVersion.Number != 1 || !original.CurrentVersion.HasThumbnail || len(original.Collections) != 1 {
		t.Fatalf("initial upload metadata is incomplete: %+v", original)
	}
	metadata := service.Request("PATCH", "/api/assets/"+original.ID,
		`{"title":"Spring Campaign","description":"Approved original","tags":["final","print"],"fields":{"camera":"fixture"},"favorite":true}`)
	var updated localstore.Asset
	if metadata.Status != http.StatusOK || json.Unmarshal([]byte(metadata.Body), &updated) != nil ||
		updated.Title != "Spring Campaign" || len(updated.Tags) != 2 || updated.Fields["camera"] != "fixture" || !updated.Favorite {
		t.Fatalf("metadata update failed: %+v %+v", metadata, updated)
	}

	filtered := service.Request("GET", "/api/assets?q=Spring&tag=final&field.camera=fixture&favorite=true&collection="+collection.ID, "")
	var page localstore.Page
	if filtered.Status != http.StatusOK || json.Unmarshal([]byte(filtered.Body), &page) != nil || page.Total != 1 || page.Items[0].ID != original.ID {
		t.Fatalf("metadata/filter/collection browse failed: %+v %+v", filtered, page)
	}

	secondBytes := testPNG(t, color.RGBA{R: 20, G: 90, B: 210, A: 255})
	secondVersion := uploadDesktopTestAsset(t, service, "campaign-v2.png", secondBytes, "", original.ID)
	if secondVersion.ID != original.ID || secondVersion.CurrentVersion.Number != 2 {
		t.Fatalf("version upload failed: %+v", secondVersion)
	}
	versionsResponse := service.Request("GET", "/api/assets/"+original.ID+"/versions", "")
	var versions []localstore.Version
	if versionsResponse.Status != http.StatusOK || json.Unmarshal([]byte(versionsResponse.Body), &versions) != nil || len(versions) != 2 {
		t.Fatalf("version history query failed: %+v %+v", versionsResponse, versions)
	}
	var firstVersionID string
	for _, version := range versions {
		if version.Number == 1 {
			firstVersionID = version.ID
		}
	}
	selectedVersion := service.Request("PUT", "/api/assets/"+original.ID+"/current-version", `{"version_id":"`+firstVersionID+`"}`)
	if selectedVersion.Status != http.StatusOK || !strings.Contains(selectedVersion.Body, `"number":1`) {
		t.Fatalf("current version selection failed: %+v", selectedVersion)
	}

	thumbnailRequest := httptest.NewRequest(http.MethodGet, "/api/assets/"+original.ID+"/thumbnail?version="+firstVersionID, nil)
	thumbnailResponse := httptest.NewRecorder()
	newDesktopAssetHandler(service, http.NotFoundHandler()).ServeHTTP(thumbnailResponse, thumbnailRequest)
	if thumbnailResponse.Code != http.StatusOK || thumbnailResponse.Header().Get("Content-Type") != "image/jpeg" || thumbnailResponse.Body.Len() == 0 {
		t.Fatalf("local thumbnail stream failed: status=%d type=%q bytes=%d", thumbnailResponse.Code, thumbnailResponse.Header().Get("Content-Type"), thumbnailResponse.Body.Len())
	}
	fileRequest := httptest.NewRequest(http.MethodGet, "/api/assets/"+original.ID+"/versions/"+firstVersionID+"/file", nil)
	fileRequest.Header.Set("Range", "bytes=0-7")
	fileResponse := httptest.NewRecorder()
	newDesktopAssetHandler(service, http.NotFoundHandler()).ServeHTTP(fileResponse, fileRequest)
	if fileResponse.Code != http.StatusPartialContent || !bytes.Equal(fileResponse.Body.Bytes(), originalBytes[:8]) {
		t.Fatalf("version range download failed: status=%d body=%x", fileResponse.Code, fileResponse.Body.Bytes())
	}

	related := uploadDesktopTestAsset(t, service, "notes.txt", []byte("related campaign notes"), "", "")
	relationResponse := service.Request("POST", "/api/assets/"+original.ID+"/relations",
		`{"target_id":"`+related.ID+`","kind":"derived_from"}`)
	if relationResponse.Status != http.StatusCreated {
		t.Fatalf("relation creation failed: %+v", relationResponse)
	}
	relations := service.Request("GET", "/api/assets/"+original.ID+"/relations", "")
	if relations.Status != http.StatusOK || !strings.Contains(relations.Body, `"target_id":"`+related.ID+`"`) {
		t.Fatalf("relation query failed: %+v", relations)
	}

	shareResponse := service.Request("POST", "/api/assets/"+original.ID+"/shares", `{"expires_in_hours":24}`)
	var shareResult struct {
		Share localstore.Share `json:"share"`
		URL   string           `json:"url"`
	}
	if shareResponse.Status != http.StatusCreated || json.Unmarshal([]byte(shareResponse.Body), &shareResult) != nil || shareResult.Share.VersionID != firstVersionID {
		t.Fatalf("version-pinned share creation failed: %+v %+v", shareResponse, shareResult)
	}
	shareToken := strings.TrimPrefix(shareResult.URL, "/s/")
	publicShare := service.Request("GET", "/api/public/shares/"+shareToken, "")
	if publicShare.Status != http.StatusOK || !strings.Contains(publicShare.Body, `"number":1`) {
		t.Fatalf("public share preview resolution failed: %+v", publicShare)
	}
	sharedFileRequest := httptest.NewRequest(http.MethodGet, "/api/public/shares/"+shareToken+"/file", nil)
	sharedFileResponse := httptest.NewRecorder()
	newDesktopAssetHandler(service, http.NotFoundHandler()).ServeHTTP(sharedFileResponse, sharedFileRequest)
	if sharedFileResponse.Code != http.StatusOK || !bytes.Equal(sharedFileResponse.Body.Bytes(), originalBytes) {
		t.Fatalf("shared file preview failed: status=%d bytes=%d", sharedFileResponse.Code, sharedFileResponse.Body.Len())
	}

	exportRequest := httptest.NewRequest(http.MethodGet, "/api/export", nil)
	exportResponse := httptest.NewRecorder()
	newDesktopAssetHandler(service, http.NotFoundHandler()).ServeHTTP(exportResponse, exportRequest)
	if exportResponse.Code != http.StatusOK || exportResponse.Header().Get("Content-Type") != "application/x-ndjson" || !strings.Contains(exportResponse.Body.String(), original.ID) {
		t.Fatalf("metadata export failed: status=%d type=%q", exportResponse.Code, exportResponse.Header().Get("Content-Type"))
	}

	libraryResponse := service.Request("GET", "/api/library", "")
	var library desktopLibrary
	if libraryResponse.Status != http.StatusOK || json.Unmarshal([]byte(libraryResponse.Body), &library) != nil || library.AssetCount != 2 || library.VersionCount != 3 {
		t.Fatalf("library summary failed: %+v %+v", libraryResponse, library)
	}
	trashed := service.Request("DELETE", "/api/assets/"+original.ID, "")
	if trashed.Status != http.StatusNoContent || service.Request("GET", "/api/public/shares/"+shareToken, "").Status != http.StatusNotFound {
		t.Fatalf("trash did not revoke the share: %+v", trashed)
	}
	trashPage := service.Request("GET", "/api/assets?trash=true", "")
	if trashPage.Status != http.StatusOK || !strings.Contains(trashPage.Body, `"total":1`) {
		t.Fatalf("trash listing failed: %+v", trashPage)
	}
	restored := service.Request("POST", "/api/assets/"+original.ID+"/restore", "")
	remainingTrash := service.Request("GET", "/api/assets?trash=true", "")
	if restored.Status != http.StatusOK || remainingTrash.Status != http.StatusOK || !strings.Contains(remainingTrash.Body, `"total":0`) {
		t.Fatalf("asset restore failed: %+v", restored)
	}
}

func TestDesktopUploadCapacityAndSessionLimits(t *testing.T) {
	service := testDesktopService(t)
	service.minFreeBytes = 1 << 62
	if _, err := service.UploadStart("blocked.bin", "", ""); err == nil {
		t.Fatal("upload started while simulated free-space reserve was critical")
	}
	service.minFreeBytes = 1024 << 20

	first, err := service.UploadStart("first.bin", "", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.UploadStart("second.bin", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.UploadStart("third.bin", "", ""); err == nil {
		t.Fatal("a third concurrent upload exceeded the two-session limit")
	}
	service.UploadAbort(first)
	service.UploadAbort(second)

	service.maxUploadBytes = 3
	job, err := service.UploadStart("too-large.bin", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if size, err := service.UploadChunk(job, base64.StdEncoding.EncodeToString([]byte("four"))); err == nil || size != 0 {
		t.Fatalf("upload limit was not enforced: size=%d err=%v", size, err)
	}
	finished, err := service.UploadFinish(job)
	if err != nil || finished.Status != http.StatusBadRequest {
		t.Fatalf("empty upload after rejected oversized chunk was not cleaned up: %+v %v", finished, err)
	}
}

func TestDesktopStorageDirectoryMigrationPersistsAndRetainsSource(t *testing.T) {
	service := testDesktopService(t)
	service.storageEnv = false
	service.storagePref = filepath.Join(t.TempDir(), "preferences", "storage-location.json")
	sourceDirectory := service.dataDir
	content := []byte("local library migration fixture")
	asset := uploadDesktopTestAsset(t, service, "migration.txt", content, "", "")
	destination := filepath.Join(t.TempDir(), "migrated library")
	expectedDirectory, err := canonicalStoragePath(destination)
	if err != nil {
		t.Fatal(err)
	}
	requestBody, err := json.Marshal(map[string]string{"directory": destination})
	if err != nil {
		t.Fatal(err)
	}
	migrated := service.Request("POST", "/api/storage/migrate", string(requestBody))
	var location storageLocation
	if migrated.Status != http.StatusOK || json.Unmarshal([]byte(migrated.Body), &location) != nil {
		t.Fatalf("storage migration failed: %+v", migrated)
	}
	if service.dataDir != expectedDirectory || location.Directory != expectedDirectory || location.PreviousDirectory != sourceDirectory {
		t.Fatalf("storage location was not switched: service=%q response=%+v", service.dataDir, location)
	}
	if _, err := os.Stat(filepath.Join(sourceDirectory, "catalog.sqlite")); err != nil {
		t.Fatalf("source catalog was not retained as a recovery copy: %v", err)
	}
	reader, err := service.blobs.Open(context.Background(), asset.CurrentVersion.BlobRef)
	if err != nil {
		t.Fatal(err)
	}
	migratedContent, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if err := errors.Join(readErr, closeErr); err != nil || !bytes.Equal(migratedContent, content) {
		t.Fatalf("migrated original is unavailable: content=%q err=%v", migratedContent, err)
	}
	preferred, managedByEnvironment, err := resolveStorageDirectory("", service.storagePref, service.defaultDataDir)
	if err != nil || managedByEnvironment || preferred != expectedDirectory {
		t.Fatalf("saved path will not be used after restart: path=%q managed=%v err=%v", preferred, managedByEnvironment, err)
	}
	preferenceInfo, err := os.Stat(service.storagePref)
	if err != nil || preferenceInfo.Mode().Perm() != 0600 {
		t.Fatalf("storage preference permissions are not private: mode=%v err=%v", preferenceInfo.Mode().Perm(), err)
	}

	service.stopAutoSync()
	if err := service.store.Close(); err != nil {
		t.Fatal(err)
	}
	store, blobs, err := openLocalStorage(preferred)
	if err != nil {
		t.Fatal(err)
	}
	service.store, service.blobs = store, blobs
	service.startAutoSync()
	response := service.Request("GET", "/api/assets/"+asset.ID, "")
	if response.Status != http.StatusOK || !strings.Contains(response.Body, asset.CurrentVersion.BlobRef) {
		t.Fatalf("reopened migrated catalog lost the asset: %+v", response)
	}

	secondDestination := filepath.Join(t.TempDir(), "migrated again")
	expectedSecondDirectory, err := canonicalStoragePath(secondDestination)
	if err != nil {
		t.Fatal(err)
	}
	requestBody, err = json.Marshal(map[string]string{"directory": secondDestination})
	if err != nil {
		t.Fatal(err)
	}
	secondMigration := service.Request("POST", "/api/storage/migrate", string(requestBody))
	if secondMigration.Status != http.StatusOK || service.dataDir != expectedSecondDirectory {
		t.Fatalf("second storage migration failed: %+v current=%q", secondMigration, service.dataDir)
	}
	preferred, managedByEnvironment, err = resolveStorageDirectory("", service.storagePref, service.defaultDataDir)
	if err != nil || managedByEnvironment || preferred != expectedSecondDirectory {
		t.Fatalf("repeated migration did not replace the saved path: path=%q managed=%v err=%v", preferred, managedByEnvironment, err)
	}
}

func TestDesktopStorageMigrationRejectsUnsafeTargets(t *testing.T) {
	service := testDesktopService(t)
	service.storageEnv = false
	service.storagePref = filepath.Join(t.TempDir(), "storage-location.json")
	nonEmptyDestination := filepath.Join(t.TempDir(), "not empty")
	if err := os.Mkdir(nonEmptyDestination, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(nonEmptyDestination, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("do not overwrite"), 0600); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]string{"directory": nonEmptyDestination})
	if err != nil {
		t.Fatal(err)
	}
	response := service.Request("POST", "/api/storage/migrate", string(body))
	if response.Status != http.StatusBadRequest || service.dataDir == nonEmptyDestination {
		t.Fatalf("non-empty destination was accepted: %+v", response)
	}
	if content, err := os.ReadFile(sentinel); err != nil || string(content) != "do not overwrite" {
		t.Fatalf("existing destination content changed: %q %v", content, err)
	}
	if _, err := os.Stat(service.storagePref); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed migration persisted a new path: %v", err)
	}
	settingsDirectoryTarget := filepath.Join(filepath.Dir(service.storagePref), "library")
	body, err = json.Marshal(map[string]string{"directory": settingsDirectoryTarget})
	if err != nil {
		t.Fatal(err)
	}
	response = service.Request("POST", "/api/storage/migrate", string(body))
	if response.Status != http.StatusBadRequest {
		t.Fatalf("migration into the settings directory was accepted: %+v", response)
	}

	activeUpload, err := service.UploadStart("unfinished.txt", "", "")
	if err != nil {
		t.Fatal(err)
	}
	activeUploadDestination := filepath.Join(t.TempDir(), "empty destination")
	activeUploadBody, err := json.Marshal(map[string]string{"directory": activeUploadDestination})
	if err != nil {
		service.UploadAbort(activeUpload)
		t.Fatal(err)
	}
	response = service.Request("POST", "/api/storage/migrate", string(activeUploadBody))
	service.UploadAbort(activeUpload)
	if response.Status != http.StatusBadRequest {
		t.Fatalf("migration was allowed with an active upload: %+v", response)
	}
}

func TestDesktopStorageEnvironmentOverrideAndFileBrowserCommands(t *testing.T) {
	service := testDesktopService(t)
	locationResponse := service.Request("GET", "/api/storage/location", "")
	var location storageLocation
	if locationResponse.Status != http.StatusOK || json.Unmarshal([]byte(locationResponse.Body), &location) != nil || !location.EnvironmentManaged || location.Directory == "" || location.DefaultDirectory == "" {
		t.Fatalf("environment-controlled path was not reported: %+v %+v", locationResponse, location)
	}
	response := service.Request("POST", "/api/storage/migrate", `{"directory":"/tmp/ignored"}`)
	if response.Status != http.StatusBadRequest {
		t.Fatalf("environment-controlled directory was changed: %+v", response)
	}
	for _, test := range []struct {
		goos    string
		program string
	}{
		{goos: "darwin", program: "open"},
		{goos: "windows", program: "explorer.exe"},
		{goos: "linux", program: "xdg-open"},
	} {
		program, args, err := fileBrowserCommand(test.goos, "/tmp/a library")
		if err != nil || program != test.program || len(args) != 1 || args[0] != "/tmp/a library" {
			t.Fatalf("unexpected %s folder opener: %q %v %v", test.goos, program, args, err)
		}
	}
}

func TestResolveStorageDirectoryDefaultsAndHonorsPreference(t *testing.T) {
	defaultDirectory := filepath.Join(t.TempDir(), "default")
	preferencePath := filepath.Join(t.TempDir(), "settings", "storage-location.json")
	resolved, managed, err := resolveStorageDirectory("", preferencePath, defaultDirectory)
	if err != nil || managed || resolved != defaultDirectory {
		t.Fatalf("default directory was not selected: path=%q managed=%v err=%v", resolved, managed, err)
	}
	preferredDirectory := filepath.Join(t.TempDir(), "preferred")
	if err := writeStoragePreference(preferencePath, preferredDirectory); err != nil {
		t.Fatal(err)
	}
	resolved, managed, err = resolveStorageDirectory("", preferencePath, defaultDirectory)
	if err != nil || managed || resolved != preferredDirectory {
		t.Fatalf("saved directory preference was ignored: path=%q managed=%v err=%v", resolved, managed, err)
	}
	environmentDirectory := filepath.Join(t.TempDir(), "environment")
	resolved, managed, err = resolveStorageDirectory(environmentDirectory, preferencePath, defaultDirectory)
	if err != nil || !managed || resolved != environmentDirectory {
		t.Fatalf("environment override did not take precedence: path=%q managed=%v err=%v", resolved, managed, err)
	}
}

func uploadDesktopTestAsset(t *testing.T, service *DesktopService, filename string, content []byte, collectionID, versionOf string) localstore.Asset {
	t.Helper()
	job, err := service.UploadStart(filename, collectionID, versionOf)
	if err != nil {
		t.Fatal(err)
	}
	for offset := 0; offset < len(content); offset += 1 << 20 {
		end := min(offset+(1<<20), len(content))
		if _, err := service.UploadChunk(job, base64.StdEncoding.EncodeToString(content[offset:end])); err != nil {
			service.UploadAbort(job)
			t.Fatal(err)
		}
	}
	response, err := service.UploadFinish(job)
	if err != nil || response.Status != http.StatusOK {
		t.Fatalf("upload %q failed: %+v %v", filename, response, err)
	}
	var result struct {
		Asset localstore.Asset `json:"asset"`
	}
	if err := json.Unmarshal([]byte(response.Body), &result); err != nil {
		t.Fatal(err)
	}
	return result.Asset
}

func testPNG(t *testing.T, shade color.RGBA) []byte {
	t.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			canvas.SetRGBA(x, y, shade)
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, canvas); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}
