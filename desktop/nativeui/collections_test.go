package nativeui

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

// libraryAwareFake keeps the library summary in step with the collection
// writes, as the real adapter does, so the view can show a collection it just
// created or stop showing one it deleted.
type libraryAwareFake struct {
	*fakeAPI
}

// CreateCollection adds the collection to the library summary too.
func (api *libraryAwareFake) CreateCollection(ctx context.Context, name string) (localstore.Collection, error) {
	collection, err := api.fakeAPI.CreateCollection(ctx, name)
	if err != nil {
		return collection, err
	}
	api.mu.Lock()
	api.library.Collections = append(api.library.Collections, collection)
	api.mu.Unlock()
	return collection, nil
}

// DeleteCollection removes the collection from the library summary too.
func (api *libraryAwareFake) DeleteCollection(ctx context.Context, id string) error {
	if err := api.fakeAPI.DeleteCollection(ctx, id); err != nil {
		return err
	}
	api.mu.Lock()
	collections := api.library.Collections[:0]
	for _, collection := range api.library.Collections {
		if collection.ID != id {
			collections = append(collections, collection)
		}
	}
	api.library.Collections = collections
	api.mu.Unlock()
	return nil
}

// collectionTestApp mounts the view on api, which must be an in-memory data
// layer.
func collectionTestApp(t *testing.T, api API) (*App, *ui.Tester) {
	t.Helper()
	app := NewApp(api)
	app.syncLoads = true
	if fake, ok := api.(*fakeAPI); ok {
		preloadThumbnails(app, fake)
	} else if aware, ok := api.(*libraryAwareFake); ok {
		preloadThumbnails(app, aware.fakeAPI)
	}
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)
	return app, tt
}

// TestCollectionCreate creates a collection through the sheet and checks the
// navigation, the library summary and the toast.
func TestCollectionCreate(t *testing.T) {
	fake := &libraryAwareFake{fakeAPI: newFakeAPI()}
	app, tt := collectionTestApp(t, fake)
	app.collectionOpen.Set(true)
	tt.Frame()

	if !tt.HasText("New collection") || !tt.HasText("Collection name") {
		t.Fatalf("the new collection sheet does not show; texts: %q", tt.Texts())
	}
	if err := tt.Focus("Collection name"); err != nil {
		t.Fatalf("focus the name field: %v", err)
	}
	tt.Type("Spring campaign")
	tt.Frame()
	if err := tt.Click("Create collection"); err != nil {
		t.Fatalf("create the collection: %v", err)
	}
	tt.Frame()

	if app.collectionOpen.Peek() {
		t.Fatal("the new collection sheet stays open")
	}
	var created localstore.Collection
	for _, collection := range fake.collections {
		if collection.Name == "Spring campaign" {
			created = collection
		}
	}
	if created.ID == "" {
		t.Fatalf("the collection was not created: %+v", fake.collections)
	}
	found := false
	for _, collection := range app.library.Peek().Collections {
		if collection.ID == created.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("the library summary does not list the collection: %+v", app.library.Peek().Collections)
	}
	if app.collection.Peek() != created.ID {
		t.Fatalf("collection filter %q, want %q", app.collection.Peek(), created.ID)
	}
	if title := app.pageTitle(); title != "Spring campaign" {
		t.Fatalf("page title %q, want Spring campaign", title)
	}
	if !tt.HasText("Collection created") {
		t.Fatalf("no creation toast; texts: %q", tt.Texts())
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestCollectionCreateRequiresName checks that the Create button stays off
// while the name is empty.
func TestCollectionCreateRequiresName(t *testing.T) {
	fake := newFakeAPI()
	app, tt := collectionTestApp(t, fake)
	app.collectionOpen.Set(true)
	tt.Frame()

	// Clicking a disabled button sends nothing: no collection is made.
	_ = tt.Click("Create collection")
	tt.Frame()
	if app.collectionOpen.Peek() != true {
		t.Fatal("the empty name created a collection and closed the sheet")
	}
	if len(fake.collections) != 2 {
		t.Fatalf("the data layer holds %d collections, want 2", len(fake.collections))
	}
}

// TestCollectionNewFromSidebar opens the sheet from the sidebar's New
// collection item when the library has no collections.
func TestCollectionNewFromSidebar(t *testing.T) {
	fake := newFakeAPI()
	fake.library.Collections = nil
	fake.collections = nil
	app, tt := collectionTestApp(t, fake)

	if !tt.HasText("New collection") {
		t.Fatalf("the sidebar does not offer a new collection; texts: %q", tt.Texts())
	}
	if err := tt.Click("New collection"); err != nil {
		t.Fatalf("open the new collection sheet: %v", err)
	}
	tt.Frame()
	if !app.collectionOpen.Peek() {
		t.Fatal("the new collection sheet did not open")
	}
}

// TestCollectionNewFromSelectionBar offers the new collection sheet in the
// selection toolbar when the library has none.
func TestCollectionNewFromSelectionBar(t *testing.T) {
	fake := newFakeAPI()
	fake.library.Collections = nil
	fake.collections = nil
	app, tt := collectionTestApp(t, fake)
	app.chosen.Add("asset-dawn")
	tt.Frame()

	if !tt.HasText("1 asset selected") {
		t.Fatalf("no selection toolbar; texts: %q", tt.Texts())
	}
	if err := tt.Click("New collection…"); err != nil {
		t.Fatalf("open the new collection sheet: %v", err)
	}
	tt.Frame()
	if !app.collectionOpen.Peek() {
		t.Fatal("the new collection sheet did not open")
	}
}

// TestCollectionDelete deletes the collection the list shows.
func TestCollectionDelete(t *testing.T) {
	fake := &libraryAwareFake{fakeAPI: newFakeAPI()}
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake.fakeAPI)
	// The heading shows the collection's action only when the page opens on
	// the collection, so filter before the first frame.
	app.showCollection("col-campaign")
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if err := tt.Click("Delete collection"); err != nil {
		t.Fatalf("ask to delete the collection: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Delete collection?") {
		t.Fatalf("no delete confirmation; texts: %q", tt.Texts())
	}
	if err := tt.Click("Delete collection"); err != nil {
		t.Fatalf("confirm the deletion: %v", err)
	}
	tt.Frame()

	for _, collection := range fake.collections {
		if collection.ID == "col-campaign" {
			t.Fatal("the collection is still in the data layer")
		}
	}
	for _, collection := range app.library.Peek().Collections {
		if collection.ID == "col-campaign" {
			t.Fatal("the collection is still in the library summary")
		}
	}
	if app.collection.Peek() != "" {
		t.Fatalf("collection filter %q after the deletion, want none", app.collection.Peek())
	}
	if app.section.Peek() != "all" {
		t.Fatalf("section %q after the deletion, want all", app.section.Peek())
	}
	if app.page.Peek().Total != 6 {
		t.Fatalf("page total %d after the deletion, want 6", app.page.Peek().Total)
	}
	if !tt.HasText("Collection deleted") {
		t.Fatalf("no deletion toast; texts: %q", tt.Texts())
	}
}

// TestCollectionBulkTrash trashes the chosen assets through the selection
// toolbar and its confirmation.
func TestCollectionBulkTrash(t *testing.T) {
	fake := newFakeAPI()
	app, tt := collectionTestApp(t, fake)
	app.chosen.Add("asset-dawn")
	app.chosen.Add("asset-brief")
	tt.Frame()

	if !tt.HasText("2 assets selected") {
		t.Fatalf("no selection toolbar with the count; texts: %q", tt.Texts())
	}
	if err := tt.Click("Move to trash"); err != nil {
		t.Fatalf("ask to trash the assets: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Move selected assets to trash?") {
		t.Fatalf("no trash confirmation; texts: %q", tt.Texts())
	}
	if err := tt.Click("Move to trash"); err != nil {
		t.Fatalf("confirm the trash: %v", err)
	}
	tt.Frame()

	for _, id := range []string{"asset-dawn", "asset-brief"} {
		asset, err := fake.GetAsset(context.Background(), id)
		if err != nil {
			t.Fatalf("read %s: %v", id, err)
		}
		if asset.DeletedAt == nil {
			t.Fatalf("%s is not in the trash", id)
		}
	}
	if app.page.Peek().Total != 4 {
		t.Fatalf("page total %d after the trash, want 4", app.page.Peek().Total)
	}
	if count := app.chosen.Len(); count != 0 {
		t.Fatalf("%d assets stay chosen after the trash", count)
	}
	if !tt.HasText("2 assets moved to trash") {
		t.Fatalf("no trash toast; texts: %q", tt.Texts())
	}
}

// TestBulkTrashKeepsFailures checks that the assets that could not be trashed
// stay chosen and that the failure is reported.
func TestBulkTrashKeepsFailures(t *testing.T) {
	fake := newFakeAPI()
	app, tt := collectionTestApp(t, fake)
	app.chosen.Add("asset-dawn")
	app.chosen.Add("asset-missing")
	tt.Frame()

	if err := tt.Click("Move to trash"); err != nil {
		t.Fatalf("ask to trash the assets: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Move to trash"); err != nil {
		t.Fatalf("confirm the trash: %v", err)
	}
	tt.Frame()

	asset, err := fake.GetAsset(context.Background(), "asset-dawn")
	if err != nil {
		t.Fatalf("read the trashed asset: %v", err)
	}
	if asset.DeletedAt == nil {
		t.Fatal("the asset that could be trashed is not in the trash")
	}
	keys := app.chosen.Keys()
	if len(keys) != 1 || keys[0] != "asset-missing" {
		t.Fatalf("chosen %v after the failure, want [asset-missing]", keys)
	}
	if !tt.HasText("could not be moved") {
		t.Fatalf("the failure is not reported; texts: %q", tt.Texts())
	}
}

// TestCollectionAddToCollection adds the chosen assets to a collection chosen
// by name, checked against the collection's ID.
func TestCollectionAddToCollection(t *testing.T) {
	fake := newFakeAPI()
	app, tt := collectionTestApp(t, fake)
	app.chosen.Add("asset-teaser")
	tt.Frame()

	if err := tt.Click("Add to collection…"); err != nil {
		t.Fatalf("open the add to collection sheet: %v", err)
	}
	tt.Frame()
	if !app.addToCollectionOpen.Peek() {
		t.Fatal("the add to collection sheet did not open")
	}
	// Choose the second collection by name: Brand maps to col-brand.
	if err := tt.Click("Collection"); err != nil {
		t.Fatalf("open the collection select: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Brand"); err != nil {
		t.Fatalf("choose Brand: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Add assets"); err != nil {
		t.Fatalf("add the assets: %v", err)
	}
	tt.Frame()

	asset, err := fake.GetAsset(context.Background(), "asset-teaser")
	if err != nil {
		t.Fatalf("read the asset: %v", err)
	}
	if len(asset.Collections) != 1 || asset.Collections[0].ID != "col-brand" {
		t.Fatalf("collections %+v, want col-brand", asset.Collections)
	}
	if app.addToCollectionOpen.Peek() {
		t.Fatal("the add to collection sheet stays open")
	}
	if count := app.chosen.Len(); count != 0 {
		t.Fatalf("%d assets stay chosen after the add", count)
	}
	if !tt.HasText("1 asset added to collection") {
		t.Fatalf("no add toast; texts: %q", tt.Texts())
	}

	// The sheet opens on the first collection, which is still mapped by name.
	app.chosen.Add("asset-loop")
	tt.Frame()
	if err := tt.Click("Add to collection…"); err != nil {
		t.Fatalf("open the add to collection sheet again: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Add assets"); err != nil {
		t.Fatalf("add the assets to the default collection: %v", err)
	}
	tt.Frame()
	asset, err = fake.GetAsset(context.Background(), "asset-loop")
	if err != nil {
		t.Fatalf("read the asset: %v", err)
	}
	if len(asset.Collections) != 1 || asset.Collections[0].ID != "col-campaign" {
		t.Fatalf("collections %+v, want col-campaign", asset.Collections)
	}
}

// TestBulkRestoreFromTrash restores the chosen assets from the trash through
// the selection toolbar.
func TestBulkRestoreFromTrash(t *testing.T) {
	fake := newFakeAPI()
	for _, id := range []string{"asset-dawn", "asset-brief"} {
		if err := fake.TrashAsset(context.Background(), id); err != nil {
			t.Fatalf("trash %s: %v", id, err)
		}
	}
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	app.showSection("trash")
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)
	app.chosen.Add("asset-dawn")
	app.chosen.Add("asset-brief")
	tt.Frame()

	if !tt.HasText("2 assets selected") || !tt.HasText("Restore") {
		t.Fatalf("the trash selection toolbar does not offer Restore; texts: %q", tt.Texts())
	}
	if err := tt.Click("Restore"); err != nil {
		t.Fatalf("ask to restore the assets: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Restore selected assets?") {
		t.Fatalf("no restore confirmation; texts: %q", tt.Texts())
	}
	if err := tt.Click("Restore"); err != nil {
		t.Fatalf("confirm the restore: %v", err)
	}
	tt.Frame()

	for _, id := range []string{"asset-dawn", "asset-brief"} {
		asset, err := fake.GetAsset(context.Background(), id)
		if err != nil {
			t.Fatalf("read %s: %v", id, err)
		}
		if asset.DeletedAt != nil {
			t.Fatalf("%s is still in the trash", id)
		}
	}
	if app.page.Peek().Total != 0 {
		t.Fatalf("the trash holds %d assets after the restore, want 0", app.page.Peek().Total)
	}
	if app.chosen.Len() != 0 {
		t.Fatalf("%d assets stay chosen after the restore", app.chosen.Len())
	}
	if !tt.HasText("2 assets restored") {
		t.Fatalf("no restore toast; texts: %q", tt.Texts())
	}
}

// TestCollectionAddToCollectionPartialFailure checks that the assets that
// could not be added stay chosen and that the failure is reported.
func TestCollectionAddToCollectionPartialFailure(t *testing.T) {
	fake := newFakeAPI()
	app, tt := collectionTestApp(t, fake)
	app.chosen.Add("asset-teaser")
	app.chosen.Add("asset-missing")
	tt.Frame()

	if err := tt.Click("Add to collection…"); err != nil {
		t.Fatalf("open the add to collection sheet: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Add assets"); err != nil {
		t.Fatalf("add the assets: %v", err)
	}
	tt.Frame()

	asset, err := fake.GetAsset(context.Background(), "asset-teaser")
	if err != nil {
		t.Fatalf("read the asset: %v", err)
	}
	if len(asset.Collections) != 1 || asset.Collections[0].ID != "col-campaign" {
		t.Fatalf("collections %+v, want col-campaign", asset.Collections)
	}
	keys := app.chosen.Keys()
	if len(keys) != 1 || keys[0] != "asset-missing" {
		t.Fatalf("chosen %v after the failure, want [asset-missing]", keys)
	}
	if !tt.HasText("could not be added") {
		t.Fatalf("the failure is not reported; texts: %q", tt.Texts())
	}
	if app.addToCollectionOpen.Peek() != true {
		t.Fatal("the add to collection sheet closed on failure")
	}
}
