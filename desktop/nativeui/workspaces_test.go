package nativeui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/desktop/workspace"
)

// fakeWorkspace is the workspace the fake library watches: the Shoots folder,
// with a collection of its own and the counters a scan would report.
func fakeWorkspace() workspace.Workspace {
	scan := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	return workspace.Workspace{
		ID:           "ws-shoots",
		Name:         "Shoots",
		Path:         "/Users/person/Pictures/Shoots",
		CollectionID: "col-shoots",
		CreatedAt:    scan.Add(-7 * 24 * time.Hour),
		UpdatedAt:    scan,
		LastScanAt:   scan,
		Phase:        "idle",
		Files:        12,
		Missing:      1,
		Versions:     3,
	}
}

// newWorkspaceFake makes the fake library with one watched workspace: its
// collection is in the library summary, and one asset is in the collection,
// as the adapter would have it after a scan.
func newWorkspaceFake() *fakeAPI {
	fake := newFakeAPI()
	fake.workspaces = []workspace.Workspace{fakeWorkspace()}
	collection := localstore.Collection{ID: "col-shoots", Name: "Shoots (workspace)", Count: 1}
	fake.library.Collections = append(fake.library.Collections, collection)
	fake.collections = append(fake.collections, collection)
	fake.assets[0].Collections = append(fake.assets[0].Collections, collection)
	return fake
}

// workspaceTestApp mounts the window on a fake library and hands back the
// tester, with the workspaces loaded by the view's first frame.
func workspaceTestApp(t *testing.T, fake *fakeAPI) (*App, *ui.Tester) {
	t.Helper()
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)
	return app, tt
}

// openWorkspacesTab opens the settings sheet on its Workspaces tab.
func openWorkspacesTab(t *testing.T, app *App, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("Library settings"); err != nil {
		t.Fatalf("open the settings sheet: %v", err)
	}
	if err := tt.Click("Workspaces"); err != nil {
		t.Fatalf("open the workspaces tab: %v", err)
	}
	tt.Frame()
	if app.settingsTab.Peek() != "workspaces" {
		t.Fatalf("tab %q, want workspaces", app.settingsTab.Peek())
	}
}

// workspaceCalls returns the fake's recorded workspace calls with a prefix.
func workspaceCalls(fake *fakeAPI, prefix string) []string {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	var calls []string
	for _, call := range fake.workspaceCalls {
		if strings.HasPrefix(call, prefix) {
			calls = append(calls, call)
		}
	}
	return calls
}

// TestWorkspacesSettings lists a workspace in the settings tab, then pauses,
// rescans, opens and removes it. It also checks the view reads and writes no
// signals outside bindings and handlers.
func TestWorkspacesSettings(t *testing.T) {
	fake := newWorkspaceFake()
	app, tt := workspaceTestApp(t, fake)
	openWorkspacesTab(t, app, tt)

	for _, text := range []string{
		"Shoots",
		"/Users/person/Pictures/Shoots",
		"Watching for changes.",
		"12 files · 1 missing file · 3 versions",
		"Last scan 1 Dec 2026",
		"Open folder", "Rescan", "Pause", "Remove", "+ Add workspace",
	} {
		if !tt.HasText(text) {
			t.Fatalf("the workspaces tab does not show %q; texts: %q", text, tt.Texts())
		}
	}

	// Pausing records the call and the card follows the state the fake
	// returns, so the button becomes Resume.
	if err := tt.Click("Pause"); err != nil {
		t.Fatalf("pause the workspace: %v", err)
	}
	tt.Frame()
	if calls := workspaceCalls(fake, "paused:ws-shoots:"); len(calls) != 1 || calls[0] != "paused:ws-shoots:true" {
		t.Fatalf("pause calls %v, want [paused:ws-shoots:true]", calls)
	}
	list := app.workspaces.Peek()
	if len(list) != 1 || !list[0].Paused {
		t.Fatalf("workspaces %+v after the pause, want the only one paused", list)
	}
	if !tt.HasText("Paused: the folder is not checked until it resumes.") {
		t.Fatalf("the card does not show the paused state; texts: %q", tt.Texts())
	}
	if !tt.HasText("Resume") {
		t.Fatalf("the card does not offer Resume while paused; texts: %q", tt.Texts())
	}

	// Rescan and Open folder reach the data layer.
	if err := tt.Click("Rescan"); err != nil {
		t.Fatalf("rescan the workspace: %v", err)
	}
	tt.Frame()
	if calls := workspaceCalls(fake, "scan:"); len(calls) != 1 || calls[0] != "scan:ws-shoots" {
		t.Fatalf("scan calls %v, want [scan:ws-shoots]", calls)
	}
	if err := tt.Click("Open folder"); err != nil {
		t.Fatalf("open the workspace folder: %v", err)
	}
	tt.Frame()
	if calls := workspaceCalls(fake, "open:"); len(calls) != 1 || calls[0] != "open:ws-shoots" {
		t.Fatalf("open calls %v, want [open:ws-shoots]", calls)
	}

	// Removing asks first, then forgets the workspace and stops hiding its
	// collection, which stays in the library.
	if err := tt.Click("Remove"); err != nil {
		t.Fatalf("ask to remove the workspace: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Remove workspace?") {
		t.Fatalf("no remove confirmation; texts: %q", tt.Texts())
	}
	if err := tt.Click("Remove workspace"); err != nil {
		t.Fatalf("confirm the removal: %v", err)
	}
	tt.Frame()
	if calls := workspaceCalls(fake, "remove:"); len(calls) != 1 || calls[0] != "remove:ws-shoots" {
		t.Fatalf("remove calls %v, want [remove:ws-shoots]", calls)
	}
	if list := app.workspaces.Peek(); len(list) != 0 {
		t.Fatalf("workspaces %+v after the removal, want none", list)
	}
	if !tt.HasText("No workspaces yet") {
		t.Fatalf("no empty state after the removal; texts: %q", tt.Texts())
	}
	if !tt.HasText("Workspace removed") {
		t.Fatalf("no removal toast; texts: %q", tt.Texts())
	}
	if !tt.HasText("Shoots (workspace)") {
		t.Fatalf("the workspace's collection does not show under Collections again; texts: %q", tt.Texts())
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once outside a binding: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written outside handlers and Watch applies: %v", writes)
	}
}

// TestWorkspacesCreate creates a workspace from the seeded sheet: the data
// layer is called, the sheet closes, and the window shows the new workspace
// collection.
func TestWorkspacesCreate(t *testing.T) {
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	app.workspaceName.Set("Shoots")
	app.workspacePath.Set("/Users/person/Pictures/Shoots")
	app.workspaceDialogOpen.Set(true)
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	if !tt.HasText("New workspace") || !tt.HasText("/Users/person/Pictures/Shoots") {
		t.Fatalf("the new workspace sheet does not show; texts: %q", tt.Texts())
	}
	if err := tt.Click("Create workspace"); err != nil {
		t.Fatalf("create the workspace: %v", err)
	}
	tt.Frame()
	if calls := workspaceCalls(fake, "create:"); len(calls) != 1 || calls[0] != "create:Shoots" {
		t.Fatalf("create calls %v, want [create:Shoots]", calls)
	}
	if app.workspaceDialogOpen.Peek() {
		t.Fatal("the new workspace sheet stays open")
	}
	created := app.workspaces.Peek()
	if len(created) != 1 || created[0].Name != "Shoots" || created[0].Path != "/Users/person/Pictures/Shoots" {
		t.Fatalf("workspaces %+v after the creation, want Shoots", created)
	}
	if app.collection.Peek() != "col-ws-1" {
		t.Fatalf("collection filter %q, want col-ws-1", app.collection.Peek())
	}
	if title := app.pageTitle(); title != "Shoots" {
		t.Fatalf("page title %q, want Shoots", title)
	}
	if !tt.HasText("Workspace created; indexing started") {
		t.Fatalf("no creation toast; texts: %q", tt.Texts())
	}
}

// TestWorkspacesCreateNeedsFolder checks that the Create button stays off until
// both the name and the folder are set, and never opens a file dialog.
func TestWorkspacesCreateNeedsFolder(t *testing.T) {
	fake := newFakeAPI()
	app := NewApp(fake)
	app.syncLoads = true
	preloadThumbnails(app, fake)
	app.workspaceName.Set("Shoots")
	app.workspaceDialogOpen.Set(true)
	tt := ui.NewTester(app.View, 1440, 900)
	t.Cleanup(tt.Close)

	_ = tt.Click("Create workspace")
	tt.Frame()
	if !app.workspaceDialogOpen.Peek() {
		t.Fatal("the sheet closed without a folder")
	}
	if len(fake.workspaces) != 0 || len(workspaceCalls(fake, "create:")) != 0 {
		t.Fatalf("the data layer made a workspace without a folder: %+v", fake.workspaces)
	}

	// With both fields set the Create button works; the folder picker itself
	// is only opened by its own handler, never by the test.
	app.workspacePath.Set("/Users/person/Pictures/Shoots")
	tt.Frame()
	if err := tt.Click("Create workspace"); err != nil {
		t.Fatalf("the sheet does not offer Create once name and folder are set: %v", err)
	}
	tt.Frame()
	if calls := workspaceCalls(fake, "create:"); len(calls) != 1 || calls[0] != "create:Shoots" {
		t.Fatalf("create calls %v, want [create:Shoots]", calls)
	}
}

// TestWorkspacesSidebar shows the workspace in the sidebar, filters the
// library to its collection, and opens the new workspace sheet.
func TestWorkspacesSidebar(t *testing.T) {
	fake := newWorkspaceFake()
	app, tt := workspaceTestApp(t, fake)

	if !tt.HasExactText("Shoots") {
		t.Fatalf("the sidebar does not show the workspace; texts: %q", tt.Texts())
	}
	if !tt.HasText("New workspace") {
		t.Fatalf("the sidebar does not offer a new workspace; texts: %q", tt.Texts())
	}
	// The workspace's collection hides from the Collections section, so its
	// files show once.
	if tt.HasText("Shoots (workspace)") {
		t.Fatalf("the workspace collection shows twice; texts: %q", tt.Texts())
	}

	if err := tt.Click("Shoots"); err != nil {
		t.Fatalf("open the workspace: %v", err)
	}
	tt.Frame()
	if app.collection.Peek() != "col-shoots" {
		t.Fatalf("collection filter %q, want col-shoots", app.collection.Peek())
	}
	if app.nav.Peek() != "workspace:ws-shoots" {
		t.Fatalf("sidebar choice %q, want workspace:ws-shoots", app.nav.Peek())
	}
	if app.page.Peek().Total != 1 {
		t.Fatalf("page total %d, want the workspace's one asset", app.page.Peek().Total)
	}
	if !tt.HasText("Mountain dawn") {
		t.Fatalf("the workspace's asset is not listed; texts: %q", tt.Texts())
	}

	if err := tt.Click("New workspace"); err != nil {
		t.Fatalf("open the new workspace sheet: %v", err)
	}
	tt.Frame()
	if !app.workspaceDialogOpen.Peek() {
		t.Fatal("the new workspace sheet did not open")
	}
	if !tt.HasText("Choose folder…") {
		t.Fatalf("the sheet does not offer the folder picker; texts: %q", tt.Texts())
	}
}

// TestWorkspacesPoll checks that the settings tab polls the list while it
// shows, updates the counts, and stops polling when the sheet closes.
func TestWorkspacesPoll(t *testing.T) {
	fake := newWorkspaceFake()
	app, tt := workspaceTestApp(t, fake)
	openWorkspacesTab(t, app, tt)

	before := len(workspaceCalls(fake, "list"))
	if _, ok := tt.NextTimer(); !ok {
		t.Fatalf("no workspace poll timer armed: %v", tt.Timers())
	}
	// A change the watcher makes shows on the next poll.
	fake.mu.Lock()
	fake.workspaces[0].Files = 13
	fake.mu.Unlock()
	tt.Advance(workspacePollInterval)
	if calls := len(workspaceCalls(fake, "list")); calls <= before {
		t.Errorf("the list was not polled: %d calls, was %d", calls, before)
	}
	if !tt.HasText("13 files") {
		t.Fatalf("the polled counts did not show; texts: %q", tt.Texts())
	}

	// Closing the sheet stops the poll.
	if err := tt.Click("Done"); err != nil {
		t.Fatalf("close the settings sheet: %v", err)
	}
	tt.Frame()
	if app.settingsOpen.Peek() {
		t.Fatal("the settings sheet did not close")
	}
	closed := len(workspaceCalls(fake, "list"))
	tt.Advance(2 * workspacePollInterval)
	if calls := len(workspaceCalls(fake, "list")); calls != closed {
		t.Errorf("the list was polled after the sheet closed: %d calls, was %d", calls, closed)
	}
}

// TestWorkspacesEmptyState checks the explanation offered when no folder is
// watched yet and that its button opens the sheet.
func TestWorkspacesEmptyState(t *testing.T) {
	fake := newFakeAPI()
	app, tt := workspaceTestApp(t, fake)
	openWorkspacesTab(t, app, tt)

	if !tt.HasText("No workspaces yet") {
		t.Fatalf("no empty state; texts: %q", tt.Texts())
	}
	if err := tt.Click("+ Add workspace"); err != nil {
		t.Fatalf("open the new workspace sheet: %v", err)
	}
	tt.Frame()
	if !app.workspaceDialogOpen.Peek() {
		t.Fatal("the new workspace sheet did not open")
	}
}

// TestWorkspacesProgress shows the importing state, its byte progress and the
// last error of a scan.
func TestWorkspacesProgress(t *testing.T) {
	fake := newFakeAPI()
	target := fakeWorkspace()
	target.Phase = "importing"
	target.Importing = "2026/shoot-01.jpg"
	target.ImportDone = 1 << 20
	target.ImportTotal = 2 << 20
	target.LastError = "permission denied; retrying"
	fake.workspaces = []workspace.Workspace{target}
	app, tt := workspaceTestApp(t, fake)
	openWorkspacesTab(t, app, tt)

	for _, text := range []string{
		"Importing 2026/shoot-01.jpg…",
		"1.0 MB of 2.0 MB imported",
		"Last error: permission denied; retrying",
	} {
		if !tt.HasText(text) {
			t.Fatalf("the importing card does not show %q; texts: %q", text, tt.Texts())
		}
	}
}
