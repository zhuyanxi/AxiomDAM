package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/axiomdam/axiomdam/desktop/cloudsync"
	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/desktop/nativeui"
	"github.com/axiomdam/axiomdam/internal/blobstore"
)

const testDesktopUploadLimit int64 = 1 << 20

// testDesktopService opens a desktop service on a private library in a
// temporary directory. NewDesktopService is driven through the same
// AXIOMDAM_DESKTOP_DATA_DIR override the executable uses, so the rest of the
// environment (the user's real catalog) is never touched.
func testDesktopService(t *testing.T) *DesktopService {
	t.Helper()
	t.Setenv("AXIOMDAM_DESKTOP_DATA_DIR", filepath.Join(t.TempDir(), "private library"))
	service, err := NewDesktopService()
	if err != nil {
		t.Fatal(err)
	}
	service.maxUploadBytes = testDesktopUploadLimit
	service.minFreeBytes = 0
	service.capacitySource = testDesktopCapacitySource
	t.Cleanup(func() {
		if err := service.shutdown(); err != nil {
			t.Error(err)
		}
	})
	return service
}

func testDesktopCapacitySource() (blobstore.Capacity, error) {
	return blobstore.Capacity{
		TotalBytes:     64 << 30,
		AvailableBytes: 32 << 30,
		UsedPercent:   50,
		AvailableFiles: 1 << 20,
	}, nil
}

// testDesktopAPI opens a service and the native data-layer adapter the window
// runs on.
func testDesktopAPI(t *testing.T) (*DesktopService, *desktopAPI) {
	t.Helper()
	service := testDesktopService(t)
	return service, newDesktopAPI(service)
}

// writeTestSource writes an import source file into its own temporary
// directory and returns its path.
func writeTestSource(t *testing.T, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// importTestAsset imports a file through the native adapter and fails the test
// on error.
func importTestAsset(t *testing.T, api *desktopAPI, name string, content []byte, collectionID, versionOf string) nativeui.UploadResult {
	t.Helper()
	result, err := api.ImportFile(context.Background(), writeTestSource(t, name, content), collectionID, versionOf, nil)
	if err != nil {
		t.Fatalf("import %q: %v", name, err)
	}
	return result
}

// testPNG renders a small solid PNG fixture.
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

func TestDesktopAPIExposesLibrarySessionStorageAndCloudSettings(t *testing.T) {
	service, api := testDesktopAPI(t)
	var dataLayer nativeui.API = api
	ctx := context.Background()

	library, err := dataLayer.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if library.AssetCount != 0 || library.VersionCount != 0 || library.TrashCount != 0 {
		t.Fatalf("a new library is not empty: %+v", library.Library)
	}
	if library.Session.Version != desktopVersion || library.Session.LibraryID != service.store.Identity() ||
		library.Session.MaxUploadBytes != service.maxUploadBytes {
		t.Fatalf("unexpected session facts: %+v", library.Session)
	}
	if library.Storage.State == "" {
		t.Fatalf("library did not report the disk capacity: %+v", library.Storage)
	}

	location, err := dataLayer.StorageLocation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if location.Directory != service.dataDir || !location.EnvironmentManaged ||
		location.DefaultDirectory == "" || location.PreviousDirectory != "" {
		t.Fatalf("unexpected storage location: %+v", location)
	}

	settings, err := dataLayer.CloudSettings(ctx)
	if err != nil || settings.Enabled || settings.Prefix == "" {
		t.Fatalf("unexpected default cloud settings: %+v %v", settings, err)
	}
	saved := cloudsync.Settings{Enabled: true, Bucket: "axiomdam-library", Region: "us-west-2",
		Prefix: "private/dam", Profile: "creator", AutoSync: false}
	if err := dataLayer.SaveCloudSettings(ctx, saved); err != nil {
		t.Fatal(err)
	}
	loaded, err := dataLayer.CloudSettings(ctx)
	if err != nil || loaded != saved {
		t.Fatalf("saved cloud settings were not read back: %+v %v", loaded, err)
	}
	status, err := dataLayer.CloudStatus(ctx)
	if err != nil || !status.Enabled || status.Phase == "" {
		t.Fatalf("cloud status does not reflect the saved settings: %+v %v", status, err)
	}
	invalid := saved
	invalid.Bucket = "Bad Bucket"
	if err := dataLayer.SaveCloudSettings(ctx, invalid); err == nil {
		t.Fatal("an invalid S3 bucket was accepted")
	}
	disabled := saved
	disabled.Enabled = false
	if err := dataLayer.SaveCloudSettings(ctx, disabled); err != nil {
		t.Fatal(err)
	}
	status, err = dataLayer.CloudStatus(ctx)
	if err != nil || status.Enabled {
		t.Fatalf("cloud status did not follow the disabled settings: %+v %v", status, err)
	}
}

func TestDesktopAPIImportFileStoresOriginalThumbnailAndProgress(t *testing.T) {
	service, api := testDesktopAPI(t)
	service.minFreeBytes = 0
	ctx := context.Background()

	collection, err := api.CreateCollection(ctx, "Campaign")
	if err != nil {
		t.Fatal(err)
	}
	content := testPNG(t, color.RGBA{R: 220, G: 40, B: 30, A: 255})
	path := writeTestSource(t, "campaign.png", content)
	var downloads int
	var lastDone, lastTotal int64
	result, err := api.ImportFile(ctx, path, collection.ID, "", func(done, total int64) {
		downloads++
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatal(err)
	}
	asset := result.Asset
	if result.Duplicate || asset.ID == "" {
		t.Fatalf("unexpected import result: %+v", result)
	}
	if asset.Title != "campaign" || asset.CurrentVersion.Number != 1 ||
		asset.CurrentVersion.Filename != "campaign.png" || asset.CurrentVersion.Kind != "image" ||
		asset.CurrentVersion.MIMEType != "image/png" || asset.CurrentVersion.Size != int64(len(content)) ||
		asset.CurrentVersion.Width != 64 || asset.CurrentVersion.Height != 64 || !asset.CurrentVersion.HasThumbnail {
		t.Fatalf("imported asset metadata is incomplete: %+v", asset)
	}
	if len(asset.Collections) != 1 || asset.Collections[0].ID != collection.ID {
		t.Fatalf("imported asset is not in its collection: %+v", asset.Collections)
	}
	if downloads == 0 || lastDone != int64(len(content)) || lastTotal != int64(len(content)) {
		t.Fatalf("import progress was not reported: calls=%d done=%d total=%d", downloads, lastDone, lastTotal)
	}

	thumbnail, err := api.Thumbnail(ctx, asset.CurrentVersion)
	if err != nil || len(thumbnail) == 0 {
		t.Fatalf("thumbnail is unavailable: %d bytes %v", len(thumbnail), err)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(thumbnail))
	if err != nil {
		t.Fatalf("thumbnail is not a JPEG: %v", err)
	}
	if decoded.Bounds().Dx() != 64 || decoded.Bounds().Dy() != 64 {
		t.Fatalf("unexpected thumbnail size: %v", decoded.Bounds())
	}

	reader, err := api.OpenOriginal(ctx, asset.CurrentVersion)
	if err != nil {
		t.Fatal(err)
	}
	original, readErr := io.ReadAll(reader)
	_, seekErr := reader.Seek(0, io.SeekStart)
	prefix := make([]byte, 8)
	_, prefixErr := io.ReadFull(reader, prefix)
	closeErr := reader.Close()
	if err := errors.Join(readErr, seekErr, prefixErr, closeErr); err != nil {
		t.Fatalf("original is not readable, seekable and closeable: %v", err)
	}
	if !bytes.Equal(original, content) || !bytes.Equal(prefix, content[:8]) {
		t.Fatal("original bytes changed in the blob store")
	}

	duplicate := importTestAsset(t, api, "renamed copy.png", content, "", "")
	if !duplicate.Duplicate || duplicate.Asset.ID != asset.ID {
		t.Fatalf("same content was not deduplicated: %+v", duplicate)
	}
	versions, err := api.Versions(ctx, asset.ID)
	if err != nil || len(versions) != 1 {
		t.Fatalf("duplicate import added a version: %+v %v", versions, err)
	}

	second := testPNG(t, color.RGBA{R: 20, G: 90, B: 210, A: 255})
	updated := importTestAsset(t, api, "campaign-v2.png", second, "", asset.ID)
	if updated.Asset.ID != asset.ID || updated.Asset.CurrentVersion.Number != 2 {
		t.Fatalf("version import did not replace the current version: %+v", updated.Asset)
	}
	versions, err = api.Versions(ctx, asset.ID)
	if err != nil || len(versions) != 2 {
		t.Fatalf("version history is incomplete: %d versions %v", len(versions), err)
	}
	var firstVersion localstore.Version
	for _, version := range versions {
		if version.Number == 1 {
			firstVersion = version
		}
	}
	current, err := api.MakeCurrent(ctx, asset.ID, firstVersion.ID)
	if err != nil || current.CurrentVersion.ID != firstVersion.ID {
		t.Fatalf("could not make a version current: %+v %v", current, err)
	}
	restoredThumbnail, err := api.Thumbnail(ctx, current.CurrentVersion)
	if err != nil || len(restoredThumbnail) == 0 {
		t.Fatalf("thumbnail of the restored first version is unavailable: %v", err)
	}
}

func TestDesktopAPIImportFileRejectsInvalidSources(t *testing.T) {
	service, api := testDesktopAPI(t)
	service.minFreeBytes = 0
	ctx := context.Background()

	content := []byte("import guard fixture")
	source := writeTestSource(t, "guard.txt", content)
	if _, err := api.ImportFile(ctx, filepath.Join(t.TempDir(), "missing.txt"), "", "", nil); err == nil {
		t.Fatal("a missing file was imported")
	}
	if _, err := api.ImportFile(ctx, writeTestSource(t, "empty.txt", nil), "", "", nil); err == nil {
		t.Fatal("an empty file was imported")
	}
	if _, err := api.ImportFile(ctx, t.TempDir(), "", "", nil); err == nil {
		t.Fatal("a directory was imported")
	}
	if _, err := api.ImportFile(ctx, source, "not-a-uuid", "", nil); err == nil {
		t.Fatal("an invalid collection identifier was accepted")
	}
	if _, err := api.ImportFile(ctx, source, "", "not-a-uuid", nil); err == nil {
		t.Fatal("an invalid asset identifier was accepted")
	}

	service.maxUploadBytes = int64(len(content)) - 1
	if _, err := api.ImportFile(ctx, source, "", "", nil); err == nil {
		t.Fatal("a file over the upload limit was imported")
	}
	service.maxUploadBytes = testDesktopUploadLimit

	service.minFreeBytes = 1 << 62
	if _, err := api.ImportFile(ctx, source, "", "", nil); err == nil {
		t.Fatal("a file was imported while the storage reserve was critical")
	}
	service.minFreeBytes = 0
	imported := importTestAsset(t, api, "guard.txt", content, "", "")
	if imported.Duplicate || imported.Asset.Title != "guard" {
		t.Fatalf("unexpected import result: %+v", imported)
	}
}

func TestDesktopAPIListAssetsFiltersAndPagination(t *testing.T) {
	service, api := testDesktopAPI(t)
	ctx := context.Background()

	collection, err := api.CreateCollection(ctx, "Campaign")
	if err != nil {
		t.Fatal(err)
	}
	alpha := importTestAsset(t, api, "alpha.png", testPNG(t, color.RGBA{R: 220, G: 40, B: 30, A: 255}), collection.ID, "").Asset
	importTestAsset(t, api, "beta.png", testPNG(t, color.RGBA{R: 20, G: 90, B: 210, A: 255}), "", "")
	importTestAsset(t, api, "gamma.png", testPNG(t, color.RGBA{R: 30, G: 160, B: 90, A: 255}), "", "")
	importTestAsset(t, api, "notes-one.txt", []byte("one page of notes"), "", "")
	importTestAsset(t, api, "notes-two.txt", []byte("another page of notes"), "", "")

	if _, err := api.UpdateAsset(ctx, alpha.ID, localstore.Metadata{
		Title: "Summer Poster", Tags: []string{"final", "print"},
		Fields: map[string]string{"camera": "fixture"}, Favorite: true,
	}); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name   string
		filter localstore.Filter
		total  int
	}{
		{name: "all assets", filter: localstore.Filter{}, total: 5},
		{name: "search", filter: localstore.Filter{Query: "summer"}, total: 1},
		{name: "image kind", filter: localstore.Filter{Kind: "image"}, total: 3},
		{name: "document kind", filter: localstore.Filter{Kind: "document"}, total: 2},
		{name: "tag", filter: localstore.Filter{Tag: "final"}, total: 1},
		{name: "custom field", filter: localstore.Filter{Fields: map[string]string{"camera": "fixture"}}, total: 1},
		{name: "favorite", filter: localstore.Filter{Favorite: true}, total: 1},
		{name: "collection", filter: localstore.Filter{Collection: collection.ID}, total: 1},
		{name: "trash empty", filter: localstore.Filter{Trash: true}, total: 0},
	} {
		page, err := api.ListAssets(ctx, test.filter)
		if err != nil || page.Total != test.total || len(page.Items) != test.total {
			t.Fatalf("%s filter returned %d items (total %d): %v", test.name, len(page.Items), page.Total, err)
		}
	}

	if _, _, err := service.store.CreateShare(ctx, alpha.ID, time.Hour); err != nil {
		t.Fatal(err)
	}
	shared, err := api.ListAssets(ctx, localstore.Filter{Shared: true})
	if err != nil || shared.Total != 1 || shared.Items[0].ID != alpha.ID {
		t.Fatalf("shared filter did not find the shared asset: %+v %v", shared, err)
	}

	seen := map[string]bool{}
	for offset := 0; offset < 5; offset += 2 {
		page, err := api.ListAssets(ctx, localstore.Filter{Sort: "name", Limit: 2, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != 5 || page.Limit != 2 || page.Offset != offset {
			t.Fatalf("unexpected page envelope at offset %d: %+v", offset, page)
		}
		for _, asset := range page.Items {
			if seen[asset.ID] {
				t.Fatalf("asset %s appeared on two pages", asset.ID)
			}
			seen[asset.ID] = true
		}
	}
	if len(seen) != 5 {
		t.Fatalf("pagination returned %d of 5 assets", len(seen))
	}
	if nameSorted, err := api.ListAssets(ctx, localstore.Filter{Sort: "name", Limit: 1}); err != nil ||
		len(nameSorted.Items) != 1 || nameSorted.Items[0].Title != "beta" {
		t.Fatalf("name sort is not deterministic: %+v %v", nameSorted, err)
	}

	if err := api.TrashAsset(ctx, alpha.ID); err != nil {
		t.Fatal(err)
	}
	afterTrash, err := api.ListAssets(ctx, localstore.Filter{})
	if err != nil || afterTrash.Total != 4 {
		t.Fatalf("trashed asset is still listed: %+v %v", afterTrash, err)
	}
	trashPage, err := api.ListAssets(ctx, localstore.Filter{Trash: true})
	if err != nil || trashPage.Total != 1 || trashPage.Items[0].ID != alpha.ID {
		t.Fatalf("trash filter did not find the trashed asset: %+v %v", trashPage, err)
	}
	revoked, err := api.ListAssets(ctx, localstore.Filter{Shared: true})
	if err != nil || revoked.Total != 0 {
		t.Fatalf("trashing did not revoke the share: %+v %v", revoked, err)
	}
	if _, err := api.RestoreAsset(ctx, alpha.ID); err != nil {
		t.Fatal(err)
	}
	if restored, err := api.ListAssets(ctx, localstore.Filter{}); err != nil || restored.Total != 5 {
		t.Fatalf("restored asset is not listed again: %+v %v", restored, err)
	}
}

func TestDesktopAPIUpdateValidatesMetadataAndTrashRestore(t *testing.T) {
	_, api := testDesktopAPI(t)
	ctx := context.Background()

	asset := importTestAsset(t, api, "notes.txt", []byte("Q4 launch notes"), "", "").Asset
	if asset.Title != "notes" {
		t.Fatalf("unexpected initial title: %q", asset.Title)
	}
	for _, test := range []struct {
		name     string
		metadata localstore.Metadata
	}{
		{name: "empty title", metadata: localstore.Metadata{}},
		{name: "long title", metadata: localstore.Metadata{Title: strings.Repeat("a", 241)}},
		{name: "long description", metadata: localstore.Metadata{Title: "Title", Description: strings.Repeat("d", 10001)}},
		{name: "too many tags", metadata: localstore.Metadata{Title: "Title", Tags: strings.Split(strings.Repeat("tag,", 31), ",")[:31]}},
		{name: "long field key", metadata: localstore.Metadata{Title: "Title", Fields: map[string]string{strings.Repeat("k", 65): "value"}}},
		{name: "long field value", metadata: localstore.Metadata{Title: "Title", Fields: map[string]string{"key": strings.Repeat("v", 1001)}}},
		{name: "too many fields", metadata: localstore.Metadata{Title: "Title", Fields: func() map[string]string {
			fields := map[string]string{}
			for index := 0; index < 31; index++ {
				fields[string(rune('a'+index))] = "value"
			}
			return fields
		}()}},
	} {
		if _, err := api.UpdateAsset(ctx, asset.ID, test.metadata); err == nil {
			t.Fatalf("invalid metadata was accepted: %s", test.name)
		}
	}
	unchanged, err := api.GetAsset(ctx, asset.ID)
	if err != nil || unchanged.Title != "notes" || len(unchanged.Tags) != 0 || len(unchanged.Fields) != 0 {
		t.Fatalf("a rejected update changed the asset: %+v %v", unchanged, err)
	}

	updated, err := api.UpdateAsset(ctx, asset.ID, localstore.Metadata{
		Title: "Q4 Launch Notes", Description: "Approved copy",
		Tags: []string{"final", "print"}, Fields: map[string]string{"camera": "fixture"}, Favorite: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "Q4 Launch Notes" || updated.Description != "Approved copy" ||
		len(updated.Tags) != 2 || updated.Fields["camera"] != "fixture" || !updated.Favorite {
		t.Fatalf("metadata update was not applied: %+v", updated)
	}
	library, err := api.Library(ctx)
	if err != nil || library.FavoriteCount != 1 {
		t.Fatalf("favorite count did not follow the update: %+v %v", library, err)
	}
	if _, err := api.UpdateAsset(ctx, "8b7f0f3e-1a2b-4c5d-8e9f-001122334455", localstore.Metadata{Title: "Missing"}); !errors.Is(err, localstore.ErrNotFound) {
		t.Fatalf("updating a missing asset returned %v", err)
	}

	if err := api.TrashAsset(ctx, asset.ID); err != nil {
		t.Fatal(err)
	}
	trashed, err := api.GetAsset(ctx, asset.ID)
	if err != nil || trashed.DeletedAt == nil {
		t.Fatalf("trashed asset is not marked as deleted: %+v %v", trashed, err)
	}
	if _, err := api.UpdateAsset(ctx, asset.ID, localstore.Metadata{Title: "Trashed"}); !errors.Is(err, localstore.ErrNotFound) {
		t.Fatalf("a trashed asset could be edited: %v", err)
	}
	library, err = api.Library(ctx)
	if err != nil || library.AssetCount != 0 || library.TrashCount != 1 {
		t.Fatalf("library counts do not reflect the trash: %+v %v", library, err)
	}
	restored, err := api.RestoreAsset(ctx, asset.ID)
	if err != nil || restored.DeletedAt != nil {
		t.Fatalf("asset was not restored: %+v %v", restored, err)
	}
	library, err = api.Library(ctx)
	if err != nil || library.AssetCount != 1 || library.TrashCount != 0 {
		t.Fatalf("library counts do not reflect the restore: %+v %v", library, err)
	}
	if err := api.TrashAsset(ctx, "8b7f0f3e-1a2b-4c5d-8e9f-001122334455"); !errors.Is(err, localstore.ErrNotFound) {
		t.Fatalf("trashing a missing asset returned %v", err)
	}
	if _, err := api.RestoreAsset(ctx, "8b7f0f3e-1a2b-4c5d-8e9f-001122334455"); !errors.Is(err, localstore.ErrNotFound) {
		t.Fatalf("restoring a missing asset returned %v", err)
	}
}

func TestDesktopAPICollectionsAndRelations(t *testing.T) {
	_, api := testDesktopAPI(t)
	ctx := context.Background()

	source := importTestAsset(t, api, "source.png", testPNG(t, color.RGBA{R: 120, G: 40, B: 30, A: 255}), "", "").Asset
	target := importTestAsset(t, api, "target.txt", []byte("related notes"), "", "").Asset
	first, err := api.CreateCollection(ctx, "First")
	if err != nil {
		t.Fatal(err)
	}
	second, err := api.CreateCollection(ctx, "Second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.CreateCollection(ctx, "  "); err == nil {
		t.Fatal("an empty collection name was accepted")
	}

	joined, err := api.SetCollections(ctx, source.ID, []string{first.ID, second.ID})
	if err != nil || len(joined.Collections) != 2 {
		t.Fatalf("asset was not added to both collections: %+v %v", joined, err)
	}
	tooMany := make([]string, 31)
	for index := range tooMany {
		tooMany[index] = first.ID
	}
	if _, err := api.SetCollections(ctx, source.ID, tooMany); err == nil {
		t.Fatal("an asset was added to more than 30 collections")
	}
	if err := api.DeleteCollection(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	remaining, err := api.GetAsset(ctx, source.ID)
	if err != nil || len(remaining.Collections) != 1 || remaining.Collections[0].ID != first.ID {
		t.Fatalf("deleted collection is still attached: %+v %v", remaining, err)
	}
	if err := api.DeleteCollection(ctx, second.ID); !errors.Is(err, localstore.ErrNotFound) {
		t.Fatalf("deleting a missing collection returned %v", err)
	}

	relation, err := api.CreateRelation(ctx, source.ID, target.ID, "derived_from")
	if err != nil {
		t.Fatal(err)
	}
	if relation.SourceID != source.ID || relation.TargetID != target.ID || relation.Kind != "derived_from" {
		t.Fatalf("unexpected relation: %+v", relation)
	}
	relations, err := api.Relations(ctx, source.ID)
	if err != nil || len(relations) != 1 || relations[0].ID != relation.ID {
		t.Fatalf("relation is not listed for its source: %+v %v", relations, err)
	}
	if reverse, err := api.Relations(ctx, target.ID); err != nil || len(reverse) != 1 {
		t.Fatalf("relation is not listed for its target: %+v %v", reverse, err)
	}
	if _, err := api.CreateRelation(ctx, source.ID, source.ID, "derived_from"); err == nil {
		t.Fatal("a self relation was accepted")
	}
	if _, err := api.CreateRelation(ctx, source.ID, target.ID, "unknown"); err == nil {
		t.Fatal("an unknown relation kind was accepted")
	}
	if _, err := api.CreateRelation(ctx, target.ID, source.ID, "derived_from"); !errors.Is(err, localstore.ErrRelationCycle) {
		t.Fatalf("a relation cycle returned %v", err)
	}
	if err := api.RemoveRelation(ctx, source.ID, relation.ID); err != nil {
		t.Fatal(err)
	}
	if relations, err := api.Relations(ctx, source.ID); err != nil || len(relations) != 0 {
		t.Fatalf("removed relation is still listed: %+v %v", relations, err)
	}
	if err := api.RemoveRelation(ctx, source.ID, relation.ID); !errors.Is(err, localstore.ErrNotFound) {
		t.Fatalf("removing a missing relation returned %v", err)
	}
}

func TestDesktopAPIExportMetadata(t *testing.T) {
	_, api := testDesktopAPI(t)
	ctx := context.Background()

	asset := importTestAsset(t, api, "export.txt", []byte("export fixture"), "", "").Asset
	var exported bytes.Buffer
	if err := api.ExportMetadata(ctx, &exported); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(exported.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("metadata export has %d lines, want 2", len(lines))
	}
	var header struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &header); err != nil || header.Format != "axiomdam.metadata.v1" {
		t.Fatalf("metadata export header is invalid: %q %v", lines[0], err)
	}
	var record struct {
		Asset localstore.Asset `json:"asset"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &record); err != nil || record.Asset.ID != asset.ID {
		t.Fatalf("metadata export does not contain the asset: %q %v", lines[1], err)
	}
}

func TestDesktopAPIStorageLocationAndMigration(t *testing.T) {
	// root is created before the service so that the migrated directories are
	// still on disk when the service's cleanup closes the moved catalog.
	root := t.TempDir()
	service, api := testDesktopAPI(t)
	ctx := context.Background()

	managed, err := api.StorageLocation(ctx)
	if err != nil || !managed.EnvironmentManaged || managed.Directory != service.dataDir {
		t.Fatalf("environment-controlled location is wrong: %+v %v", managed, err)
	}
	if _, err := api.MigrateStorage(ctx, filepath.Join(root, "refused")); err == nil ||
		!strings.Contains(err.Error(), "AXIOMDAM_DESKTOP_DATA_DIR") {
		t.Fatalf("the environment-controlled directory was moved: %v", err)
	}

	service.storageEnv = false
	service.storagePref = filepath.Join(root, "preferences", "storage-location.json")
	content := []byte("local library migration fixture")
	asset := importTestAsset(t, api, "migration.txt", content, "", "").Asset
	source := service.dataDir
	destination := filepath.Join(root, "migrated library")
	expected, err := canonicalStoragePath(destination)
	if err != nil {
		t.Fatal(err)
	}
	location, err := api.MigrateStorage(ctx, destination)
	if err != nil {
		t.Fatal(err)
	}
	if service.dataDir != expected || location.Directory != expected || location.PreviousDirectory != source ||
		location.EnvironmentManaged {
		t.Fatalf("storage migration did not switch the library: service=%q location=%+v", service.dataDir, location)
	}
	if _, err := os.Stat(filepath.Join(source, "catalog.sqlite")); err != nil {
		t.Fatalf("source catalog was not retained as a recovery copy: %v", err)
	}
	preferenceInfo, err := os.Stat(service.storagePref)
	if err != nil || (runtime.GOOS != "windows" && preferenceInfo.Mode().Perm() != 0600) {
		t.Fatalf("storage preference is not private: %v %v", preferenceInfo, err)
	}
	preferred, managedByEnvironment, err := resolveStorageDirectory("", service.storagePref, service.defaultDataDir)
	if err != nil || managedByEnvironment || preferred != expected {
		t.Fatalf("saved path will not be used after restart: %q %v %v", preferred, managedByEnvironment, err)
	}
	migrated, err := api.GetAsset(ctx, asset.ID)
	if err != nil || migrated.CurrentVersion.BlobRef != asset.CurrentVersion.BlobRef {
		t.Fatalf("migrated catalog lost the asset: %+v %v", migrated, err)
	}
	reader, err := api.OpenOriginal(ctx, migrated.CurrentVersion)
	if err != nil {
		t.Fatal(err)
	}
	migratedContent, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if err := errors.Join(readErr, closeErr); err != nil || !bytes.Equal(migratedContent, content) {
		t.Fatalf("migrated original is unavailable: %q %v", migratedContent, err)
	}
	if relocated, err := api.ListAssets(ctx, localstore.Filter{}); err != nil || relocated.Total != 1 {
		t.Fatalf("migrated catalog does not list the asset: %+v %v", relocated, err)
	}

	secondDestination := filepath.Join(root, "migrated again")
	expectedSecond, err := canonicalStoragePath(secondDestination)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.MigrateStorage(ctx, secondDestination); err != nil || service.dataDir != expectedSecond {
		t.Fatalf("second migration failed: %v (current %q)", err, service.dataDir)
	}
	preferred, managedByEnvironment, err = resolveStorageDirectory("", service.storagePref, service.defaultDataDir)
	if err != nil || managedByEnvironment || preferred != expectedSecond {
		t.Fatalf("repeated migration did not replace the saved path: %q %v %v", preferred, managedByEnvironment, err)
	}
}

func TestDesktopStorageMigrationRejectsUnsafeTargets(t *testing.T) {
	root := t.TempDir()
	service, api := testDesktopAPI(t)
	ctx := context.Background()
	service.storageEnv = false
	service.storagePref = filepath.Join(root, "storage-location.json")
	source := service.dataDir

	nonEmpty := filepath.Join(root, "not empty")
	if err := os.Mkdir(nonEmpty, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(nonEmpty, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("do not overwrite"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := api.MigrateStorage(ctx, nonEmpty); err == nil || service.dataDir != source {
		t.Fatalf("non-empty destination was accepted: %v (current %q)", err, service.dataDir)
	}
	if content, err := os.ReadFile(sentinel); err != nil || string(content) != "do not overwrite" {
		t.Fatalf("existing destination content changed: %q %v", content, err)
	}
	if _, err := os.Stat(service.storagePref); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed migration persisted a new path: %v", err)
	}
	if _, err := api.MigrateStorage(ctx, filepath.Join(service.dataDir, "inside")); err == nil {
		t.Fatal("migration into the current library was accepted")
	}
	if _, err := api.MigrateStorage(ctx, filepath.Join(filepath.Dir(service.storagePref), "library")); err == nil {
		t.Fatal("migration into the settings directory was accepted")
	}
	unchanged, err := api.StorageLocation(ctx)
	if err != nil || unchanged.Directory != source {
		t.Fatalf("a rejected migration changed the storage location: %+v %v", unchanged, err)
	}
	noop, err := api.MigrateStorage(ctx, service.dataDir)
	if err != nil || noop.Directory != source || noop.PreviousDirectory != "" {
		t.Fatalf("migrating to the current directory is not a no-op: %+v %v", noop, err)
	}
}

func TestDesktopServiceCapacityAndFilenameSafety(t *testing.T) {
	service := testDesktopService(t)
	service.capacitySource = nil

	capacity, err := service.capacity()
	if err != nil || capacity.State == "" {
		t.Fatalf("storage capacity could not be classified: %+v %v", capacity, err)
	}
	service.minFreeBytes = 1 << 62
	if critical, err := service.capacity(); err != nil || critical.State != "critical" {
		t.Fatalf("low free space was not classified as critical: %+v %v", critical, err)
	}
	service.minFreeBytes = 0

	for _, test := range []struct {
		filename string
		want     string
		wantErr  bool
	}{
		{filename: "photo.png", want: "photo.png"},
		{filename: "library/2026/photo.png", want: "photo.png"},
		{filename: `C:\Users\creator\photo.png`, want: "photo.png"},
		{filename: "  padded name.png  ", want: "padded name.png"},
		{filename: "", wantErr: true},
		{filename: ".", wantErr: true},
		{filename: "new\nline.png", wantErr: true},
		{filename: "nul\x00name.png", wantErr: true},
		{filename: "\xff\xfe.png", wantErr: true},
		{filename: strings.Repeat("a", 241), wantErr: true},
	} {
		got, err := safeUploadFilename(test.filename)
		if test.wantErr {
			if err == nil {
				t.Fatalf("unsafe filename %q was accepted as %q", test.filename, got)
			}
			continue
		}
		if err != nil || got != test.want {
			t.Fatalf("safeUploadFilename(%q) = %q, %v; want %q", test.filename, got, err, test.want)
		}
	}
	if !desktopUUIDPattern.MatchString("8b7f0f3e-1a2b-4c5d-8e9f-001122334455") || desktopUUIDPattern.MatchString("not-a-uuid") {
		t.Fatal("the desktop UUID pattern does not validate identifiers")
	}
}

func TestDesktopStorageEnvironmentOverrideAndFileBrowserCommands(t *testing.T) {
	service := testDesktopService(t)
	location := service.storageLocation("")
	if !location.EnvironmentManaged || location.Directory == "" || location.DefaultDirectory == "" ||
		location.Directory != service.dataDir {
		t.Fatalf("environment-controlled path was not reported: %+v", location)
	}
	if _, err := service.migrateStorageDirectory(t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "AXIOMDAM_DESKTOP_DATA_DIR") {
		t.Fatalf("environment-controlled directory was changed: %v", err)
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
