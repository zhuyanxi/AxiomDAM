package catalog

import (
	"errors"
	"testing"
	"time"
)

func TestCatalogMaintenanceLease(t *testing.T) {
	storage := testStore(t)
	identity, err := storage.Identity(t.Context())
	if err != nil || len(identity) != 36 {
		t.Fatalf("invalid catalog identity %q: %v", identity, err)
	}
	release, err := storage.AcquireLease(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if unexpected, err := storage.AcquireLease(t.Context()); err == nil {
		unexpected()
		t.Fatal("second writer acquired catalog lease")
	}
	release()
	release, err = storage.AcquireLease(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestCleanupIsExplicitAndPreservesRecentTrash(t *testing.T) {
	storage := testStore(t)
	active, _, err := storage.Ingest(t.Context(), sampleInput("7"))
	if err != nil {
		t.Fatal(err)
	}
	old, _, err := storage.Ingest(t.Context(), sampleInput("8"))
	if err != nil {
		t.Fatal(err)
	}
	recent, _, err := storage.Ingest(t.Context(), sampleInput("9"))
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.Trash(t.Context(), old.ID); err != nil {
		t.Fatal(err)
	}
	if err := storage.Trash(t.Context(), recent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.pool.Exec(t.Context(), "UPDATE assets SET deleted_at=now()-interval '60 days' WHERE id=$1", old.ID); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	preview, err := storage.PrepareCleanup(t.Context(), &cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.AssetIDs) != 1 || preview.AssetIDs[0] != old.ID || preview.Versions != 1 {
		t.Fatalf("wrong purge candidates: %+v", preview)
	}
	preview.Close()
	if _, err := storage.Get(t.Context(), old.ID); err != nil {
		t.Fatal("preview deleted metadata")
	}
	cleanup, err := storage.PrepareCleanup(t.Context(), &cutoff)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup.Close()
	if err := cleanup.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.Get(t.Context(), old.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired trash not purged: %v", err)
	}
	for _, id := range []string{active.ID, recent.ID} {
		if _, err := storage.Get(t.Context(), id); err != nil {
			t.Fatal("retained metadata was lost:", err)
		}
	}
}
