package ingest

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axiomdam/axiomdam/internal/blobstore"
	"github.com/axiomdam/axiomdam/internal/catalog"
	"github.com/axiomdam/axiomdam/internal/config"
	"github.com/axiomdam/axiomdam/internal/httpapi"
	"github.com/axiomdam/axiomdam/internal/testutil"
)

func TestFolderImportAgainstRealAPIAndPerkeepStore(t *testing.T) {
	databaseURL := testutil.Database(t)
	storage, err := catalog.Open(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	dataDirectory := t.TempDir()
	blobs, err := blobstore.New(filepath.Join(dataDirectory, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	handler, err := httpapi.New(config.Config{
		Token: importerTestToken, PublicURL: "http://localhost:8080", DataDir: dataDirectory,
		MaxUploadBytes: 1 << 20, MinFreeBytes: 64 << 20, StorageWarnPercent: 99, Version: "test",
	}, storage, blobs, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	source := filepath.Join(t.TempDir(), "creative source")
	if err := os.MkdirAll(filepath.Join(source, "exports"), 0700); err != nil {
		t.Fatal(err)
	}
	checkpointDirectory := filepath.Join(t.TempDir(), "import state")
	original := []byte("same image content across distinct source paths")
	firstPath := filepath.Join(source, "exports", "a-final.txt")
	duplicatePath := filepath.Join(source, "z-copy.txt")
	if err := os.WriteFile(firstPath, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(duplicatePath, original, 0600); err != nil {
		t.Fatal(err)
	}
	options := Options{Source: source, StateDir: checkpointDirectory, APIURL: server.URL, Token: importerTestToken}
	first, err := Run(context.Background(), options, io.Discard)
	if err != nil || first.Scanned != 2 || first.Uploaded != 1 || first.Duplicate != 1 {
		t.Fatalf("initial folder import failed: %+v %v", first, err)
	}
	assets, err := storage.List(t.Context(), catalog.Filter{})
	if err != nil || assets.Total != 1 {
		t.Fatalf("duplicate paths created multiple assets: %+v %v", assets, err)
	}
	assetID := assets.Items[0].ID
	resumed, err := Run(context.Background(), options, io.Discard)
	if err != nil || resumed.Resumed != 2 || resumed.Uploaded != 0 || resumed.Duplicate != 0 {
		t.Fatalf("unchanged scan did not resume: %+v %v", resumed, err)
	}
	if err := os.WriteFile(firstPath, []byte("updated content from the owning source path"), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := Run(context.Background(), options, io.Discard)
	if err != nil || changed.Uploaded != 1 || changed.Resumed != 1 {
		t.Fatalf("changed source did not import: %+v %v", changed, err)
	}
	versions, err := storage.Versions(t.Context(), assetID)
	if err != nil || len(versions) != 2 {
		t.Fatalf("changed source did not add exactly one version: %+v %v", versions, err)
	}
	if err := os.WriteFile(firstPath, original, 0600); err != nil {
		t.Fatal(err)
	}
	reverted, err := Run(context.Background(), options, io.Discard)
	if err != nil || reverted.Duplicate != 1 || reverted.Resumed != 1 {
		t.Fatalf("reverting to a known version did not deduplicate safely: %+v %v", reverted, err)
	}
	if err := os.WriteFile(firstPath, []byte("a third revision from the same source path"), 0600); err != nil {
		t.Fatal(err)
	}
	third, err := Run(context.Background(), options, io.Discard)
	if err != nil || third.Uploaded != 1 {
		t.Fatalf("source path lost version ownership after dedup: %+v %v", third, err)
	}
	versions, err = storage.Versions(t.Context(), assetID)
	if err != nil || len(versions) != 3 || versions[0].Number != 3 {
		t.Fatalf("expected three stable source-path versions: %+v %v", versions, err)
	}
	if strings.Contains(options.StateDir, source) {
		t.Fatal("test checkpoint unexpectedly resides in source")
	}
}
