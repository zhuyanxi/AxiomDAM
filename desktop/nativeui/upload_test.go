package nativeui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// importTestFile writes a file of size bytes in directory and returns its
// path.
func importTestFile(t *testing.T, directory, name string, size int64) string {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// importTestApp makes an app with the import sheet open on paths, as a drop or
// the file picker leaves it.
func importTestApp(t *testing.T, paths []string) (*App, *fakeAPI, *ui.Tester) {
	t.Helper()
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	app.openImport(paths)
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)
	return app, fake, tt
}

// TestImportSheetShowsDroppedFiles checks that files handed to the sheet are
// listed with their size and are ready to import, not imported yet.
func TestImportSheetShowsDroppedFiles(t *testing.T) {
	directory := t.TempDir()
	first := importTestFile(t, directory, "hero.jpg", 2048)
	second := importTestFile(t, directory, "logo.png", 1024)
	app, fake, tt := importTestApp(t, []string{first, second})

	for _, text := range []string{"Import assets", "Ready to import", "hero.jpg", "logo.png",
		"2 files, 3.0 KB", "Import 2 files", "Choose files…"} {
		if !tt.HasText(text) {
			t.Fatalf("the import sheet does not show %q; texts: %q", text, tt.Texts())
		}
	}
	if !app.importOpen.Peek() {
		t.Fatal("the import sheet is not open")
	}
	if len(fake.assets) != 6 {
		t.Fatalf("the library holds %d assets before the import, want 6", len(fake.assets))
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestImportBatch imports a batch with new files, an empty one, an oversized
// one, a duplicate and a file whose asset is in the trash, then checks the
// statuses, the refresh, the retry and the summary.
func TestImportBatch(t *testing.T) {
	directory := t.TempDir()
	hero := importTestFile(t, directory, "hero.jpg", 2048)
	clip := importTestFile(t, directory, "clip.mp4", 4096)
	empty := importTestFile(t, directory, "empty.dat", 0)
	huge := filepath.Join(directory, "huge.mov")
	hugePath := ""
	if err := os.WriteFile(huge, nil, 0o644); err == nil {
		if err := os.Truncate(huge, 513<<20); err == nil {
			hugePath = huge
		}
	}
	trashed := importTestFile(t, directory, "launch-teaser.mp4", 1024)
	paths := []string{hero}
	if hugePath != "" {
		paths = append(paths, hugePath)
	}
	paths = append(paths, clip, empty, hero, trashed)

	fake := newFakeAPI()
	if err := fake.TrashAsset(context.Background(), "asset-teaser"); err != nil {
		t.Fatalf("trash the asset: %v", err)
	}
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	app.openImport(paths)
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if err := tt.Click("Import " + plural(len(paths), "file", "files")); err != nil {
		t.Fatalf("start the import: %v", err)
	}
	tt.Frame()

	for _, text := range []string{"Imported", "Already in library", "Already in trash", "File is empty"} {
		if !tt.HasText(text) {
			t.Fatalf("the import sheet does not show %q; texts: %q", text, tt.Texts())
		}
	}
	if hugePath != "" && !tt.HasText("Exceeds the 512 MB upload limit") {
		t.Fatalf("the sheet does not reject the oversized file; texts: %q", tt.Texts())
	}
	// Four files count as imported: two new ones and two duplicates; the empty
	// one and, when the file system allowed it, the oversized one failed.
	wantSummary := fmt.Sprintf("4 of %d imported", len(paths))
	if !tt.HasText(wantSummary) {
		t.Fatalf("no summary %q; texts: %q", wantSummary, tt.Texts())
	}
	if app.page.Peek().Total != 7 {
		t.Fatalf("page total %d after the import, want 7", app.page.Peek().Total)
	}
	if fake.library.AssetCount != 8 || len(fake.assets) != 8 {
		t.Fatalf("the library holds %d assets (summary %d), want 8",
			len(fake.assets), fake.library.AssetCount)
	}
	if err := tt.Click("Retry failed"); err != nil {
		t.Fatalf("retry the failed files: %v", err)
	}
	tt.Frame()
	if len(fake.assets) != 8 {
		t.Fatalf("the retry added assets: %d, want 8", len(fake.assets))
	}
	if err := tt.Click("Done"); err != nil {
		t.Fatalf("close the sheet: %v", err)
	}
	tt.Frame()
	if app.importOpen.Peek() {
		t.Fatal("the import sheet stays open after Done")
	}
	if app.importPaths.Peek() != nil {
		t.Fatalf("the dropped paths stay after the sheet closes: %v", app.importPaths.Peek())
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestImportRejectsBigBatches checks that a batch of more than 100 files is
// reported and never started.
func TestImportRejectsBigBatches(t *testing.T) {
	directory := t.TempDir()
	paths := make([]string, 0, maxImportFiles+1)
	for index := 0; index <= maxImportFiles; index++ {
		paths = append(paths, filepath.Join(directory, fmt.Sprintf("file-%d.jpg", index)))
	}
	_, fake, tt := importTestApp(t, paths)

	if !tt.HasText("Choose at most 100 files per batch.") {
		t.Fatalf("the sheet does not reject the big batch; texts: %q", tt.Texts())
	}
	if !tt.HasText("Drop assets on the window") {
		t.Fatalf("the sheet does not show the drop area; texts: %q", tt.Texts())
	}
	if err := tt.Click("Import 101 files"); err == nil {
		t.Fatal("the big batch can be started")
	}
	if len(fake.assets) != 6 {
		t.Fatalf("the big batch imported %d files", len(fake.assets)-6)
	}
}

// TestImportIntoCollection checks that the sheet imports into the collection
// the list is filtered by.
func TestImportIntoCollection(t *testing.T) {
	directory := t.TempDir()
	file := importTestFile(t, directory, "brand-sheet.jpg", 1024)
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	app.showCollection("col-brand")
	app.openImport([]string{file})
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if err := tt.Click("Import 1 file"); err != nil {
		t.Fatalf("start the import: %v", err)
	}
	tt.Frame()
	if app.page.Peek().Total != 2 {
		t.Fatalf("page total %d, want 2", app.page.Peek().Total)
	}
	imported, err := fake.GetAsset(context.Background(), "asset-import-7")
	if err != nil {
		t.Fatalf("find the imported asset: %v", err)
	}
	if len(imported.Collections) != 1 || imported.Collections[0].ID != "col-brand" {
		t.Fatalf("imported collections %+v, want col-brand", imported.Collections)
	}
}
