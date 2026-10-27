package httpapi

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/axiomdam/axiomdam/internal/blobstore"
	"github.com/axiomdam/axiomdam/internal/catalog"
	"github.com/axiomdam/axiomdam/internal/config"
	"github.com/axiomdam/axiomdam/internal/testutil"
)

const testToken = "local-test-access-key-not-a-production-secret"

func setupServer(t *testing.T) (*httptest.Server, *http.Client) {
	return setupServerWithConfig(t, nil)
}

func setupServerWithConfig(t *testing.T, adjust func(*config.Config)) (*httptest.Server, *http.Client) {
	t.Helper()
	storage, err := catalog.Open(t.Context(), testutil.Database(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(storage.Close)
	dataDir := t.TempDir()
	blobs, err := blobstore.New(filepath.Join(dataDir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	configuration := config.Config{Token: testToken, PublicURL: "http://localhost:8080", DataDir: dataDir,
		MaxUploadBytes: 1 << 20, Version: "test"}
	if adjust != nil {
		adjust(&configuration)
	}
	ui := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>AxiomDAM</title>")}}
	handler, err := New(configuration, storage, blobs, ui, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	jar, _ := cookiejar.New(nil)
	return server, &http.Client{Jar: jar}
}

func TestLowStoragePreventsUpload(t *testing.T) {
	server, client := setupServerWithConfig(t, func(configuration *config.Config) {
		configuration.MinFreeBytes = 1 << 60
		configuration.StorageWarnPercent = 85
	})
	response := apiRequest(t, client, "GET", server.URL+"/api/storage", nil, true)
	expectStatus(t, response, http.StatusOK)
	var capacity struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(response.Body).Decode(&capacity); err != nil || capacity.State != "critical" {
		t.Fatalf("missing capacity warning: %+v %v", capacity, err)
	}
	expectStatus(t, uploadFile(t, client, server.URL+"/api/assets", "small.txt", []byte("example")), http.StatusInsufficientStorage)
	page := apiRequest(t, client, "GET", server.URL+"/api/assets", nil, true)
	expectStatus(t, page, http.StatusOK)
}

func TestRelationAPIPrivacyAndValidation(t *testing.T) {
	server, client := setupServer(t)
	ids := []string{}
	for _, filename := range []string{"original.txt", "export.txt"} {
		response := uploadFile(t, client, server.URL+"/api/assets", filename, []byte(filename+" content"))
		expectStatus(t, response, http.StatusCreated)
		var imported struct {
			Asset catalog.Asset `json:"asset"`
		}
		if err := json.NewDecoder(response.Body).Decode(&imported); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, imported.Asset.ID)
	}
	source := server.URL + "/api/assets/" + ids[1]
	target := server.URL + "/api/assets/" + ids[0]
	expectStatus(t, apiRequest(t, client, "GET", source+"/relations", nil, false), http.StatusUnauthorized)
	body := map[string]string{"target_id": ids[0], "kind": "derived_from"}
	response := apiRequest(t, client, "POST", source+"/relations", body, true)
	expectStatus(t, response, http.StatusCreated)
	var relation catalog.Relation
	if err := json.NewDecoder(response.Body).Decode(&relation); err != nil {
		t.Fatal(err)
	}
	response = apiRequest(t, client, "GET", target+"/relations", nil, true)
	var incoming []catalog.Relation
	if err := json.NewDecoder(response.Body).Decode(&incoming); err != nil || len(incoming) != 1 || incoming[0].SourceID != ids[1] {
		t.Fatalf("incoming relation missing: %+v %v", incoming, err)
	}
	expectStatus(t, apiRequest(t, client, "POST", source+"/relations", body, true), http.StatusConflict)
	expectStatus(t, apiRequest(t, client, "POST", target+"/relations", map[string]string{"target_id": ids[1], "kind": "derived_from"}, true), http.StatusConflict)
	expectStatus(t, apiRequest(t, client, "POST", source+"/relations", map[string]string{"target_id": ids[1], "kind": "used_in"}, true), http.StatusBadRequest)
	expectStatus(t, apiRequest(t, client, "POST", source+"/relations", map[string]string{"target_id": "invalid", "kind": "used_in"}, true), http.StatusBadRequest)
	expectStatus(t, apiRequest(t, client, "POST", source+"/relations", map[string]string{"target_id": ids[0], "kind": "unsupported"}, true), http.StatusBadRequest)
	response = apiRequest(t, client, "POST", source+"/shares", map[string]int{"expires_in_hours": 1}, true)
	var shared struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(response.Body).Decode(&shared); err != nil {
		t.Fatal(err)
	}
	token := shared.URL[strings.LastIndex(shared.URL, "/")+1:]
	response = apiRequest(t, client, "GET", server.URL+"/api/public/shares/"+token, nil, false)
	content, err := io.ReadAll(response.Body)
	if err != nil || bytes.Contains(content, []byte("relations")) || bytes.Contains(content, []byte(ids[0])) {
		t.Fatal("public share exposed private relation data")
	}
	expectStatus(t, apiRequest(t, client, "DELETE", source+"/relations/"+relation.ID, nil, true), http.StatusNoContent)
	response = apiRequest(t, client, "GET", target+"/relations", nil, true)
	if err := json.NewDecoder(response.Body).Decode(&incoming); err != nil || len(incoming) != 0 {
		t.Fatal("deleted relation still visible")
	}
}

func TestCustomFieldFiltersAndLibraryFacets(t *testing.T) {
	server, client := setupServer(t)
	for _, value := range []string{"Studio", "Independent"} {
		response := uploadFile(t, client, server.URL+"/api/assets", "field-filter-"+value+".txt", []byte("field filter fixture "+value))
		expectStatus(t, response, http.StatusCreated)
		var imported struct {
			Asset catalog.Asset `json:"asset"`
		}
		if err := json.NewDecoder(response.Body).Decode(&imported); err != nil {
			t.Fatal(err)
		}
		metadata := catalog.Metadata{Title: value, Fields: map[string]string{"author": value, "license": "A&B"}}
		expectStatus(t, apiRequest(t, client, "PATCH", server.URL+"/api/assets/"+imported.Asset.ID, metadata, true), http.StatusOK)
	}
	parameters := url.Values{"field.author": {"Studio"}, "field.license": {"A&B"}}
	response := apiRequest(t, client, "GET", server.URL+"/api/assets?"+parameters.Encode(), nil, true)
	var page catalog.Page
	if err := json.NewDecoder(response.Body).Decode(&page); err != nil || page.Total != 1 || page.Items[0].Fields["author"] != "Studio" {
		t.Fatalf("field filters did not combine: %+v %v", page, err)
	}
	duplicate := url.Values{"field.author": {"Studio", "Independent"}}
	expectStatus(t, apiRequest(t, client, "GET", server.URL+"/api/assets?"+duplicate.Encode(), nil, true), http.StatusBadRequest)
	tooMany := url.Values{}
	for index := range 11 {
		tooMany.Set("field.key"+strconv.Itoa(index), "value")
	}
	expectStatus(t, apiRequest(t, client, "GET", server.URL+"/api/assets?"+tooMany.Encode(), nil, true), http.StatusBadRequest)
	longValue := url.Values{"field.author": {strings.Repeat("x", 1001)}}
	expectStatus(t, apiRequest(t, client, "GET", server.URL+"/api/assets?"+longValue.Encode(), nil, true), http.StatusBadRequest)
	response = apiRequest(t, client, "GET", server.URL+"/api/library", nil, true)
	var library struct {
		FieldFacets []catalog.FieldFacet `json:"field_facets"`
	}
	if err := json.NewDecoder(response.Body).Decode(&library); err != nil {
		t.Fatal(err)
	}
	values := map[string]int{}
	for _, field := range library.FieldFacets {
		if field.Key == "author" {
			for _, facet := range field.Values {
				values[facet.Value] = facet.Count
			}
		}
	}
	if values["Studio"] != 1 || values["Independent"] != 1 {
		t.Fatalf("field facets missing from API: %+v", library.FieldFacets)
	}
}

func apiRequest(t *testing.T, client *http.Client, method, url string, body any, bearer bool) *http.Response {
	t.Helper()
	var encoded io.Reader
	if body != nil {
		content, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		encoded = bytes.NewReader(content)
	}
	request, err := http.NewRequest(method, url, encoded)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://localhost:8080")
	if bearer {
		request.Header.Set("Authorization", "Bearer "+testToken)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	return response
}

func expectStatus(t *testing.T, response *http.Response, expected int) {
	t.Helper()
	if response.StatusCode != expected {
		content, _ := io.ReadAll(response.Body)
		t.Fatalf("expected status %d, got %d: %s", expected, response.StatusCode, content)
	}
}

func uploadFile(t *testing.T, client *http.Client, url, filename string, content []byte) *http.Response {
	return uploadFileWithChecksum(t, client, url, filename, content, "")
}

func uploadFileWithChecksum(t *testing.T, client *http.Client, url, filename string, content []byte, checksum string) *http.Response {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	part.Write(content)
	writer.Close()
	request, err := http.NewRequest(http.MethodPost, url, &body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+testToken)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if checksum != "" {
		request.Header.Set("X-Content-SHA256", checksum)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	return response
}

func TestUploadRejectsContentDifferentFromScanChecksum(t *testing.T) {
	server, client := setupServer(t)
	response := uploadFileWithChecksum(t, client, server.URL+"/api/assets", "scanned.txt", []byte("source changed after hashing"), strings.Repeat("0", 64))
	expectStatus(t, response, http.StatusBadRequest)
	page := apiRequest(t, client, "GET", server.URL+"/api/assets", nil, true)
	var result catalog.Page
	if err := json.NewDecoder(page.Body).Decode(&result); err != nil || result.Total != 0 {
		t.Fatalf("checksum mismatch created an asset: %+v %v", result, err)
	}
}

func imageBytes(t *testing.T) []byte {
	t.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, 40, 20))
	canvas.Set(10, 10, color.RGBA{G: 200, A: 255})
	var output bytes.Buffer
	if err := png.Encode(&output, canvas); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestAuthenticationAndOriginProtection(t *testing.T) {
	server, client := setupServer(t)
	response := apiRequest(t, client, "GET", server.URL+"/api/assets", nil, false)
	expectStatus(t, response, http.StatusUnauthorized)
	response = apiRequest(t, client, "POST", server.URL+"/api/session", map[string]string{"token": "wrong"}, false)
	expectStatus(t, response, http.StatusUnauthorized)
	response = apiRequest(t, client, "POST", server.URL+"/api/session", map[string]string{"token": testToken}, false)
	expectStatus(t, response, http.StatusOK)
	if cookies := response.Cookies(); len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("session cookie is not protected")
	}
	expectStatus(t, apiRequest(t, client, "GET", server.URL+"/api/assets", nil, false), http.StatusOK)
	request, _ := http.NewRequest("POST", server.URL+"/api/collections", strings.NewReader(`{"name":"Attack"}`))
	request.Header.Set("Origin", "https://attacker.example")
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	expectStatus(t, response, http.StatusForbidden)
	expectStatus(t, apiRequest(t, client, "DELETE", server.URL+"/api/session", nil, false), http.StatusNoContent)
	expectStatus(t, apiRequest(t, client, "GET", server.URL+"/api/assets", nil, false), http.StatusUnauthorized)
	expectStatus(t, apiRequest(t, client, "GET", server.URL+"/api/assets/invalid", nil, true), http.StatusBadRequest)
}

func TestClientIPTrustsProxyOnlyWhenConfigured(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/assets", nil)
	request.RemoteAddr = "172.20.0.3:1234"
	request.Header.Set("X-Real-IP", "198.51.100.24")
	server := &Server{configuration: config.Config{TrustProxyHeaders: true}}
	if actual := server.clientIP(request); actual != "198.51.100.24" {
		t.Fatalf("trusted client IP = %q", actual)
	}
	server.configuration.TrustProxyHeaders = false
	if actual := server.clientIP(request); actual != "172.20.0.3" {
		t.Fatalf("untrusted client IP = %q", actual)
	}
	server.configuration.TrustProxyHeaders = true
	request.Header.Set("X-Real-IP", "not-an-ip")
	if actual := server.clientIP(request); actual != "172.20.0.3" {
		t.Fatalf("invalid proxy client IP = %q", actual)
	}
}

func TestUploadSearchRangeAndPublicShare(t *testing.T) {
	server, client := setupServer(t)
	content := imageBytes(t)
	response := uploadFile(t, client, server.URL+"/api/assets", "cover.png", content)
	expectStatus(t, response, http.StatusCreated)
	var imported struct {
		Asset     catalog.Asset `json:"asset"`
		Duplicate bool          `json:"duplicate"`
	}
	if err := json.NewDecoder(response.Body).Decode(&imported); err != nil {
		t.Fatal(err)
	}
	if !imported.Asset.CurrentVersion.HasThumbnail || imported.Asset.CurrentVersion.Width != 40 {
		t.Fatal("thumbnail or image metadata missing")
	}
	assetURL := server.URL + "/api/assets/" + imported.Asset.ID
	expectStatus(t, uploadFile(t, client, server.URL+"/api/assets", "renamed.png", content), http.StatusOK)
	metadata := catalog.Metadata{Title: "Summer cover", Tags: []string{"campaign"}, Fields: map[string]string{"author": "Studio"}}
	expectStatus(t, apiRequest(t, client, "PATCH", assetURL, metadata, true), http.StatusOK)
	response = apiRequest(t, client, "GET", server.URL+"/api/assets?q=Summer&tag=campaign", nil, true)
	var page catalog.Page
	if err := json.NewDecoder(response.Body).Decode(&page); err != nil || page.Total != 1 {
		t.Fatalf("search failed: %+v %v", page, err)
	}
	request, _ := http.NewRequest("GET", assetURL+"/file", nil)
	request.Header.Set("Authorization", "Bearer "+testToken)
	request.Header.Set("Range", "bytes=5-12")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	expectStatus(t, response, http.StatusPartialContent)
	actual, _ := io.ReadAll(response.Body)
	if !bytes.Equal(actual, content[5:13]) {
		t.Fatal("range response contains incorrect bytes")
	}
	response = apiRequest(t, client, "POST", assetURL+"/shares", map[string]int{"expires_in_hours": 24}, true)
	expectStatus(t, response, http.StatusCreated)
	var shared struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(response.Body).Decode(&shared); err != nil {
		t.Fatal(err)
	}
	token := shared.URL[strings.LastIndex(shared.URL, "/")+1:]
	publicURL := server.URL + "/api/public/shares/" + token
	expectStatus(t, apiRequest(t, client, "GET", publicURL, nil, false), http.StatusOK)
	response = apiRequest(t, client, "GET", publicURL+"/file?download=1", nil, false)
	expectStatus(t, response, http.StatusOK)
	actual, _ = io.ReadAll(response.Body)
	if !bytes.Equal(actual, content) || !strings.HasPrefix(response.Header.Get("Content-Disposition"), "attachment") {
		t.Fatal("public original download was not preserved")
	}
	expectStatus(t, apiRequest(t, client, "DELETE", assetURL, nil, true), http.StatusNoContent)
	expectStatus(t, apiRequest(t, client, "GET", publicURL, nil, false), http.StatusNotFound)
	expectStatus(t, apiRequest(t, client, "POST", assetURL+"/restore", nil, true), http.StatusOK)
	expectStatus(t, apiRequest(t, client, "GET", publicURL, nil, false), http.StatusNotFound)
}

func TestUnsafeAndOversizedUploads(t *testing.T) {
	server, client := setupServer(t)
	expectStatus(t, uploadFile(t, client, server.URL+"/api/assets", "large.bin", bytes.Repeat([]byte("x"), (1<<20)+1)), http.StatusRequestEntityTooLarge)
	expectStatus(t, uploadFile(t, client, server.URL+"/api/assets", "empty.txt", nil), http.StatusBadRequest)
	response := uploadFile(t, client, server.URL+"/api/assets", "fake.png", []byte("<!DOCTYPE html><script>alert(1)</script>"))
	expectStatus(t, response, http.StatusCreated)
	var imported struct {
		Asset catalog.Asset `json:"asset"`
	}
	if err := json.NewDecoder(response.Body).Decode(&imported); err != nil {
		t.Fatal(err)
	}
	response = apiRequest(t, client, "GET", server.URL+"/api/assets/"+imported.Asset.ID+"/file", nil, true)
	if !strings.HasPrefix(response.Header.Get("Content-Disposition"), "attachment") || !strings.Contains(response.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatal("active content can execute on the application origin")
	}
	if response.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("MIME sniffing is enabled")
	}
}

func TestMissingOriginAndLoginRateLimit(t *testing.T) {
	server, client := setupServer(t)
	expectStatus(t, apiRequest(t, client, "POST", server.URL+"/api/session", map[string]string{"token": testToken}, false), http.StatusOK)
	request, err := http.NewRequest("POST", server.URL+"/api/collections", strings.NewReader(`{"name":"No origin"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	expectStatus(t, response, http.StatusForbidden)
	for range 9 {
		expectStatus(t, apiRequest(t, client, "POST", server.URL+"/api/session", map[string]string{"token": "incorrect"}, false), http.StatusUnauthorized)
	}
	request, err = http.NewRequest("POST", server.URL+"/api/session", strings.NewReader(`{"token":"incorrect"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Forwarded-For", "203.0.113.111")
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	expectStatus(t, response, http.StatusTooManyRequests)
}

func TestShareRevocationPrecedesConditionalDownload(t *testing.T) {
	server, client := setupServer(t)
	response := uploadFile(t, client, server.URL+"/api/assets", "conditional.png", imageBytes(t))
	var imported struct {
		Asset catalog.Asset `json:"asset"`
	}
	if err := json.NewDecoder(response.Body).Decode(&imported); err != nil {
		t.Fatal(err)
	}
	assetURL := server.URL + "/api/assets/" + imported.Asset.ID
	response = apiRequest(t, client, "POST", assetURL+"/shares", map[string]int{"expires_in_hours": 1}, true)
	var shared struct {
		Share catalog.Share `json:"share"`
		URL   string        `json:"url"`
	}
	if err := json.NewDecoder(response.Body).Decode(&shared); err != nil {
		t.Fatal(err)
	}
	token := shared.URL[strings.LastIndex(shared.URL, "/")+1:]
	publicURL := server.URL + "/api/public/shares/" + token + "/file"
	response = apiRequest(t, client, "GET", publicURL, nil, false)
	expectStatus(t, response, http.StatusOK)
	if response.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("private shared bytes can be cached")
	}
	etag := response.Header.Get("ETag")
	expectStatus(t, apiRequest(t, client, "DELETE", assetURL+"/shares/"+shared.Share.ID, nil, true), http.StatusNoContent)
	request, err := http.NewRequest("GET", publicURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("If-None-Match", etag)
	request.Header.Set("Range", "bytes=0-5")
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	expectStatus(t, response, http.StatusNotFound)
}
