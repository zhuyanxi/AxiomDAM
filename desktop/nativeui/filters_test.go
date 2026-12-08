package nativeui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

// newFilterToolbar mounts the workbench on the in-memory library with its
// menus drawn in the window, so that a test clicks the items it reads.
func newFilterToolbar(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	app := NewApp(newFakeAPI())
	app.syncLoads = true
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)
	tt.SetSystemMenus(false)
	return app, tt
}

// TestFiltersKindTagSort covers the pickers of the toolbar: the file type
// menu, the tag menu and the asset order menu.
func TestFiltersKindTagSort(t *testing.T) {
	app, tt := newFilterToolbar(t)

	// The toolbar starts on every format, every tag and the default order.
	for _, text := range []string{"All formats", "All tags", "Sort: Newest first"} {
		if !tt.HasExactText(text) {
			t.Fatalf("the toolbar does not show %q; texts: %q", text, tt.Texts())
		}
	}

	// The file type menu lists the kinds with the library's counts.
	if err := tt.Click("All formats"); err != nil {
		t.Fatalf("open the file type menu: %v", err)
	}
	for _, text := range []string{"Images (2)", "Videos (1)", "Documents (1)", "Archives (0)"} {
		if !tt.HasExactText(text) {
			t.Fatalf("the file type menu does not show %q; texts: %q", text, tt.Texts())
		}
	}
	if err := tt.Click("Images (2)"); err != nil {
		t.Fatalf("choose the images: %v", err)
	}
	if app.kind.Peek() != "image" {
		t.Fatalf("kind %q after choosing images, want image", app.kind.Peek())
	}
	if !tt.HasExactText("Format: Images") {
		t.Fatalf("the file type button does not show the choice; texts: %q", tt.Texts())
	}
	if !tt.HasExactText("Clear filters") {
		t.Fatalf("no clear filters button with a filter set; texts: %q", tt.Texts())
	}

	// The tag menu filters by a tag; its own tag chosen again clears it.
	if err := tt.Click("All tags"); err != nil {
		t.Fatalf("open the tag menu: %v", err)
	}
	if err := tt.Click("campaign (1)"); err != nil {
		t.Fatalf("choose the campaign tag: %v", err)
	}
	if app.tag.Peek() != "campaign" || !tt.HasExactText("Tag: campaign") {
		t.Fatalf("tag %q after choosing campaign; texts: %q", app.tag.Peek(), tt.Texts())
	}
	if err := tt.Click("Tag: campaign"); err != nil {
		t.Fatalf("reopen the tag menu: %v", err)
	}
	if err := tt.Click("campaign (1)"); err != nil {
		t.Fatalf("choose the campaign tag again: %v", err)
	}
	if app.tag.Peek() != "" || !tt.HasExactText("All tags") {
		t.Fatalf("tag %q after choosing it again, want none; texts: %q", app.tag.Peek(), tt.Texts())
	}

	// The order menu changes the sort and goes back to the first page.
	app.offset.Set(0)
	if err := tt.Click("Sort: Newest first"); err != nil {
		t.Fatalf("open the sort menu: %v", err)
	}
	if err := tt.Click("Name A-Z"); err != nil {
		t.Fatalf("choose the name order: %v", err)
	}
	if app.sort.Peek() != "name" {
		t.Fatalf("sort %q after choosing Name A-Z, want name", app.sort.Peek())
	}
	if !tt.HasExactText("Sort: Name A-Z") {
		t.Fatalf("the sort button does not show the choice; texts: %q", tt.Texts())
	}

	// Grid and list switch the layout.
	if err := tt.Click("List"); err != nil {
		t.Fatalf("switch to the list: %v", err)
	}
	if app.layout.Peek() != "list" {
		t.Fatalf("layout %q after choosing list", app.layout.Peek())
	}
	if err := tt.Click("Grid"); err != nil {
		t.Fatalf("switch to the grid: %v", err)
	}
	if app.layout.Peek() != "grid" {
		t.Fatalf("layout %q after choosing grid", app.layout.Peek())
	}

	// Clearing the filters puts every picker back.
	if err := tt.Click("Clear filters"); err != nil {
		t.Fatalf("clear the filters: %v", err)
	}
	if app.kind.Peek() != "" || app.tag.Peek() != "" {
		t.Fatalf("filters %q/%q after clearing, want none", app.kind.Peek(), app.tag.Peek())
	}
	for _, text := range []string{"All formats", "All tags"} {
		if !tt.HasExactText(text) {
			t.Fatalf("%q is not back after clearing; texts: %q", text, tt.Texts())
		}
	}
	if tt.HasExactText("Clear filters") {
		t.Fatalf("the clear filters button stayed after clearing; texts: %q", tt.Texts())
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestFiltersCustomFields covers the custom field filter editor: adding a
// filter from the library's facets, editing its value, changing its field and
// removing it.
func TestFiltersCustomFields(t *testing.T) {
	app, tt := newFilterToolbar(t)

	// The editor starts closed and opens from its toggle.
	if tt.HasText("Add field filter") {
		t.Fatalf("the field editor shows before it opens; texts: %q", tt.Texts())
	}
	if err := tt.Click("Filter by custom fields"); err != nil {
		t.Fatalf("open the field editor: %v", err)
	}
	if !tt.HasExactText("CUSTOM FIELD FILTERS") || !tt.HasText("Add field filter") {
		t.Fatalf("the field editor did not open; texts: %q", tt.Texts())
	}

	// Adding a filter takes the first unused facet with its first value.
	if err := tt.Click("Add field filter"); err != nil {
		t.Fatalf("add a field filter: %v", err)
	}
	if got := app.fields.Peek()["Client"]; got != "Northwind" || len(app.fields.Peek()) != 1 {
		t.Fatalf("fields %q after adding, want Client=Northwind", app.fields.Peek())
	}
	if !tt.HasText("Value for Client") || !tt.HasText("Remove field filter Client") {
		t.Fatalf("the field row does not show; texts: %q", tt.Texts())
	}
	if !tt.HasExactText("Fields (1)") {
		t.Fatalf("the fields button does not count the filter; texts: %q", tt.Texts())
	}

	// Typing a value applies it as the filter.
	if err := tt.Focus("Value for Client"); err != nil {
		t.Fatalf("focus the value field: %v", err)
	}
	tt.Command("selectAll")
	tt.Type("Acme")
	if got := app.fields.Peek()["Client"]; got != "Acme" {
		t.Fatalf("field value %q after typing, want Acme", got)
	}
	tt.Key(0, ui.KeyEscape)

	// Choosing another field moves the filter to it.
	if err := tt.Click("Client"); err != nil {
		t.Fatalf("open the field picker: %v", err)
	}
	if err := tt.Click("Usage"); err != nil {
		t.Fatalf("choose the usage field: %v", err)
	}
	if _, ok := app.fields.Peek()["Client"]; ok {
		t.Fatalf("the Client filter stayed after choosing Usage: %q", app.fields.Peek())
	}
	if got := app.fields.Peek()["Usage"]; got != "Web" || len(app.fields.Peek()) != 1 {
		t.Fatalf("fields %q after choosing Usage, want Usage=Web", app.fields.Peek())
	}
	if !tt.HasText("Value for Usage") {
		t.Fatalf("the value field did not follow the field; texts: %q", tt.Texts())
	}

	// Removing the filter empties the editor.
	if err := tt.Click("Remove field filter Usage"); err != nil {
		t.Fatalf("remove the field filter: %v", err)
	}
	if len(app.fields.Peek()) != 0 {
		t.Fatalf("fields %q after removing, want none", app.fields.Peek())
	}
	if !tt.HasExactText("Fields") {
		t.Fatalf("the fields button does not show the empty count; texts: %q", tt.Texts())
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestFiltersDateRange covers the date range panel: only a whole date applies,
// reset clears both ends, and "Clear filters" follows.
func TestFiltersDateRange(t *testing.T) {
	app, tt := newFilterToolbar(t)

	// The panel starts closed and opens from its toggle.
	if tt.HasText("Imported from") {
		t.Fatalf("the date panel shows before it opens; texts: %q", tt.Texts())
	}
	if err := tt.Click("Filter by date"); err != nil {
		t.Fatalf("open the date panel: %v", err)
	}
	for _, text := range []string{"Imported from", "Imported to", "Reset"} {
		if !tt.HasText(text) {
			t.Fatalf("the date panel does not show %q; texts: %q", text, tt.Texts())
		}
	}

	// A partial date is not applied; the tenth rune applies it.
	if err := tt.Focus("Imported from"); err != nil {
		t.Fatalf("focus the from field: %v", err)
	}
	tt.Type("2026-11-2")
	if app.after.Peek() != "" {
		t.Fatalf("after %q applied a partial date", app.after.Peek())
	}
	tt.Type("0")
	if app.after.Peek() != "2026-11-20" {
		t.Fatalf("after %q after a whole date, want 2026-11-20", app.after.Peek())
	}
	if err := tt.Focus("Imported to"); err != nil {
		t.Fatalf("focus the to field: %v", err)
	}
	tt.Type("2026-11-25")
	if app.before.Peek() != "2026-11-25" {
		t.Fatalf("before %q after a whole date, want 2026-11-25", app.before.Peek())
	}

	// Reset clears both ends and their fields.
	if err := tt.Click("Reset"); err != nil {
		t.Fatalf("reset the dates: %v", err)
	}
	if app.after.Peek() != "" || app.before.Peek() != "" {
		t.Fatalf("dates %q/%q after reset, want none", app.after.Peek(), app.before.Peek())
	}
	if tt.HasText("2026-11-20") || tt.HasText("2026-11-25") {
		t.Fatalf("the date fields kept their text after reset; texts: %q", tt.Texts())
	}

	// "Clear filters" clears a date set through the panel.
	if err := tt.Focus("Imported from"); err != nil {
		t.Fatalf("focus the from field: %v", err)
	}
	tt.Type("2026-11-20")
	if app.after.Peek() != "2026-11-20" {
		t.Fatalf("after %q, want 2026-11-20", app.after.Peek())
	}
	if err := tt.Click("Clear filters"); err != nil {
		t.Fatalf("clear the filters: %v", err)
	}
	if app.after.Peek() != "" || app.before.Peek() != "" {
		t.Fatalf("dates %q/%q after clearing, want none", app.after.Peek(), app.before.Peek())
	}
	if tt.HasText("2026-11-20") {
		t.Fatalf("the date field kept its text after clearing; texts: %q", tt.Texts())
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestFiltersWithoutFacets checks the hint of a library that has no custom
// fields to filter by.
func TestFiltersWithoutFacets(t *testing.T) {
	fake := newFakeAPI()
	fake.library.FieldFacets = nil
	app := NewApp(fake)
	app.syncLoads = true
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)
	tt.SetSystemMenus(false)

	if err := tt.Click("Filter by custom fields"); err != nil {
		t.Fatalf("open the field editor: %v", err)
	}
	if !tt.HasText("This library has no custom fields to filter by yet.") {
		t.Fatalf("the field editor does not explain the empty library; texts: %q", tt.Texts())
	}
	add, ok := tt.AccessByRole(ui.RoleButton, "Add field filter")
	if !ok || !add.Disabled {
		t.Fatalf("the add field filter button is %+v, want disabled", add)
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestFiltersFieldLimit checks that the editor adds at most ten custom field
// filters, the limit the data layer's metadata keeps.
func TestFiltersFieldLimit(t *testing.T) {
	fake := newFakeAPI()
	fake.library.FieldFacets = make([]localstore.FieldFacet, 12)
	for index := range fake.library.FieldFacets {
		fake.library.FieldFacets[index] = localstore.FieldFacet{
			Key:    fmt.Sprintf("Field %d", index),
			Values: []localstore.FieldValueFacet{{Value: fmt.Sprintf("Value %d", index), Count: 1}},
		}
	}
	app := NewApp(fake)
	app.syncLoads = true
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)
	tt.SetSystemMenus(false)

	if err := tt.Click("Filter by custom fields"); err != nil {
		t.Fatalf("open the field editor: %v", err)
	}
	for index := 0; index < filterFieldLimit; index++ {
		if err := tt.Click("Add field filter"); err != nil {
			t.Fatalf("add field filter %d: %v", index+1, err)
		}
	}
	if got := len(app.fields.Peek()); got != filterFieldLimit {
		t.Fatalf("%d field filters, want %d", got, filterFieldLimit)
	}
	add, ok := tt.AccessByRole(ui.RoleButton, "Add field filter")
	if !ok || !add.Disabled {
		t.Fatalf("the add field filter button is %+v at the limit, want disabled", add)
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestFiltersRenderScreens writes PNGs of the toolbar and its panels, for
// looking at the layout: set AXIOMDAM_FILTERS_RENDER=1 to write them.
func TestFiltersRenderScreens(t *testing.T) {
	if os.Getenv("AXIOMDAM_FILTERS_RENDER") == "" {
		t.Skip("set AXIOMDAM_FILTERS_RENDER=1 to write the screenshots")
	}
	directory := filepath.Join(os.TempDir(), "axiomdam-nativeui")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	shots := []struct {
		name  string
		setup func(app *App)
	}{
		{name: "filters-toolbar", setup: func(app *App) {}},
		{name: "filters-fields", setup: func(app *App) {
			app.fields.Set(map[string]string{"Client": "Northwind", "Usage": "Web"})
			app.fieldsOpen.Set(true)
		}},
		{name: "filters-dates", setup: func(app *App) {
			app.after.Set("2026-11-01")
			app.before.Set("2026-11-20")
			app.dateOpen.Set(true)
		}},
	}
	for _, shot := range shots {
		app := NewApp(newFakeAPI())
		app.syncLoads = true
		shot.setup(app)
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
}
