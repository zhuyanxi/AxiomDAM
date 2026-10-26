package catalog

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axiomdam/axiomdam/internal/testutil"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	storage, err := Open(t.Context(), testutil.Database(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(storage.Close)
	return storage
}

func sampleInput(hash string) IngestInput {
	return IngestInput{BlobRef: "sha224-example", SHA256: strings.Repeat(hash, 64), Size: 42,
		Filename: "cover.png", MIMEType: "image/png", Kind: "image"}
}

func TestConcurrentDeduplicationAndVersions(t *testing.T) {
	storage := testStore(t)
	var workers sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		workers.Go(func() {
			asset, _, err := storage.Ingest(t.Context(), sampleInput("a"))
			if err != nil {
				t.Error(err)
				return
			}
			ids <- asset.ID
		})
	}
	workers.Wait()
	close(ids)
	var firstID string
	for id := range ids {
		if firstID == "" {
			firstID = id
		}
		if id != firstID {
			t.Fatal("concurrent content created multiple assets")
		}
	}
	if firstID == "" {
		t.Fatal("no asset was ingested")
	}
	input := sampleInput("b")
	input.VersionOf = firstID
	asset, duplicate, err := storage.Ingest(t.Context(), input)
	if err != nil || duplicate || asset.CurrentVersion.Number != 2 {
		t.Fatalf("new version failed: %+v %v %v", asset, duplicate, err)
	}
	versions, err := storage.Versions(t.Context(), firstID)
	if err != nil || len(versions) != 2 || versions[1].SHA256 != strings.Repeat("a", 64) {
		t.Fatalf("immutable history was not preserved: %+v %v", versions, err)
	}
	page, err := storage.List(t.Context(), Filter{})
	if err != nil || page.Total != 1 {
		t.Fatalf("expected one asset: %+v %v", page, err)
	}
}

func TestMetadataAndSearch(t *testing.T) {
	storage := testStore(t)
	asset, _, err := storage.Ingest(t.Context(), sampleInput("c"))
	if err != nil {
		t.Fatal(err)
	}
	metadata := Metadata{Title: "Studio cover", Description: "Summer campaign", Favorite: true,
		Tags: []string{"design", "design", " cover "}, Fields: map[string]string{"author": "Studio"}}
	asset, err = storage.Update(t.Context(), asset.ID, metadata)
	if err != nil || len(asset.Tags) != 2 || asset.Fields["author"] != "Studio" {
		t.Fatalf("metadata update failed: %+v %v", asset, err)
	}
	for _, filter := range []Filter{{Query: "Summer", Tag: "design", Kind: "image", Favorite: true}, {Query: "Stud"}, {Tag: "cover"}} {
		page, err := storage.List(t.Context(), filter)
		if err != nil || page.Total != 1 {
			t.Fatalf("filter %+v failed: %+v %v", filter, page, err)
		}
	}
	future := time.Now().Add(time.Hour)
	for _, filter := range []Filter{{Query: "' OR 1=1 --"}, {Tag: "absent"}, {Kind: "video"}, {After: &future}, {Trash: true}} {
		page, err := storage.List(t.Context(), filter)
		if err != nil || page.Total != 0 {
			t.Fatalf("filter %+v should match nothing: %+v %v", filter, page, err)
		}
	}
	page, err := storage.List(t.Context(), Filter{Offset: 100})
	if err != nil || page.Total != 1 || len(page.Items) != 0 {
		t.Fatalf("pagination lost total: %+v %v", page, err)
	}
	metadata.Title = " "
	if _, err := storage.Update(t.Context(), asset.ID, metadata); err == nil {
		t.Fatal("empty title accepted")
	}
}
