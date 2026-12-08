package nativeui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

// newInspectorTest opens assetID in a workbench over the fake library, as the
// window would after choosing the asset, and mounts it in a tester. setup, when
// given, fills the fake data layer before the window opens.
func newInspectorTest(t *testing.T, assetID string, setup func(*fakeAPI)) (*fakeAPI, *App, *ui.Tester) {
	t.Helper()
	fake := newFakeAPI()
	if setup != nil {
		setup(fake)
	}
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	if assetID != "" {
		app.openAsset(assetID)
	}
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)
	return fake, app, tt
}

// inspect checks the panel for a text, with the texts found when it is missing.
func inspect(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	tt.Frame()
	if !tt.HasText(text) {
		t.Fatalf("the inspector does not show %q; texts: %q", text, tt.Texts())
	}
}

// TestInspectorDetails checks the Details tab of an open asset and saves an
// edited title through the fake data layer.
func TestInspectorDetails(t *testing.T) {
	fake, app, tt := newInspectorTest(t, "asset-dawn", nil)

	for _, text := range []string{
		"Asset details", "Details", "Versions", "Relations", "Mountain dawn",
		"File information", "mountain-dawn.jpg", "sha256-asset-daw", "Save changes",
	} {
		inspect(t, tt, text)
	}
	if app.detail.Peek() == nil || app.detail.Peek().Title != "Mountain dawn" {
		t.Fatalf("inspector asset %+v, want Mountain dawn", app.detail.Peek())
	}
	// The save action is disabled until the form holds something new.
	if save, ok := tt.AccessByRole(ui.RoleButton, "Save changes"); !ok || !save.Disabled {
		t.Fatalf("save action found=%v disabled=%v, want a disabled one", ok, save.Disabled)
	}

	if err := tt.Click("Title"); err != nil {
		t.Fatalf("focus the title field: %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Dawn over the ridge")
	tt.Frame()
	if save, ok := tt.AccessByRole(ui.RoleButton, "Save changes"); !ok || save.Disabled {
		t.Fatalf("save action found=%v disabled=%v after editing, want an enabled one", ok, save.Disabled)
	}
	if err := tt.Click("Save changes"); err != nil {
		t.Fatalf("save the asset: %v", err)
	}
	tt.Frame()

	asset, err := fake.GetAsset(t.Context(), "asset-dawn")
	if err != nil {
		t.Fatal(err)
	}
	if asset.Title != "Dawn over the ridge" {
		t.Fatalf("saved title %q, want %q", asset.Title, "Dawn over the ridge")
	}
	if app.detail.Peek() == nil || app.detail.Peek().Title != "Dawn over the ridge" {
		t.Fatalf("inspector asset %+v after the save", app.detail.Peek())
	}
	if !tt.HasText("Changes saved") {
		t.Errorf("no save confirmation; texts: %q", tt.Texts())
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
	if effects := tt.StaticEffects(); len(effects) > 0 {
		t.Errorf("watches that never run again: %v", effects)
	}
}

// TestInspectorTabs switches between the three tabs, makes an older version
// current and removes a relationship.
func TestInspectorTabs(t *testing.T) {
	fake, app, tt := newInspectorTest(t, "asset-dawn", nil)

	if err := tt.Click("Versions"); err != nil {
		t.Fatalf("open the versions tab: %v", err)
	}
	for _, text := range []string{"v2", "Current", "mountain-dawn.jpg", "original-mountain-dawn.jpg", "Make current", "Save as…", "New version…"} {
		inspect(t, tt, text)
	}
	if err := tt.Click("Make current"); err != nil {
		t.Fatalf("make the first version current: %v", err)
	}
	tt.Frame()
	asset, err := fake.GetAsset(t.Context(), "asset-dawn")
	if err != nil {
		t.Fatal(err)
	}
	if asset.CurrentVersion.Number != 1 {
		t.Fatalf("current version number %d after making one current, want 1", asset.CurrentVersion.Number)
	}
	if app.detail.Peek() == nil || app.detail.Peek().CurrentVersion.Number != 1 {
		t.Fatalf("inspector version %+v after making one current", app.detail.Peek())
	}
	// The tab is kept, and the markers moved to the new current version.
	inspect(t, tt, "Current")

	if err := tt.Click("Relations"); err != nil {
		t.Fatalf("open the relations tab: %v", err)
	}
	for _, text := range []string{"No relationships yet", "Add relationship"} {
		inspect(t, tt, text)
	}
	if err := tt.Click("Details"); err != nil {
		t.Fatalf("return to the details tab: %v", err)
	}
	inspect(t, tt, "File information")
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestInspectorRelatedAssetOpens opens the other asset of a relationship from
// the Relations tab.
func TestInspectorRelatedAssetOpens(t *testing.T) {
	fake, app, tt := newInspectorTest(t, "asset-dawn", func(fake *fakeAPI) {
		fake.relations = []localstore.Relation{{
			ID: "rel-test", SourceID: "asset-dawn", TargetID: "asset-brief", Kind: "used_in",
			SourceTitle: "Mountain dawn", TargetTitle: "Campaign brief",
		}}
	})
	if len(fake.relations) != 1 {
		t.Fatalf("fake relations %d, want 1", len(fake.relations))
	}

	if err := tt.Click("Relations"); err != nil {
		t.Fatalf("open the relations tab: %v", err)
	}
	inspect(t, tt, "Used in")
	if err := tt.Click("Open"); err != nil {
		t.Fatalf("open the related asset: %v", err)
	}
	tt.Frame()
	if app.selectedID.Peek() != "asset-brief" {
		t.Fatalf("selected asset %q, want asset-brief", app.selectedID.Peek())
	}
	if app.detail.Peek() == nil || app.detail.Peek().Title != "Campaign brief" {
		t.Fatalf("inspector asset %+v, want Campaign brief", app.detail.Peek())
	}
	inspect(t, tt, "Campaign brief")
	// The relationship reads the same way from the other side: remove it from
	// the asset it opened.
	if err := tt.Click("Relations"); err != nil {
		t.Fatalf("open the relations tab of the related asset: %v", err)
	}
	inspect(t, tt, "Mountain dawn")
	if err := tt.Click("Remove relationship"); err != nil {
		t.Fatalf("remove the relationship: %v", err)
	}
	tt.Frame()
	if len(fake.relations) != 0 {
		t.Fatalf("fake relations %d after removal, want 0", len(fake.relations))
	}
}

// TestInspectorAudioPreview keeps the preview honest for the audio kind: it
// says in-app playback is not available instead of pretending to play.
func TestInspectorAudioPreview(t *testing.T) {
	_, _, tt := newInspectorTest(t, "asset-loop", nil)
	inspect(t, tt, "Ambient loop")
	inspect(t, tt, "Audio playback is not available in the native UI yet.")
}

// TestInspectorDocumentPreview says why a document has no preview.
func TestInspectorDocumentPreview(t *testing.T) {
	_, _, tt := newInspectorTest(t, "asset-brief", nil)
	inspect(t, tt, "Campaign brief")
	inspect(t, tt, "In-app preview is not available for this file kind yet.")
}

// failingCollectionsAPI is the fake data layer with an asset whose collections
// cannot be changed, for the half-saved form.
type failingCollectionsAPI struct {
	*fakeAPI
}

// SetCollections always fails, as a read-only library would.
func (failingCollectionsAPI) SetCollections(ctx context.Context, id string, collectionIDs []string) (localstore.Asset, error) {
	return localstore.Asset{}, errors.New("collections are read-only")
}

// TestInspectorCollectionsFailure checks the half-saved form: the metadata
// write worked, the collection write did not, and the panel says so while the
// saved metadata stays.
func TestInspectorCollectionsFailure(t *testing.T) {
	fake := newFakeAPI()
	app := NewApp(failingCollectionsAPI{fake})
	app.syncLoads = true
	preloadThumbnails(app, fake)
	app.openAsset("asset-dawn")
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if err := tt.Click("Title"); err != nil {
		t.Fatalf("focus the title field: %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Dawn, saved in two steps")
	if err := tt.Click("Save changes"); err != nil {
		t.Fatalf("save the asset: %v", err)
	}
	inspect(t, tt, "the metadata was saved, but the collections could not be")
	asset, err := fake.GetAsset(t.Context(), "asset-dawn")
	if err != nil {
		t.Fatal(err)
	}
	if asset.Title != "Dawn, saved in two steps" {
		t.Fatalf("saved title %q, want the edited one", asset.Title)
	}
	if app.detail.Peek() == nil || app.detail.Peek().Title != "Dawn, saved in two steps" {
		t.Fatalf("inspector asset %+v after the half save", app.detail.Peek())
	}
}

// TestInspectorTrashAndRestore moves the open asset to the trash behind the
// panel, checks the banner and the disabled form, then restores it.
func TestInspectorTrashAndRestore(t *testing.T) {
	fake, app, tt := newInspectorTest(t, "asset-dawn", nil)

	if err := fake.TrashAsset(t.Context(), "asset-dawn"); err != nil {
		t.Fatal(err)
	}
	app.refresh()
	inspect(t, tt, "This asset is in the trash. Restore it to change it again.")
	if save, ok := tt.AccessByRole(ui.RoleButton, "Save changes"); !ok || !save.Disabled {
		t.Fatalf("save action found=%v disabled=%v for a trashed asset", ok, save.Disabled)
	}
	if err := tt.Click("Restore asset"); err != nil {
		t.Fatalf("restore the asset: %v", err)
	}
	tt.Frame()
	asset, err := fake.GetAsset(t.Context(), "asset-dawn")
	if err != nil {
		t.Fatal(err)
	}
	if asset.DeletedAt != nil {
		t.Fatal("the asset is still in the trash")
	}
	if tt.HasText("This asset is in the trash. Restore it to change it again.") {
		t.Errorf("the trash banner is still shown after restoring")
	}
	if save, ok := tt.AccessByRole(ui.RoleButton, "Save changes"); !ok || !save.Disabled {
		t.Fatalf("save action found=%v disabled=%v after restoring, want a disabled clean form", ok, save.Disabled)
	}
}

// TestInspectorAddRelationship searches for a target, chooses it and adds the
// relationship through the form.
func TestInspectorAddRelationship(t *testing.T) {
	fake, _, tt := newInspectorTest(t, "asset-dawn", nil)

	if err := tt.Click("Relations"); err != nil {
		t.Fatalf("open the relations tab: %v", err)
	}
	inspect(t, tt, "No relationships yet")
	if err := tt.Click("Find related asset"); err != nil {
		t.Fatalf("focus the target search: %v", err)
	}
	tt.Type("studio")
	tt.Advance(400 * time.Millisecond)
	if err := tt.Click("Related asset"); err != nil {
		t.Fatalf("open the candidates: %v", err)
	}
	if err := tt.Click("Studio portrait"); err != nil {
		t.Fatalf("choose the target asset: %v", err)
	}
	if err := tt.Click("Add relationship"); err != nil {
		t.Fatalf("add the relationship: %v", err)
	}
	tt.Frame()
	fake.mu.Lock()
	list := append([]localstore.Relation(nil), fake.relations...)
	fake.mu.Unlock()
	if len(list) != 1 {
		t.Fatalf("fake relations %d after adding, want 1", len(list))
	}
	if list[0].SourceID != "asset-dawn" || list[0].TargetID != "asset-portrait" || list[0].Kind != "derived_from" {
		t.Fatalf("relation %+v, want asset-dawn derived_from asset-portrait", list[0])
	}
	inspect(t, tt, "Studio portrait")
}
