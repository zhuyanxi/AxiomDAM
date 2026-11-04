package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
