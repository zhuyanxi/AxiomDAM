package nativeui

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/cloudsync"
)

// openSettings makes an app with the settings sheet already open, as tests
// of its tabs need it: the dialog renders from the first frame.
func openSettings(t *testing.T) (*App, *fakeAPI, *ui.Tester) {
	t.Helper()
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	app.settingsOpen.Set(true)
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)
	return app, fake, tt
}

// TestSettingsSheet checks the metadata tab and that the sheet loads its
// data without reading or writing signals in a view body.
func TestSettingsSheet(t *testing.T) {
	app, _, tt := openSettings(t)

	for _, text := range []string{"Settings", "Metadata", "Local storage", "Cloud sync", "Export metadata"} {
		if !tt.HasText(text) {
			t.Fatalf("the settings sheet does not show %q; texts: %q", text, tt.Texts())
		}
	}
	if app.settingsTab.Peek() != "metadata" {
		t.Fatalf("tab %q, want metadata", app.settingsTab.Peek())
	}
	// The metadata tab summarizes the library and the session.
	for _, text := range []string{"0.2.0", "library-test", "Assets", "Originals", "Disk available", "Disk usage"} {
		if !tt.HasText(text) {
			t.Errorf("the metadata tab does not show %q; texts: %q", text, tt.Texts())
		}
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Errorf("effects that follow nothing: %v", static)
	}
}

// TestSettingsLocalStorage checks the storage tab and moving the library:
// the confirmation runs the migration and the pane follows the new
// directory.
func TestSettingsLocalStorage(t *testing.T) {
	app, _, tt := openSettings(t)

	if err := tt.Click("Local storage"); err != nil {
		t.Fatalf("open the local storage tab: %v", err)
	}
	tt.Frame()
	if app.settingsTab.Peek() != "storage" {
		t.Fatalf("tab %q, want storage", app.settingsTab.Peek())
	}
	if !tt.HasText("/Users/person/Library/Application Support/AxiomDAM") {
		t.Fatalf("the storage tab does not show the current directory; texts: %q", tt.Texts())
	}
	if !tt.HasText("Default directory") {
		t.Fatalf("the storage tab does not show the default directory; texts: %q", tt.Texts())
	}

	// Type a destination. The field opens with the current directory in it,
	// so select all of it first.
	if err := tt.Click("New storage directory"); err != nil {
		t.Fatalf("focus the destination field: %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("/tmp/axiomdam-moved")
	tt.Frame()
	if err := tt.Click("Move data and use this location"); err != nil {
		t.Fatalf("ask to move the library: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Move library?") {
		t.Fatalf("no move confirmation; texts: %q", tt.Texts())
	}
	if err := tt.Click("Copy and switch"); err != nil {
		t.Fatalf("confirm the move: %v", err)
	}
	tt.Frame()
	location := app.storageLocation.Peek()
	if location == nil || location.Directory != "/tmp/axiomdam-moved" {
		t.Fatalf("storage location %+v, want /tmp/axiomdam-moved", location)
	}
	if !tt.HasText("Storage moved") {
		t.Fatalf("no move confirmation shown; texts: %q", tt.Texts())
	}
	if !tt.HasText("Storage moved to /tmp/axiomdam-moved") {
		t.Errorf("the storage pane does not follow the new directory; texts: %q", tt.Texts())
	}
}

// countingAPI counts the cloud status reads, to check the poll.
type countingAPI struct {
	*fakeAPI
	statusCalls int
}

// CloudStatus counts one more read of the sync status.
func (api *countingAPI) CloudStatus(ctx context.Context) (cloudsync.Status, error) {
	api.statusCalls++
	return api.fakeAPI.CloudStatus(ctx)
}

// TestSettingsCloudSync checks the cloud tab: the saved settings load, the
// actions save and report, and the status is polled while the tab shows and
// stops when the sheet closes.
func TestSettingsCloudSync(t *testing.T) {
	fake := newFakeAPI()
	api := &countingAPI{fakeAPI: fake}
	app := NewApp(api)
	app.syncLoads = true
	app.settingsOpen.Set(true)
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if err := tt.Click("Cloud sync"); err != nil {
		t.Fatalf("open the cloud sync tab: %v", err)
	}
	tt.Frame()
	if app.settingsTab.Peek() != "cloud" {
		t.Fatalf("tab %q, want cloud", app.settingsTab.Peek())
	}
	for _, text := range []string{
		"Enable S3 sync", "S3 bucket", "S3 signing region", "Object prefix", "AWS profile", "S3-compatible endpoint",
		"Automatically sync while AxiomDAM is open", "Test connection", "Save settings",
		"Sync now", "Upload this computer", "Download cloud copy",
	} {
		if !tt.HasText(text) {
			t.Fatalf("the cloud tab does not show %q; texts: %q", text, tt.Texts())
		}
	}
	if app.cloudSettings.Peek() == nil {
		t.Fatal("the cloud settings did not load")
	}
	if !tt.HasText("Cloud sync is off") {
		t.Fatalf("the cloud tab does not show its status; texts: %q", tt.Texts())
	}

	// The actions are off until sync is enabled.
	if err := tt.Click("Enable S3 sync"); err != nil {
		t.Fatalf("enable sync: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Save settings"); err != nil {
		t.Fatalf("save the settings: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Cloud sync settings saved on this computer") {
		t.Fatalf("no saved notice; texts: %q", tt.Texts())
	}
	if err := tt.Click("Test connection"); err != nil {
		t.Fatalf("test the connection: %v", err)
	}
	tt.Frame()
	if !tt.HasText("S3 bucket connection verified") {
		t.Fatalf("no connection notice; texts: %q", tt.Texts())
	}

	// The status is polled while the cloud tab shows: a timer is armed, and
	// advancing the clock reads the status again.
	if _, ok := tt.NextTimer(); !ok {
		t.Fatalf("no status poll timer armed: %v", tt.Timers())
	}
	before := api.statusCalls
	tt.Advance(cloudPollInterval)
	if api.statusCalls <= before {
		t.Errorf("the status was not polled: %d calls, was %d", api.statusCalls, before)
	}

	// Closing the sheet stops the poll.
	if err := tt.Click("Done"); err != nil {
		t.Fatalf("close the sheet: %v", err)
	}
	tt.Frame()
	if app.settingsOpen.Peek() {
		t.Fatal("the sheet did not close")
	}
	closed := api.statusCalls
	tt.Advance(2 * cloudPollInterval)
	if api.statusCalls != closed {
		t.Errorf("the status was polled after the sheet closed: %d calls, was %d", api.statusCalls, closed)
	}
}

func TestSettingsCloudDraftKeepsCompatibleEndpoint(t *testing.T) {
	settings := &cloudsync.Settings{Endpoint: "https://account-id.r2.cloudflarestorage.com", Prefix: "axiomdam"}
	draft := newSettingsCloudDraft(settings)
	if got := draft.settings().Endpoint; got != settings.Endpoint {
		t.Fatalf("draft endpoint %q, want %q", got, settings.Endpoint)
	}
	next := &cloudsync.Settings{Endpoint: "http://localhost:9000", Prefix: "axiomdam"}
	draft.seed(next)
	if got := draft.settings().Endpoint; got != next.Endpoint {
		t.Fatalf("seeded endpoint %q, want %q", got, next.Endpoint)
	}
}

// environmentAPI reports an environment-managed storage directory.
type environmentAPI struct{ *fakeAPI }

// StorageLocation reports a directory the environment controls.
func (environmentAPI) StorageLocation(ctx context.Context) (StorageLocation, error) {
	return StorageLocation{
		Directory:          "/srv/axiomdam/library",
		DefaultDirectory:   "/srv/axiomdam/library",
		EnvironmentManaged: true,
	}, nil
}

// TestSettingsStorageEnvironmentManaged checks that a managed storage
// directory is read only.
func TestSettingsStorageEnvironmentManaged(t *testing.T) {
	app := NewApp(environmentAPI{newFakeAPI()})
	app.syncLoads = true
	app.settingsOpen.Set(true)
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if err := tt.Click("Local storage"); err != nil {
		t.Fatalf("open the local storage tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("/srv/axiomdam/library") {
		t.Fatalf("the managed directory is not shown; texts: %q", tt.Texts())
	}
	if !tt.HasText("AXIOMDAM_DESKTOP_DATA_DIR") {
		t.Fatalf("no environment-managed note; texts: %q", tt.Texts())
	}
	// The destination field and the move button show, but take no input.
	field, ok := tt.AccessByRole(ui.RoleTextField, "New storage directory")
	if !ok {
		t.Errorf("no destination field; texts: %q", tt.Texts())
	} else if !field.Disabled {
		t.Errorf("the destination field is not disabled: %+v", field)
	}
	move, ok := tt.AccessByRole(ui.RoleButton, "Move data and use this location")
	if !ok {
		t.Fatalf("no move button; texts: %q", tt.Texts())
	}
	if !move.Disabled {
		t.Errorf("the move button is not disabled: %+v", move)
	}
}

// TestSettingsOpensFromSidebar opens the sheet the way the window does, with
// the gear in the sidebar footer, and checks that it loads its data.
func TestSettingsOpensFromSidebar(t *testing.T) {
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if app.settingsOpen.Peek() {
		t.Fatal("the settings sheet is open before it was asked for")
	}
	if err := tt.Click("Library settings"); err != nil {
		t.Fatalf("click the settings button: %v", err)
	}
	tt.Frame()
	if !app.settingsOpen.Peek() {
		t.Fatal("the settings sheet did not open")
	}
	if !tt.HasText("Export metadata") {
		t.Fatalf("the opened sheet does not show its tabs; texts: %q", tt.Texts())
	}
	if app.storageLocation.Peek() == nil || app.cloudSettings.Peek() == nil {
		t.Fatalf("the sheet did not load its data: location %+v, cloud %+v",
			app.storageLocation.Peek(), app.cloudSettings.Peek())
	}
	if app.settingsTab.Peek() != "metadata" {
		t.Fatalf("tab %q, want metadata", app.settingsTab.Peek())
	}
}
