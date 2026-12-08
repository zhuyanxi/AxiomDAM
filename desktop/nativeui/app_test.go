package nativeui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

// TestSearchFiltersTheList types in the search field, lets the debounce run
// and checks that the list follows the query.
func TestSearchFiltersTheList(t *testing.T) {
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if err := tt.Click("Search assets"); err != nil {
		t.Fatalf("focus the search field: %v", err)
	}
	tt.Type("launch")
	if app.query.Peek() != "" {
		t.Fatalf("the query applied before the pause: %q", app.query.Peek())
	}
	tt.Advance(400 * time.Millisecond)
	if app.query.Peek() != "launch" {
		t.Fatalf("query %q after the pause, want launch", app.query.Peek())
	}
	if app.page.Peek().Total != 1 {
		t.Fatalf("page total %d after searching launch, want 1", app.page.Peek().Total)
	}
	if !tt.HasText("Launch teaser") {
		t.Fatalf("the filtered list does not show Launch teaser: %q", tt.Texts())
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestSidebarNavigationToTrash checks the empty state of a section and that
// the filter follows the sidebar.
func TestSidebarNavigationToTrash(t *testing.T) {
	app := NewApp(newFakeAPI())
	app.syncLoads = true
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if err := tt.Click("Trash"); err != nil {
		t.Fatalf("open the trash: %v", err)
	}
	tt.Frame()
	if app.section.Peek() != "trash" {
		t.Fatalf("section %q, want trash", app.section.Peek())
	}
	if !tt.HasText("The trash is empty") {
		t.Fatalf("no trash empty state: %q", tt.Texts())
	}
	if err := tt.Click("All assets"); err != nil {
		t.Fatalf("return to all assets: %v", err)
	}
	tt.Frame()
	if app.section.Peek() != "all" {
		t.Fatalf("section %q, want all", app.section.Peek())
	}
}

// TestLayoutSwitch checks that the grid and the rows swap.
func TestLayoutSwitch(t *testing.T) {
	app := NewApp(newFakeAPI())
	app.syncLoads = true
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if err := tt.Click("List"); err != nil {
		t.Fatalf("switch to the list: %v", err)
	}
	tt.Frame()
	if app.layout.Peek() != "list" {
		t.Fatalf("layout %q, want list", app.layout.Peek())
	}
	if err := tt.Click("Grid"); err != nil {
		t.Fatalf("switch to the grid: %v", err)
	}
	tt.Frame()
	if app.layout.Peek() != "grid" {
		t.Fatalf("layout %q, want grid", app.layout.Peek())
	}
}

// TestPagination covers a library of several pages.
func TestPagination(t *testing.T) {
	fake := newFakeAPI()
	for index := range 130 {
		asset := fakeAsset(
			fmt.Sprintf("asset-%03d", index),
			fmt.Sprintf("Item %03d", index),
			"image", fmt.Sprintf("item-%03d.jpg", index),
			int64(1000+index), 0, 0, fake.assets[0].CreatedAt.Add(-time.Duration(index)*time.Minute), 0,
		)
		fake.assets = append(fake.assets, asset)
	}
	fake.library.AssetCount = len(fake.assets)
	app := NewApp(fake)
	app.syncLoads = true
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if app.page.Peek().Total != len(fake.assets) {
		t.Fatalf("total %d, want %d", app.page.Peek().Total, len(fake.assets))
	}
	if len(app.page.Peek().Items) != pageSize {
		t.Fatalf("first page holds %d assets, want %d", len(app.page.Peek().Items), pageSize)
	}
	if err := tt.Click("Next page"); err != nil {
		t.Fatalf("go to the next page: %v", err)
	}
	tt.Frame()
	if app.offset.Peek() != pageSize {
		t.Fatalf("offset %d, want %d", app.offset.Peek(), pageSize)
	}
	if len(app.page.Peek().Items) != pageSize {
		t.Fatalf("second page holds %d assets, want %d", len(app.page.Peek().Items), pageSize)
	}
}

// TestFavoriteFromTheContextMenu favorites an asset and reloads the library.
func TestFavoriteFromTheContextMenu(t *testing.T) {
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	tt := ui.NewTester(app.View, 1440, 900)
	tt.SetSystemMenus(false)
	t.Cleanup(tt.Close)

	rect, ok := tt.Find("Launch teaser")
	if !ok {
		t.Fatal("the asset card was not found")
	}
	tt.RightClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	tt.Frame()
	if err := tt.Click("Add to favorites"); err != nil {
		t.Fatalf("choose the favorite action: %v", err)
	}
	for range 5 {
		tt.Frame()
	}
	asset, err := fake.GetAsset(t.Context(), "asset-teaser")
	if err != nil {
		t.Fatal(err)
	}
	if !asset.Favorite {
		t.Fatalf("asset favorite %v after the menu action, want true", asset.Favorite)
	}
}

// TestDarkModeRenders makes sure the view paints a frame in the dark theme.
func TestDarkModeRenders(t *testing.T) {
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	tt := ui.NewTesterWith(app.View, 1440, 900, ui.TesterOptions{Dark: true})
	t.Cleanup(tt.Close)
	tt.Frame()
	if image := tt.Image(); image == nil || image.Bounds().Empty() {
		t.Fatal("no dark frame")
	}
}

// assetsOf returns the ids of a page, for readable assertions.
func assetsOf(items []localstore.Asset) []string {
	ids := make([]string, 0, len(items))
	for _, asset := range items {
		ids = append(ids, asset.ID)
	}
	return ids
}
