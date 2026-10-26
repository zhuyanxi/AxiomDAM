package catalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestShareSnapshotRevocationAndTrash(t *testing.T) {
	storage := testStore(t)
	asset, _, err := storage.Ingest(t.Context(), sampleInput("d"))
	if err != nil {
		t.Fatal(err)
	}
	share, token, err := storage.CreateShare(t.Context(), asset.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var storedHash []byte
	if err := storage.pool.QueryRow(t.Context(), "SELECT token_hash FROM shares WHERE id=$1", share.ID).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	expectedHash := sha256.Sum256([]byte(token))
	if !bytes.Equal(storedHash, expectedHash[:]) {
		t.Fatal("share token was not stored as a digest")
	}
	input := sampleInput("e")
	input.VersionOf = asset.ID
	if _, _, err := storage.Ingest(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	resolved, err := storage.ResolveShare(t.Context(), token)
	if err != nil || resolved.Version.Number != 1 {
		t.Fatalf("share followed the mutable current version: %+v %v", resolved, err)
	}
	if err := storage.Trash(t.Context(), asset.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.ResolveShare(t.Context(), token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("trashed asset share still accessible: %v", err)
	}
	if _, err := storage.Restore(t.Context(), asset.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.ResolveShare(t.Context(), token); !errors.Is(err, ErrNotFound) {
		t.Fatal("restoring an asset reactivated a revoked share")
	}
	expired, expiredToken, err := storage.CreateShare(t.Context(), asset.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storage.pool.Exec(t.Context(), "UPDATE shares SET expires_at=now()-interval '1 second' WHERE id=$1", expired.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.ResolveShare(t.Context(), expiredToken); !errors.Is(err, ErrNotFound) {
		t.Fatal("expired share accessible")
	}
	if _, _, err := storage.CreateShare(t.Context(), asset.ID, 90*24*time.Hour); err == nil {
		t.Fatal("unbounded share lifetime accepted")
	}
}

func TestCollectionsVersionRestoreAndExport(t *testing.T) {
	storage := testStore(t)
	collection, err := storage.CreateCollection(t.Context(), "Campaign")
	if err != nil {
		t.Fatal(err)
	}
	input := sampleInput("f")
	input.CollectionID = collection.ID
	asset, _, err := storage.Ingest(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	firstVersion := asset.CurrentVersion.ID
	input = sampleInput("1")
	input.VersionOf = asset.ID
	asset, _, err = storage.Ingest(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	asset, err = storage.MakeCurrent(t.Context(), asset.ID, firstVersion)
	if err != nil || asset.CurrentVersion.Number != 1 {
		t.Fatalf("version restore failed: %+v %v", asset, err)
	}
	library, err := storage.Library(t.Context())
	if err != nil || library.AssetCount != 1 || library.VersionCount != 2 || library.Collections[0].Count != 1 {
		t.Fatalf("incorrect library summary: %+v %v", library, err)
	}
	var export bytes.Buffer
	if err := storage.Export(t.Context(), &export); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&export)
	var header, record map[string]json.RawMessage
	if err := decoder.Decode(&header); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&record); err != nil || len(record["versions"]) == 0 {
		t.Fatalf("invalid metadata export: %s %v", export.String(), err)
	}
	if err := storage.DeleteCollection(t.Context(), collection.ID); err != nil {
		t.Fatal(err)
	}
	asset, err = storage.Get(t.Context(), asset.ID)
	if err != nil || len(asset.Collections) != 0 {
		t.Fatal("collection deletion damaged an asset")
	}
}
