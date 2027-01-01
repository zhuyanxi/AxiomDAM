package localstore

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(context.Background(), filepath.Join(t.TempDir(), "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func input(hash, filename string) IngestInput {
	return IngestInput{BlobRef: "sha224-example", SHA256: strings.Repeat(hash, 64), Size: 42,
		Filename: filename, MIMEType: "image/png", Kind: "image"}
}

func TestLocalCatalogDedupVersionAndSearch(t *testing.T) {
	store := testStore(t)
	asset, duplicate, err := store.Ingest(context.Background(), input("a", "cover.png"))
	if err != nil || duplicate {
		t.Fatalf("initial ingest failed: %+v %v %v", asset, duplicate, err)
	}
	repeated, duplicate, err := store.Ingest(context.Background(), input("a", "renamed.png"))
	if err != nil || !duplicate || repeated.ID != asset.ID {
		t.Fatalf("same content was not deduplicated: %+v %v %v", repeated, duplicate, err)
	}
	metadata := Metadata{Title: "Studio Cover", Description: "Summer Campaign", Tags: []string{"design", " cover ", "design"},
		Fields: map[string]string{"author": "Studio", "license": "Owned"}, Favorite: true}
	asset, err = store.Update(context.Background(), asset.ID, metadata)
	if err != nil || len(asset.Tags) != 2 || !asset.Favorite {
		t.Fatalf("metadata update failed: %+v %v", asset, err)
	}
	for _, filter := range []Filter{
		{Query: "Summer", Tag: "design", Kind: "image", Favorite: true, Fields: map[string]string{"author": "Studio"}},
		{Query: "cover.png"},
	} {
		page, err := store.List(context.Background(), filter)
		if err != nil || page.Total != 1 || len(page.Items) != 1 {
			t.Fatalf("filter %+v returned %+v: %v", filter, page, err)
		}
	}
	collection, err := store.CreateCollection(context.Background(), "Campaign")
	if err != nil {
		t.Fatal(err)
	}
	asset, err = store.SetCollections(context.Background(), asset.ID, []string{collection.ID})
	if err != nil || len(asset.Collections) != 1 {
		t.Fatalf("collection assignment failed: %+v %v", asset.Collections, err)
	}
	version, duplicate, err := store.Ingest(context.Background(), func() IngestInput {
		value := input("b", "cover-v2.png")
		value.VersionOf = asset.ID
		return value
	}())
	if err != nil || duplicate || version.CurrentVersion.Number != 2 {
		t.Fatalf("new version failed: %+v %v %v", version, duplicate, err)
	}
	versions, err := store.Versions(context.Background(), asset.ID)
	if err != nil || len(versions) != 2 || versions[0].Number != 2 {
		t.Fatalf("version history mismatch: %+v %v", versions, err)
	}
	library, err := store.Library(context.Background())
	if err != nil || library.AssetCount != 1 || library.VersionCount != 2 || library.Tags[0].Count != 1 {
		t.Fatalf("library facets mismatch: %+v %v", library, err)
	}
}

func TestRelationsRejectDerivedCyclesAndAllowUsedInCycles(t *testing.T) {
	store := testStore(t)
	first, _, err := store.Ingest(context.Background(), input("a", "first.png"))
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := store.Ingest(context.Background(), input("b", "second.png"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRelation(context.Background(), first.ID, second.ID, "derived_from"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRelation(context.Background(), second.ID, first.ID, "derived_from"); !errors.Is(err, ErrRelationCycle) {
		t.Fatalf("derived_from cycle was not rejected: %v", err)
	}
	if _, err := store.CreateRelation(context.Background(), first.ID, second.ID, "used_in"); err != nil {
		t.Fatalf("used_in relation was rejected: %v", err)
	}
	if _, err := store.CreateRelation(context.Background(), second.ID, first.ID, "used_in"); err != nil {
		t.Fatalf("used_in cycle was rejected: %v", err)
	}
}

func TestSharePinsVersionAndRevocation(t *testing.T) {
	store := testStore(t)
	asset, _, err := store.Ingest(context.Background(), input("a", "cover.png"))
	if err != nil {
		t.Fatal(err)
	}
	share, token, err := store.CreateShare(context.Background(), asset.ID, 24*time.Hour)
	if err != nil || token == "" {
		t.Fatalf("share creation failed: %+v %v", share, err)
	}
	updated := input("b", "cover-v2.png")
	updated.VersionOf = asset.ID
	if _, _, err := store.Ingest(context.Background(), updated); err != nil {
		t.Fatal(err)
	}
	resolved, err := store.ResolveShare(context.Background(), token)
	if err != nil || resolved.Version.ID != share.VersionID || resolved.Version.Number != 1 {
		t.Fatalf("share did not remain pinned: %+v %v", resolved, err)
	}
	if err := store.RevokeShare(context.Background(), asset.ID, share.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveShare(context.Background(), token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked share remained available: %v", err)
	}
}

func TestSnapshotPreservesCatalogRevisionAndRestoresAtomically(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	initialRevision, err := store.Revision(ctx)
	if err != nil || initialRevision != 0 {
		t.Fatalf("new catalog revision should start at zero: %d %v", initialRevision, err)
	}
	asset, _, err := store.Ingest(ctx, input("a", "original.png"))
	if err != nil {
		t.Fatal(err)
	}
	snapshotPath := filepath.Join(t.TempDir(), "catalog.snapshot")
	snapshotRevision, err := store.Snapshot(ctx, snapshotPath)
	if err != nil || snapshotRevision == 0 {
		t.Fatalf("snapshot did not capture a revision: %d %v", snapshotRevision, err)
	}
	storedRevision, err := SnapshotRevision(ctx, snapshotPath)
	if err != nil || storedRevision != snapshotRevision {
		t.Fatalf("snapshot revision mismatch: live=%d snapshot=%d err=%v", snapshotRevision, storedRevision, err)
	}
	_, err = store.Update(ctx, asset.ID, Metadata{Title: "changed after cloud snapshot"})
	if err != nil {
		t.Fatal(err)
	}
	localRevision, err := store.Revision(ctx)
	if err != nil || localRevision <= snapshotRevision {
		t.Fatalf("metadata write did not advance revision: local=%d snapshot=%d err=%v", localRevision, snapshotRevision, err)
	}
	if _, err := store.RestoreSnapshot(ctx, snapshotPath, store.Identity()); err != nil {
		t.Fatal(err)
	}
	restored, err := store.Get(ctx, asset.ID)
	if err != nil || restored.Title != "original" {
		t.Fatalf("snapshot restore did not atomically restore metadata: %+v %v", restored, err)
	}
	restoredRevision, err := store.Revision(ctx)
	if err != nil || restoredRevision != snapshotRevision {
		t.Fatalf("restore changed the synced revision: local=%d snapshot=%d err=%v", restoredRevision, snapshotRevision, err)
	}
}

func TestFormatSQLiteFileURLHandlesWindowsDrivePaths(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
	}{
		{
			input: "/tmp/private library/catalog.sqlite",
			want:  "file:///tmp/private%20library/catalog.sqlite",
		},
		{
			input: "C:/Users/runner/private library/catalog.sqlite",
			want:  "file:///C:/Users/runner/private%20library/catalog.sqlite",
		},
	} {
		if got := formatSQLiteFileURL(tc.input); got != tc.want {
			t.Fatalf("formatSQLiteFileURL(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}
