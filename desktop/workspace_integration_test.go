package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/desktop/workspace"
)

// The workspace tests run against the real desktop service: a real SQLite
// catalog and Perkeep blob store on a private data directory, and the real
// polling watcher with a short interval. They only touch temporary
// directories, through the same AXIOMDAM_DESKTOP_DATA_DIR and
// AXIOMDAM_WORKSPACE_POLL_MS overrides the app itself uses.

const (
	// workspaceTestPollMS keeps the watcher fast; the app's minimum override
	// is 10 ms.
	workspaceTestPollMS = "20"
	// workspaceTestTimeout bounds every wait for the watcher.
	workspaceTestTimeout = 60 * time.Second
)

// workspaceTestEnv is a desktop service on a private library plus the native
// data adapter the window runs on.
type workspaceTestEnv struct {
	t       *testing.T
	service *DesktopService
	api     *desktopAPI
	ctx     context.Context
	closed  bool
}

// newWorkspaceTestEnv opens a service whose library lives under a temporary
// data directory, the way the executable runs.
func newWorkspaceTestEnv(t *testing.T) *workspaceTestEnv {
	t.Helper()
	t.Setenv("AXIOMDAM_DESKTOP_DATA_DIR", filepath.Join(t.TempDir(), "library"))
	t.Setenv("AXIOMDAM_WORKSPACE_POLL_MS", workspaceTestPollMS)
	service, err := NewDesktopService()
	if err != nil {
		t.Fatalf("open the desktop service: %v", err)
	}
	return newWorkspaceTestEnvForService(t, service)
}

// newWorkspaceMigrationTestEnv opens a service on the default storage location
// inside a private home directory, so that a storage migration is allowed
// (the environment override forbids it).
func newWorkspaceMigrationTestEnv(t *testing.T) *workspaceTestEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("AXIOMDAM_DESKTOP_DATA_DIR", "")
	t.Setenv("AXIOMDAM_WORKSPACE_POLL_MS", workspaceTestPollMS)
	service, err := NewDesktopService()
	if err != nil {
		t.Fatalf("open the desktop service: %v", err)
	}
	return newWorkspaceTestEnvForService(t, service)
}

func newWorkspaceTestEnvForService(t *testing.T, service *DesktopService) *workspaceTestEnv {
	t.Helper()
	service.minFreeBytes = 0
	service.capacitySource = testDesktopCapacitySource
	env := &workspaceTestEnv{t: t, service: service, api: newDesktopAPI(service), ctx: context.Background()}
	t.Cleanup(func() {
		if err := env.close(); err != nil {
			t.Errorf("close the desktop service: %v", err)
		}
	})
	return env
}

// close shuts the service down once and before the test's cleanup does.
func (env *workspaceTestEnv) close() error {
	if env.closed {
		return nil
	}
	env.closed = true
	return env.service.shutdown()
}

// manager returns the running workspace manager.
func (env *workspaceTestEnv) manager() *workspace.Manager {
	env.t.Helper()
	manager := env.service.workspaceManager()
	if manager == nil {
		env.t.Fatal("the workspace watcher is not running")
	}
	return manager
}

// tryWorkspace is workspace without failing the test, for wait conditions.
func (env *workspaceTestEnv) tryWorkspace(id string) workspace.Workspace {
	manager := env.service.workspaceManager()
	if manager == nil {
		return workspace.Workspace{}
	}
	bound, _ := manager.Get(id)
	return bound
}

// workspace returns one workspace and fails the test when it is not there.
func (env *workspaceTestEnv) workspace(id string) workspace.Workspace {
	env.t.Helper()
	bound, ok := env.manager().Get(id)
	if !ok {
		env.t.Fatalf("workspace %s is not registered", id)
	}
	return bound
}

// tryEntries maps the tracked files of a workspace by relative path, or nil
// when the workspace is temporarily unavailable.
func (env *workspaceTestEnv) tryEntries(id string) map[string]workspace.Entry {
	manager := env.service.workspaceManager()
	if manager == nil {
		return nil
	}
	entries, err := manager.Entries(id)
	if err != nil {
		return nil
	}
	return entriesByPath(entries)
}

// entries returns the tracked files of a workspace by relative path.
func (env *workspaceTestEnv) entries(id string) map[string]workspace.Entry {
	env.t.Helper()
	entries, err := env.manager().Entries(id)
	if err != nil {
		env.t.Fatalf("read the files of workspace %s: %v", id, err)
	}
	return entriesByPath(entries)
}

func entriesByPath(entries []workspace.Entry) map[string]workspace.Entry {
	byPath := make(map[string]workspace.Entry, len(entries))
	for _, entry := range entries {
		byPath[entry.Path] = entry
	}
	return byPath
}

// wait polls condition until it holds or the test deadline passes. The
// watcher itself polls, so this waits for observations instead of sleeping a
// fixed time and hoping.
func (env *workspaceTestEnv) wait(what string, condition func() bool) {
	env.t.Helper()
	env.waitWithin(workspaceTestTimeout, what, condition)
}

// waitWithin is wait with an explicit deadline, for the large-file test.
func (env *workspaceTestEnv) waitWithin(timeout time.Duration, what string, condition func() bool) {
	env.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if condition() {
			return
		}
		if time.Now().After(deadline) {
			env.t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitWorkspace waits for a condition on one workspace and returns its state.
func (env *workspaceTestEnv) waitWorkspace(what, id string, condition func(workspace.Workspace) bool) workspace.Workspace {
	env.t.Helper()
	var latest workspace.Workspace
	env.wait(what, func() bool {
		bound := env.tryWorkspace(id)
		if bound.ID == "" {
			return false
		}
		latest = bound
		return condition(bound)
	})
	return latest
}

// total returns how many assets a library filter matches.
func (env *workspaceTestEnv) total(filter localstore.Filter) int {
	env.t.Helper()
	page, err := env.api.ListAssets(env.ctx, filter)
	if err != nil {
		env.t.Fatalf("list assets: %v", err)
	}
	return page.Total
}

// tryTotal is total for wait conditions.
func (env *workspaceTestEnv) tryTotal(filter localstore.Filter) int {
	page, err := env.api.ListAssets(env.ctx, filter)
	if err != nil {
		return -1
	}
	return page.Total
}

// collectionName reports the name of a library collection.
func (env *workspaceTestEnv) collectionName(id string) string {
	env.t.Helper()
	library, err := env.api.Library(env.ctx)
	if err != nil {
		env.t.Fatalf("read the library: %v", err)
	}
	for _, collection := range library.Collections {
		if collection.ID == id {
			return collection.Name
		}
	}
	env.t.Fatalf("collection %s is not in the library", id)
	return ""
}

// versions lists the versions of an asset, newest first.
func (env *workspaceTestEnv) versions(assetID string) []localstore.Version {
	env.t.Helper()
	versions, err := env.api.Versions(env.ctx, assetID)
	if err != nil {
		env.t.Fatalf("read the versions of asset %s: %v", assetID, err)
	}
	return versions
}

// tryVersions is versions for wait conditions.
func (env *workspaceTestEnv) tryVersions(assetID string) []localstore.Version {
	versions, err := env.api.Versions(env.ctx, assetID)
	if err != nil {
		return nil
	}
	return versions
}

// readVersion reads the original bytes of a version through the adapter.
func (env *workspaceTestEnv) readVersion(version localstore.Version) []byte {
	env.t.Helper()
	reader, err := env.api.OpenOriginal(env.ctx, version)
	if err != nil {
		env.t.Fatalf("open original of version %s: %v", version.ID, err)
	}
	content, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil {
		env.t.Fatalf("read original of version %s: %v %v", version.ID, readErr, closeErr)
	}
	return content
}

// writeWorkspaceFile writes or replaces a file in a workspace directory.
func writeWorkspaceFile(t *testing.T, directory, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatalf("write workspace file %s: %v", path, err)
	}
	return path
}

// sha256Hex is the content hash the watcher records for a file.
func sha256Hex(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// assetHasCollection reports whether an asset carries a collection.
func assetHasCollection(asset localstore.Asset, collectionID string) bool {
	for _, collection := range asset.Collections {
		if collection.ID == collectionID {
			return true
		}
	}
	return false
}

// removeFile removes a file from a test workspace.
func removeFile(path string) error {
	return os.Remove(path)
}

// isWorkspaceNotFound reports an error that wraps workspace.ErrNotFound.
func isWorkspaceNotFound(err error) bool {
	return errors.Is(err, workspace.ErrNotFound)
}

// waitChanges reports how many additions, updates and removals the listener
// recorded for one workspace.
func (env *workspaceTestEnv) waitChangeTotals(workspaceID string, changes *changeLog, added, updated, removed int) {
	env.t.Helper()
	env.wait("the watcher to report the changes of the workspace", func() bool {
		gotAdded, gotUpdated, gotRemoved := changes.totals(workspaceID)
		return gotAdded >= added && gotUpdated >= updated && gotRemoved >= removed
	})
}

// changeLog is a thread-safe record of the changes the window listener
// receives from the watcher goroutine.
type changeLog struct {
	mu      sync.Mutex
	changes []workspace.Change
}

func (log *changeLog) add(change workspace.Change) {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.changes = append(log.changes, change)
}

func (log *changeLog) totals(workspaceID string) (added, updated, removed int) {
	log.mu.Lock()
	defer log.mu.Unlock()
	for _, change := range log.changes {
		if change.WorkspaceID != workspaceID {
			continue
		}
		added += change.Added
		updated += change.Updated
		removed += change.Removed
	}
	return added, updated, removed
}

func (log *changeLog) all() []workspace.Change {
	log.mu.Lock()
	defer log.mu.Unlock()
	return append([]workspace.Change(nil), log.changes...)
}

// TestWorkspaceIntegration drives the whole feature through the desktop
// service: a workspace is created, its files are imported into its collection,
// a content change becomes a new version, a touch does not, a deletion only
// marks the file missing, and pause/resume works.
func TestWorkspaceIntegration(t *testing.T) {
	env := newWorkspaceTestEnv(t)
	ctx := env.ctx
	workspaceDirectory := t.TempDir()

	var changes changeLog
	env.service.setWorkspaceListener(changes.add)

	// A library collection already uses the workspace name: the workspace must
	// still get its own collection under a unique name.
	existing, err := env.api.CreateCollection(ctx, "Shoots")
	if err != nil {
		t.Fatalf("create the pre-existing collection: %v", err)
	}

	alphaContent := []byte("alpha: original\n")
	betaContent := []byte("beta: original\n")
	alphaPath := writeWorkspaceFile(t, workspaceDirectory, "alpha.txt", alphaContent)
	betaPath := writeWorkspaceFile(t, workspaceDirectory, "beta.txt", betaContent)

	created, err := env.api.CreateWorkspace(ctx, "Shoots", workspaceDirectory)
	if err != nil {
		t.Fatalf("create the workspace: %v", err)
	}
	if created.Name != "Shoots" || created.Path != workspaceDirectory || created.CollectionID == "" {
		t.Fatalf("unexpected workspace: %+v", created)
	}
	if created.CollectionID == existing.ID {
		t.Fatalf("the workspace reused collection %s of the same name", existing.ID)
	}
	if name := env.collectionName(created.CollectionID); name != "Shoots (workspace)" {
		t.Fatalf("workspace collection name = %q, want %q", name, "Shoots (workspace)")
	}

	// The initial scan catches the files that were already there.
	env.wait("the two workspace files to be indexed", func() bool {
		entries := env.tryEntries(created.ID)
		bound := env.tryWorkspace(created.ID)
		return len(entries) == 2 &&
			entries["alpha.txt"].SHA256 == sha256Hex(alphaContent) &&
			entries["beta.txt"].SHA256 == sha256Hex(betaContent) &&
			bound.Files == 2 &&
			env.tryTotal(localstore.Filter{Collection: created.CollectionID}) == 2
	})
	library, err := env.api.ListAssets(ctx, localstore.Filter{Collection: created.CollectionID, Limit: 100})
	if err != nil {
		t.Fatalf("list the workspace collection: %v", err)
	}
	for _, asset := range library.Items {
		if !assetHasCollection(asset, created.CollectionID) {
			t.Fatalf("asset %s does not list collection %s", asset.ID, created.CollectionID)
		}
	}
	entries := env.entries(created.ID)
	alpha, beta := entries["alpha.txt"], entries["beta.txt"]
	if alpha.AssetID == "" || beta.AssetID == "" || alpha.AssetID == beta.AssetID {
		t.Fatalf("the two files did not map to distinct assets: %+v", entries)
	}
	if alpha.Size != int64(len(alphaContent)) || alpha.Missing {
		t.Fatalf("unexpected alpha entry: %+v", alpha)
	}
	env.waitChangeTotals(created.ID, &changes, 2, 0, 0)
	for _, change := range changes.all() {
		if change.WorkspaceID == created.ID && change.Name != "Shoots" {
			t.Fatalf("change reports name %q, want %q", change.Name, "Shoots")
		}
	}

	// A changed file becomes a new version of the same asset, and only when
	// the content hash changed.
	modifiedContent := []byte("alpha: second version, and longer\n")
	writeWorkspaceFile(t, workspaceDirectory, "alpha.txt", modifiedContent)
	env.wait("the modified file to be imported as a new version", func() bool {
		entries := env.tryEntries(created.ID)
		bound := env.tryWorkspace(created.ID)
		return entries["alpha.txt"].SHA256 == sha256Hex(modifiedContent) &&
			bound.Versions >= 1 &&
			len(env.tryVersions(alpha.AssetID)) == 2
	})
	modifiedEntries := env.entries(created.ID)
	if modifiedEntries["alpha.txt"].ModTime == alpha.ModTime {
		t.Fatalf("the modified file kept its old timestamp: %+v", modifiedEntries["alpha.txt"])
	}
	versions := env.versions(alpha.AssetID)
	if versions[0].Number != 2 {
		t.Fatalf("newest version number = %d, want 2", versions[0].Number)
	}
	asset, err := env.api.GetAsset(ctx, alpha.AssetID)
	if err != nil {
		t.Fatalf("read the modified asset: %v", err)
	}
	if asset.CurrentVersion.Number != 2 || asset.CurrentVersion.Size != int64(len(modifiedContent)) {
		t.Fatalf("modified asset current version = %+v", asset.CurrentVersion)
	}
	if content := env.readVersion(asset.CurrentVersion); !bytes.Equal(content, modifiedContent) {
		t.Fatalf("current version content = %q, want %q", content, modifiedContent)
	}
	if betaVersions := env.versions(beta.AssetID); len(betaVersions) != 1 {
		t.Fatalf("changing one file versioned the other one too: %d versions", len(betaVersions))
	}

	// A touch (new size/mtime, same content) must only record the new
	// timestamp: no version, no importer.
	touch := time.Now().Add(time.Hour)
	if err := os.Chtimes(alphaPath, touch, touch); err != nil {
		t.Fatalf("touch the changed file: %v", err)
	}
	touchedSHA := modifiedEntries["alpha.txt"].SHA256
	env.wait("the touched timestamp to be recorded", func() bool {
		entry := env.tryEntries(created.ID)["alpha.txt"]
		return entry.ModTime != modifiedEntries["alpha.txt"].ModTime && entry.SHA256 == touchedSHA
	})
	if touchedVersions := env.versions(alpha.AssetID); len(touchedVersions) != 2 {
		t.Fatalf("a touch created a version: %d versions", len(touchedVersions))
	}

	// Editing the file back to the bytes of its first version makes that
	// version current again: no third version is created, and the library
	// shows the old bytes while the workspace tracks the reverted file.
	writeWorkspaceFile(t, workspaceDirectory, "alpha.txt", alphaContent)
	env.wait("the file reverted to its first version to settle", func() bool {
		entries := env.tryEntries(created.ID)
		bound := env.tryWorkspace(created.ID)
		return entries["alpha.txt"].SHA256 == sha256Hex(alphaContent) &&
			bound.Phase == "idle" &&
			bound.Versions >= 2
	})
	reverted, err := env.api.GetAsset(ctx, alpha.AssetID)
	if err != nil {
		t.Fatalf("read the reverted asset: %v", err)
	}
	if revertedVersions := env.versions(alpha.AssetID); len(revertedVersions) != 2 {
		t.Fatalf("reverting the file created a version: %d versions", len(revertedVersions))
	}
	if reverted.CurrentVersion.Number != 1 {
		t.Fatalf("current version after the revert = %d, want 1", reverted.CurrentVersion.Number)
	}
	if content := env.readVersion(reverted.CurrentVersion); !bytes.Equal(content, alphaContent) {
		t.Fatalf("current version content after the revert = %q, want %q", content, alphaContent)
	}
	if entry := env.entries(created.ID)["alpha.txt"]; entry.SHA256 != sha256Hex(alphaContent) {
		t.Fatalf("workspace entry hash after the revert = %s, want %s of version 1",
			entry.SHA256, sha256Hex(alphaContent))
	}

	// A vanished file is only marked missing: its asset stays in the library.
	if err := os.Remove(betaPath); err != nil {
		t.Fatalf("remove the file: %v", err)
	}
	env.wait("the removed file to be marked missing", func() bool {
		entry, ok := env.tryEntries(created.ID)["beta.txt"]
		return ok && entry.Missing
	})
	missing := env.waitWorkspace("the workspace to count the missing file", created.ID, func(bound workspace.Workspace) bool {
		return bound.Missing >= 1
	})
	if missing.Missing != 1 {
		t.Fatalf("workspace Missing = %d, want 1", missing.Missing)
	}
	kept, err := env.api.GetAsset(ctx, beta.AssetID)
	if err != nil {
		t.Fatalf("the asset of the removed file left the library: %v", err)
	}
	if kept.DeletedAt != nil {
		t.Fatalf("the asset of the removed file was trashed: %+v", kept.DeletedAt)
	}

	// A new file is imported into the same collection.
	gammaContent := []byte("gamma: added later\n")
	writeWorkspaceFile(t, workspaceDirectory, "gamma.txt", gammaContent)
	env.wait("the newly added file to be indexed", func() bool {
		entries := env.tryEntries(created.ID)
		return len(entries) == 3 &&
			entries["gamma.txt"].SHA256 == sha256Hex(gammaContent) &&
			env.tryTotal(localstore.Filter{Collection: created.CollectionID}) == 3
	})

	// Pausing stops detection; resuming catches up.
	paused, err := env.api.SetWorkspacePaused(ctx, created.ID, true)
	if err != nil {
		t.Fatalf("pause the workspace: %v", err)
	}
	if !paused.Paused {
		t.Fatalf("SetWorkspacePaused(true) did not pause: %+v", paused)
	}
	deltaContent := []byte("delta: written while paused\n")
	writeWorkspaceFile(t, workspaceDirectory, "delta.txt", deltaContent)
	// Observe for several poll intervals that the paused watcher stays quiet.
	quietUntil := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(quietUntil) {
		if entries := env.tryEntries(created.ID); len(entries) != 3 {
			t.Fatalf("a paused workspace indexed a new file: %+v", entries)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if total := env.tryTotal(localstore.Filter{Collection: created.CollectionID}); total != 3 {
		t.Fatalf("a paused workspace imported an asset: collection has %d assets", total)
	}
	resumed, err := env.api.SetWorkspacePaused(ctx, created.ID, false)
	if err != nil {
		t.Fatalf("resume the workspace: %v", err)
	}
	if resumed.Paused {
		t.Fatalf("SetWorkspacePaused(false) left the workspace paused")
	}
	env.wait("the file written while paused to be indexed after resuming", func() bool {
		entries := env.tryEntries(created.ID)
		return len(entries) == 4 &&
			entries["delta.txt"].SHA256 == sha256Hex(deltaContent) &&
			env.tryTotal(localstore.Filter{Collection: created.CollectionID}) == 4
	})

	// The window listener must have heard about updates and removals too.
	env.waitChangeTotals(created.ID, &changes, 3, 1, 1)

	if err := env.close(); err != nil {
		t.Fatalf("close the desktop service: %v", err)
	}
}

// TestWorkspaceStorageMigrationKeepsWatcher checks that a storage migration
// stops the watcher around the copy and starts it again on the new library,
// and that a rejected migration restarts it on the old one.
func TestWorkspaceStorageMigrationKeepsWatcher(t *testing.T) {
	env := newWorkspaceMigrationTestEnv(t)
	ctx := env.ctx
	workspaceDirectory := t.TempDir()
	firstContent := []byte("before the migration\n")
	writeWorkspaceFile(t, workspaceDirectory, "first.txt", firstContent)

	created, err := env.api.CreateWorkspace(ctx, "Migration", workspaceDirectory)
	if err != nil {
		t.Fatalf("create the workspace: %v", err)
	}
	env.wait("the workspace file to be indexed", func() bool {
		entries := env.tryEntries(created.ID)
		return entries["first.txt"].SHA256 == sha256Hex(firstContent)
	})

	destination := filepath.Join(t.TempDir(), "relocated library")
	location, err := env.api.MigrateStorage(ctx, destination)
	if err != nil {
		t.Fatalf("migrate the storage: %v", err)
	}
	expected, err := canonicalStoragePath(destination)
	if err != nil {
		t.Fatal(err)
	}
	if location.Directory != expected || location.PreviousDirectory == "" {
		t.Fatalf("migration reported location %+v, want directory %q", location, expected)
	}
	if env.service.workspaceManager() == nil {
		t.Fatal("the workspace watcher was not restarted after the migration")
	}
	listed, err := env.api.ListWorkspaces(ctx)
	if err != nil {
		t.Fatalf("list the workspaces after the migration: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != created.ID {
		t.Fatalf("the migrated library lost the workspace: %+v", listed)
	}

	// The restarted watcher scans the new library and reports changes there:
	// a file added after the migration is imported into the migrated catalog.
	secondContent := []byte("after the migration\n")
	writeWorkspaceFile(t, workspaceDirectory, "second.txt", secondContent)
	env.wait("the file added after the migration to be indexed", func() bool {
		entries := env.tryEntries(created.ID)
		return entries["second.txt"].SHA256 == sha256Hex(secondContent) &&
			env.tryTotal(localstore.Filter{Collection: created.CollectionID}) == 2
	})

	// A rejected migration leaves the library where it was and still restarts
	// the watcher.
	nonEmpty := filepath.Join(t.TempDir(), "not empty")
	if err := os.MkdirAll(nonEmpty, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := env.api.MigrateStorage(ctx, nonEmpty); err == nil {
		t.Fatal("the migration into a non-empty directory was accepted")
	}
	if env.service.workspaceManager() == nil {
		t.Fatal("the workspace watcher was not restarted after the rejected migration")
	}
	thirdContent := []byte("after the rejected migration\n")
	writeWorkspaceFile(t, workspaceDirectory, "third.txt", thirdContent)
	env.wait("the file added after the rejected migration to be indexed", func() bool {
		entries := env.tryEntries(created.ID)
		return entries["third.txt"].SHA256 == sha256Hex(thirdContent) &&
			env.tryTotal(localstore.Filter{Collection: created.CollectionID}) == 3
	})

	if err := env.close(); err != nil {
		t.Fatalf("close the desktop service: %v", err)
	}
}

// TestWorkspaceCollectionName checks the unique collection names the factory
// derives for a workspace, including the catalog's 100 character limit.
func TestWorkspaceCollectionName(t *testing.T) {
	cases := []struct {
		name    string
		attempt int
		want    string
	}{
		{name: "Shoots", attempt: 0, want: "Shoots"},
		{name: "Shoots", attempt: 1, want: "Shoots (workspace)"},
		{name: "Shoots", attempt: 2, want: "Shoots (workspace 2)"},
		{name: "  Shoots  ", attempt: 0, want: "Shoots"},
	}
	for _, test := range cases {
		if got := workspaceCollectionName(test.name, test.attempt); got != test.want {
			t.Fatalf("workspaceCollectionName(%q, %d) = %q, want %q", test.name, test.attempt, got, test.want)
		}
	}
	long := ""
	for len([]rune(long)) < 100 {
		long += "long"
	}
	for attempt := 0; attempt < 3; attempt++ {
		got := []rune(workspaceCollectionName(long, attempt))
		if len(got) > 100 {
			t.Fatalf("workspaceCollectionName(100 runes, %d) is %d runes: %q", attempt, len(got), string(got))
		}
		if len(got) == 0 {
			t.Fatalf("workspaceCollectionName(100 runes, %d) is empty", attempt)
		}
	}
}

// TestWorkspacePollInterval checks the AXIOMDAM_WORKSPACE_POLL_MS override
// that keeps the watcher fast in tests and development.
func TestWorkspacePollInterval(t *testing.T) {
	t.Setenv("AXIOMDAM_WORKSPACE_POLL_MS", "")
	if got := workspacePollInterval(); got != workspace.DefaultPollInterval {
		t.Fatalf("unset poll interval = %s, want the default %s", got, workspace.DefaultPollInterval)
	}
	cases := []struct {
		value string
		want  time.Duration
	}{
		{"10", 10 * time.Millisecond},
		{" 250 ", 250 * time.Millisecond},
		{"60000", time.Minute},
		{"9", workspace.DefaultPollInterval},
		{"60001", workspace.DefaultPollInterval},
		{"not a number", workspace.DefaultPollInterval},
	}
	for _, test := range cases {
		t.Setenv("AXIOMDAM_WORKSPACE_POLL_MS", test.value)
		if got := workspacePollInterval(); got != test.want {
			t.Fatalf("poll interval override %q = %s, want %s", test.value, got, test.want)
		}
	}
}

// TestWorkspaceCorruptStorageKeepsLibraryAvailable checks that a corrupt
// workspace store disables only the workspace feature: the library still
// opens, the workspace calls explain the unusable store, and the corrupt file
// is left in place for the user to recover.
func TestWorkspaceCorruptStorageKeepsLibraryAvailable(t *testing.T) {
	dataDirectory := filepath.Join(t.TempDir(), "library")
	storageDirectory := filepath.Join(dataDirectory, "workspaces")
	if err := os.MkdirAll(storageDirectory, 0700); err != nil {
		t.Fatalf("create the workspace storage directory: %v", err)
	}
	corrupt := []byte("{ this is not the workspace store }")
	recordPath := filepath.Join(storageDirectory, "workspaces.json")
	if err := os.WriteFile(recordPath, corrupt, 0600); err != nil {
		t.Fatalf("write the corrupt workspace store: %v", err)
	}

	t.Setenv("AXIOMDAM_DESKTOP_DATA_DIR", dataDirectory)
	t.Setenv("AXIOMDAM_WORKSPACE_POLL_MS", workspaceTestPollMS)
	service, err := NewDesktopService()
	if err != nil {
		t.Fatalf("a corrupt workspace store kept the library from opening: %v", err)
	}
	env := newWorkspaceTestEnvForService(t, service)
	if manager := service.workspaceManager(); manager != nil {
		t.Fatal("a corrupt workspace store still started a workspace manager")
	}

	// The library works without the workspace feature.
	if _, err := env.api.Library(env.ctx); err != nil {
		t.Fatalf("the library is unusable without workspaces: %v", err)
	}

	// Every workspace call reports the unusable store instead of panicking or
	// pretending there are no workspaces.
	listed, err := env.api.ListWorkspaces(env.ctx)
	if err == nil {
		t.Fatalf("ListWorkspaces succeeded without a workspace manager: %+v", listed)
	}
	for _, want := range []string{"workspace storage", "workspaces.json"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("ListWorkspaces error %q does not name %q", err, want)
		}
	}
	if _, err := env.api.CreateWorkspace(env.ctx, "Unavailable", t.TempDir()); err == nil {
		t.Fatal("CreateWorkspace succeeded without a workspace manager")
	}
	if _, err := env.api.SetWorkspacePaused(env.ctx, "missing", true); err == nil {
		t.Fatal("SetWorkspacePaused succeeded without a workspace manager")
	}

	// The corrupt store is kept for recovery, byte for byte.
	kept, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("the corrupt workspace store was removed: %v", err)
	}
	if !bytes.Equal(kept, corrupt) {
		t.Fatalf("the corrupt workspace store was rewritten: %q", kept)
	}

	// The service still shuts down cleanly.
	if err := env.close(); err != nil {
		t.Fatalf("shutdown with a corrupt workspace store: %v", err)
	}
}
