package nativeui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/workspace"
)

// preloadThumbnails decodes the fake library's thumbnails into the app's
// cache, as the window's background loads would, so tests and rendered
// screenshots show the pictures. It runs before the view, outside any binding.
func preloadThumbnails(app *App, fake *fakeAPI) {
	cache := map[string]ui.ImageSource{}
	for _, asset := range fake.assets {
		version := asset.CurrentVersion
		data, err := fake.Thumbnail(context.Background(), version)
		if err != nil {
			continue
		}
		bitmap, err := ui.DecodeBitmapScaled(data, 400)
		if err != nil {
			continue
		}
		cache[version.ThumbnailRef] = bitmap
	}
	app.thumbs.Set(cache)
}

// TestFakeAPIImplementsAPI keeps the in-memory data layer in step with the
// interface the views run on.
func TestFakeAPIImplementsAPI(t *testing.T) {
	var _ API = (*fakeAPI)(nil)
}

// TestLibraryShowsAssets checks the first screen: the sidebar, the assets and
// their captions, loaded through the data layer.
func TestLibraryShowsAssets(t *testing.T) {
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	for _, text := range []string{"Axiom", "Library", "All assets", "Mountain dawn", "Launch teaser", "Campaign brief"} {
		if !tt.HasText(text) {
			t.Fatalf("the library does not show %q; texts: %q", text, tt.Texts())
		}
	}
	if app.page.Peek().Total != 6 {
		t.Fatalf("page total %d, want 6", app.page.Peek().Total)
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestOpenInspector checks that opening an asset fills the inspector.
func TestOpenInspector(t *testing.T) {
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if err := tt.Click("Mountain dawn"); err != nil {
		t.Fatalf("click the asset: %v", err)
	}
	tt.Frame()
	if !app.inspectorOpen.Peek() {
		t.Fatal("the inspector did not open")
	}
	if !tt.HasText("Asset details") {
		t.Fatalf("the inspector is not shown; texts: %q", tt.Texts())
	}
	if !tt.HasText("Versions") {
		t.Fatalf("the inspector does not show its tabs; texts: %q", tt.Texts())
	}
	if app.detail.Peek() == nil || app.detail.Peek().Title != "Mountain dawn" {
		t.Fatalf("inspector asset %+v, want Mountain dawn", app.detail.Peek())
	}
}

// BenchmarkRenderLibrary measures a frame of the library screen.
func BenchmarkRenderLibrary(b *testing.B) {
	app := NewApp(newFakeAPI())
	app.syncLoads = true
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		image := ui.Render(app.View, 1440, 900, 1)
		if image == nil {
			b.Fatal("no image")
		}
	}
}

// renderWorkspaces is a small workspace list for the settings and sidebar
// screenshots: one watching a folder, one importing a large file, one paused.
func renderWorkspaces() []workspace.Workspace {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	return []workspace.Workspace{
		{ID: "ws-films", Name: "Brand films", Path: "/Volumes/Creative/Brand films",
			CollectionID: "col-brand", Phase: "idle", Files: 12, Missing: 1, Versions: 3,
			LastScanAt: now, LastEvent: `Workspace "Brand films": 2 added, 1 updated`,
			LastEventAt: now},
		{ID: "ws-shoots", Name: "Studio shoots", Path: "/Volumes/Creative/Studio shoots",
			CollectionID: "col-campaign", Phase: "importing", Importing: "2026-12-08/session-04.cr2",
			ImportDone: 1_600_000_000, ImportTotal: 2_500_000_000, Files: 40, Versions: 9,
			LastScanAt: now},
		{ID: "ws-archive", Name: "Archive", Path: "/Users/person/Pictures/Archive",
			CollectionID: "", Phase: "paused", Paused: true, Files: 120, Missing: 4,
			LastScanAt: now},
	}
}

// TestRenderScreens writes one PNG per screen so the layout can be looked at
// without a window: the screenshots land in the directory the test logs.
func TestRenderScreens(t *testing.T) {
	if os.Getenv("AXIOMDAM_RENDER_SCREENS") == "" {
		t.Skip("set AXIOMDAM_RENDER_SCREENS=1 to write the screenshots")
	}
	directory := filepath.Join(os.TempDir(), "axiomdam-nativeui")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	type shot struct {
		name  string
		setup func(app *App, fake *fakeAPI)
	}
	shots := []shot{
		{name: "library-grid", setup: func(app *App, _ *fakeAPI) {}},
		{name: "library-list", setup: func(app *App, _ *fakeAPI) { app.layout.Set("list") }},
		{name: "inspector", setup: func(app *App, _ *fakeAPI) { app.openAsset("asset-dawn") }},
		{name: "settings", setup: func(app *App, _ *fakeAPI) { app.settingsOpen.Set(true) }},
		{name: "import", setup: func(app *App, _ *fakeAPI) {
			app.openImport([]string{"/tmp/mountain-dawn.jpg", "/tmp/launch-teaser.mp4"})
		}},
		{name: "trash-empty", setup: func(app *App, _ *fakeAPI) { app.showSection("trash") }},
		{name: "workspaces-settings", setup: func(app *App, fake *fakeAPI) {
			fake.workspaces = renderWorkspaces()
			app.settingsOpen.Set(true)
			app.settingsTab.Set("workspaces")
		}},
		{name: "workspace-dialog", setup: func(app *App, fake *fakeAPI) {
			fake.workspaces = renderWorkspaces()
			app.workspaceName.Set("Brand films")
			app.workspacePath.Set("/Volumes/Creative/Brand films")
			app.workspaceDialogOpen.Set(true)
		}},
	}
	for _, shot := range shots {
		fake := newFakeAPI()
		app := NewApp(fake)
		app.syncLoads = true
		preloadThumbnails(app, fake)
		shot.setup(app, fake)
		rendered := ui.Render(app.View, 1440, 900, 2)
		if rendered == nil {
			t.Fatalf("%s: no image", shot.name)
		}
		path := filepath.Join(directory, shot.name+".png")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(file, rendered); err != nil {
			file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", path)
	}
	// A dark-appearance frame of the library, through the tester's renderer.
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	tt := ui.NewTesterWith(app.View, 1440, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	image := tt.Image()
	tt.Close()
	if image == nil || image.Bounds().Empty() {
		t.Fatal("dark: no image")
	}
	path := filepath.Join(directory, "library-grid-dark.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, image); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", path)
}
