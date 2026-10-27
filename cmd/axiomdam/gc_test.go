package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/axiomdam/axiomdam/internal/blobstore"
	"github.com/axiomdam/axiomdam/internal/catalog"
	"github.com/axiomdam/axiomdam/internal/config"
	"github.com/axiomdam/axiomdam/internal/datalock"
	"github.com/axiomdam/axiomdam/internal/testutil"
)

func TestOfflineCleanupRetainsOriginalsAndRequiresBackup(t *testing.T) {
	configuration := config.Config{DatabaseURL: testutil.Database(t), DataDir: t.TempDir()}
	temporary := filepath.Join(configuration.DataDir, "tmp")
	if err := os.Mkdir(temporary, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"upload-interrupted", "keep.txt"} {
		if err := os.WriteFile(filepath.Join(temporary, name), []byte("retained until explicit cleanup"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	storage, err := catalog.Open(t.Context(), configuration.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	blobs, err := blobstore.New(filepath.Join(configuration.DataDir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	content := bytes.Repeat([]byte("shared original bytes\n"), 100000)
	retained, err := blobs.Put(t.Context(), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	asset, _, err := storage.Ingest(t.Context(), catalog.IngestInput{
		BlobRef: retained.Ref, SHA256: retained.Hash, Size: retained.Size,
		Filename: "retained.bin", MIMEType: "application/octet-stream", Kind: "other",
	})
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := blobs.Put(t.Context(), bytes.NewBufferString("aborted upload"))
	if err != nil {
		t.Fatal(err)
	}
	identity, err := storage.Identity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := blobs.Bind(t.Context(), identity, []string{retained.Ref}, true); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := cleanupStorage(t.Context(), configuration, cleanupOptions{Delete: true}, &output); err == nil {
		t.Fatal("unconfirmed deletion accepted")
	}
	lock, err := datalock.Acquire(configuration.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := cleanupStorage(t.Context(), configuration, cleanupOptions{}, &output); err == nil {
		t.Fatal("maintenance ran alongside data writer")
	}
	lock.Close()
	if err := cleanupStorage(t.Context(), configuration, cleanupOptions{}, &output); err != nil {
		t.Fatal(err)
	}
	var report cleanupReport
	if err := json.Unmarshal(output.Bytes(), &report); err != nil || !report.DryRun || report.UnreferencedBlobs == 0 || report.TemporaryFiles != 1 {
		t.Fatalf("bad preview: %+v %v", report, err)
	}
	if _, err := os.Stat(filepath.Join(temporary, "upload-interrupted")); err != nil {
		t.Fatal("preview removed a staging file")
	}
	if reader, err := blobs.Open(t.Context(), orphan.Ref); err != nil {
		t.Fatal("dry-run deleted orphan")
	} else {
		reader.Close()
	}
	output.Reset()
	if err := cleanupStorage(t.Context(), configuration, cleanupOptions{Delete: true, BackupConfirmed: true}, &output); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(temporary, "upload-interrupted")); !os.IsNotExist(err) {
		t.Fatal("abandoned upload was not removed")
	}
	if _, err := os.Stat(filepath.Join(temporary, "keep.txt")); err != nil {
		t.Fatal("unrelated temporary file was removed")
	}
	if _, err := storage.Get(t.Context(), asset.ID); err != nil {
		t.Fatal("catalog asset was lost")
	}
	reader, err := blobs.Open(t.Context(), retained.Ref)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(reader)
	reader.Close()
	if err != nil || !bytes.Equal(content, actual) {
		t.Fatal("retained original damaged")
	}
	if reader, err := blobs.Open(t.Context(), orphan.Ref); err == nil {
		reader.Close()
		t.Fatal("orphan was not collected")
	}
	other := config.Config{DatabaseURL: testutil.Database(t), DataDir: configuration.DataDir}
	if err := cleanupStorage(t.Context(), other, cleanupOptions{}, &output); err == nil {
		t.Fatal("wrong catalog was permitted")
	}
	if err := collectGarbage([]string{"--delete"}, &output); err == nil {
		t.Fatal("CLI accepted unconfirmed deletion")
	}
	if err := collectGarbage([]string{"--purge-trash-after", time.Hour.String()}, &output); err == nil {
		t.Fatal("CLI accepted unsafe retention period")
	}
}
