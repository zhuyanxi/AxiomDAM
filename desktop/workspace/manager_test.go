package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The tests drive the manager two ways:
//
//   - most of them create a manager with a one-hour poll interval and call
//     poll, which asks for a scan and waits for its completion hook. That
//     makes a "poll" a deterministic step instead of a race against a timer,
//     so debouncing, versioning and missing files are tested without sleeps;
//   - the tests that are about polling itself (retry backoff, Close, progress)
//     use the normal short interval and wait for conditions with a deadline.

// importCall records one call of the fake importer.
type importCall struct {
	path         string
	collectionID string
	versionOf    string
}

// fakeLibrary stands in for the catalogue and blob store: it hashes the file,
// reports a result, and can fail or hold an import on demand.
type fakeLibrary struct {
	mu                  sync.Mutex
	calls               []importCall
	recordedCollections []string
	collectionErr       error
	nextAsset           int
	nextCollection      int
	failures            map[string]error
	failOnce            map[string]error
	holdImport          bool
	started             chan struct{}
	release             chan struct{}
}

func newFakeLibrary() *fakeLibrary {
	return &fakeLibrary{
		failures: make(map[string]error),
		failOnce: make(map[string]error),
	}
}

// createCollection records the requested name and returns a stable id.
func (library *fakeLibrary) createCollection(ctx context.Context, name string) (string, error) {
	library.mu.Lock()
	defer library.mu.Unlock()
	library.recordedCollections = append(library.recordedCollections, name)
	if library.collectionErr != nil {
		return "", library.collectionErr
	}
	library.nextCollection++
	return fmt.Sprintf("collection-%d", library.nextCollection), nil
}

// importFile hashes the file like the real importer does and records the call.
func (library *fakeLibrary) importFile(ctx context.Context, path, collectionID, versionOf string, progress func(done, total int64)) (ImportResult, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return ImportResult{}, err
	}
	library.mu.Lock()
	library.calls = append(library.calls, importCall{path: path, collectionID: collectionID, versionOf: versionOf})
	failOnce := library.failOnce[path]
	delete(library.failOnce, path)
	failure := library.failures[path]
	hold := library.holdImport
	started := library.started
	release := library.release
	library.mu.Unlock()
	if failOnce != nil {
		return ImportResult{}, failOnce
	}
	if failure != nil {
		return ImportResult{}, failure
	}
	size := int64(len(content))
	if progress != nil {
		progress(size/4, size)
	}
	if hold {
		if started != nil {
			select {
			case started <- struct{}{}:
			default:
			}
		}
		select {
		case <-ctx.Done():
			return ImportResult{}, ctx.Err()
		case <-release:
		}
	}
	if err := ctx.Err(); err != nil {
		return ImportResult{}, err
	}
	digest := sha256.Sum256(content)
	library.mu.Lock()
	assetID := versionOf
	if assetID == "" {
		library.nextAsset++
		assetID = fmt.Sprintf("asset-%d", library.nextAsset)
	}
	library.mu.Unlock()
	if progress != nil {
		progress(size, size)
	}
	return ImportResult{
		AssetID: assetID,
		SHA256:  hex.EncodeToString(digest[:]),
		Size:    size,
	}, nil
}

func (library *fakeLibrary) importCalls() []importCall {
	library.mu.Lock()
	defer library.mu.Unlock()
	calls := make([]importCall, len(library.calls))
	copy(calls, library.calls)
	return calls
}

func (library *fakeLibrary) importCount() int {
	library.mu.Lock()
	defer library.mu.Unlock()
	return len(library.calls)
}

func (library *fakeLibrary) collectionCount() int {
	library.mu.Lock()
	defer library.mu.Unlock()
	return len(library.recordedCollections)
}

func (library *fakeLibrary) collectionNames() []string {
	library.mu.Lock()
	defer library.mu.Unlock()
	names := make([]string, len(library.recordedCollections))
	copy(names, library.recordedCollections)
	return names
}

func (library *fakeLibrary) failNextImport(path string, err error) {
	library.mu.Lock()
	defer library.mu.Unlock()
	library.failOnce[path] = err
}

func (library *fakeLibrary) failImport(path string, err error) {
	library.mu.Lock()
	defer library.mu.Unlock()
	library.failures[path] = err
}

func (library *fakeLibrary) failCollections(err error) {
	library.mu.Lock()
	defer library.mu.Unlock()
	library.collectionErr = err
}

// holdImports makes every import report progress, announce that it started and
// then wait for release or the context. It returns the two channels.
func (library *fakeLibrary) holdImports() (started chan struct{}, release chan struct{}) {
	library.mu.Lock()
	defer library.mu.Unlock()
	library.holdImport = true
	library.started = make(chan struct{}, 1)
	library.release = make(chan struct{})
	return library.started, library.release
}

// testEnv owns one manager, its fake library and the channels that observe it.
type testEnv struct {
	t       *testing.T
	manager *Manager
	library *fakeLibrary
	dataDir string

	changes chan Change
	scans   chan string

	// managerPointer lets the OnChange callback read the manager without
	// racing with the constructor: a callback runs on the watcher goroutine
	// and calls back into the manager, which must not deadlock.
	managerPointer atomic.Pointer[Manager]
}

func newTestEnv(t *testing.T, interval time.Duration) *testEnv {
	t.Helper()
	return newTestEnvWithDataDir(t, t.TempDir(), interval, nil)
}

func newTestEnvWithDataDir(t *testing.T, dataDir string, interval time.Duration, library *fakeLibrary) *testEnv {
	t.Helper()
	if library == nil {
		library = newFakeLibrary()
	}
	env := &testEnv{
		t:       t,
		library: library,
		dataDir: dataDir,
		changes: make(chan Change, 4096),
		scans:   make(chan string, 4096),
	}
	manager, err := NewManager(dataDir, Deps{
		Import:           library.importFile,
		CreateCollection: library.createCollection,
		Interval:         interval,
		OnChange:         env.handleChange,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	env.manager = manager
	env.managerPointer.Store(manager)
	manager.setTestHookScan(func(id string) {
		env.scans <- id
	})
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Errorf("close the workspace manager: %v", err)
		}
	})
	return env
}

// handleChange runs inside Deps.OnChange; reading the manager here would
// deadlock if the manager called the callback while holding its mutex.
func (env *testEnv) handleChange(change Change) {
	if manager := env.managerPointer.Load(); manager != nil {
		_ = manager.List()
		_, _ = manager.Get(change.WorkspaceID)
	}
	env.changes <- change
}

// waitScan waits for one finished scan.
func (env *testEnv) waitScan(t *testing.T) string {
	t.Helper()
	select {
	case id := <-env.scans:
		return id
	case <-time.After(10 * time.Second):
		t.Fatal("the workspace watcher did not scan")
		return ""
	}
}

func (env *testEnv) drainScans() {
	for {
		select {
		case <-env.scans:
		default:
			return
		}
	}
}

// poll requests a scan and waits until it finished. It only makes sense for
// the manual (one-hour interval) environments; the wake-up makes the scan run
// immediately.
func (env *testEnv) poll(t *testing.T, id string) {
	t.Helper()
	env.drainScans()
	if err := env.manager.Scan(id); err != nil {
		t.Fatalf("Scan(%q): %v", id, err)
	}
	env.waitScan(t)
}

// createNow binds a workspace and returns without waiting for its first scan.
func (env *testEnv) createNow(t *testing.T, name, path string) Workspace {
	t.Helper()
	ws, err := env.manager.Create(context.Background(), name, path)
	if err != nil {
		t.Fatalf("Create(%q, %q): %v", name, path, err)
	}
	return ws
}

// create binds a workspace, waits for the scan Create schedules, and then polls
// until expectedFiles files are imported. With a manual environment this gives
// every test a settled starting point.
func (env *testEnv) create(t *testing.T, name, path string, expectedFiles int) Workspace {
	t.Helper()
	ws := env.createNow(t, name, path)
	env.waitScan(t)
	for attempt := 0; attempt < 20 && env.workspace(t, ws.ID).Files < expectedFiles; attempt++ {
		env.poll(t, ws.ID)
	}
	if record := env.workspace(t, ws.ID); record.Files != expectedFiles {
		t.Fatalf("workspace files = %d, want %d (last error %q)", record.Files, expectedFiles, record.LastError)
	}
	return ws
}

func (env *testEnv) workspace(t *testing.T, id string) Workspace {
	t.Helper()
	record, ok := env.manager.Get(id)
	if !ok {
		t.Fatalf("workspace %q is missing", id)
	}
	return record
}

func (env *testEnv) entries(t *testing.T, id string) []Entry {
	t.Helper()
	entries, err := env.manager.Entries(id)
	if err != nil {
		t.Fatalf("Entries(%q): %v", id, err)
	}
	return entries
}

// waitChange waits for one Change that matches.
func (env *testEnv) waitChange(t *testing.T, what string, match func(Change) bool) Change {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case change := <-env.changes:
			if match(change) {
				return change
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for a change: %s", what)
			return Change{}
		}
	}
}

func (env *testEnv) drainChanges() {
	for {
		select {
		case <-env.changes:
		default:
			return
		}
	}
}

// waitFor polls a condition until it holds or the deadline expires. The sleeps
// are between checks, not a correctness mechanism.
func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if condition() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// writeFile writes a file, creating its parent directories.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func sha256Text(content string) string {
	digest := sha256.Sum256([]byte(content))
	return hex.EncodeToString(digest[:])
}

func findEntry(t *testing.T, entries []Entry, path string) Entry {
	t.Helper()
	for _, entry := range entries {
		if entry.Path == path {
			return entry
		}
	}
	t.Fatalf("no entry for %q in %+v", path, entries)
	return Entry{}
}

func mustStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// TestCreateValidates covers the Create contract: trimmed unique names,
// absolute existing readable directories, the data directory and nested roots,
// and that a rejected directory never reaches the collection factory.
func TestCreateValidates(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()

	// Name rules.
	invalidNames := []string{"", "   ", strings.Repeat("n", 101)}
	for _, name := range invalidNames {
		if _, err := env.manager.Create(context.Background(), name, root); err == nil {
			t.Fatalf("Create with name %q succeeded, want a validation error", name)
		}
	}

	// Directory rules.
	filePath := filepath.Join(t.TempDir(), "not-a-directory")
	writeFile(t, filePath, "x")
	relativePath := "relative/directory"
	missingPath := filepath.Join(t.TempDir(), "missing")
	insideDataDir := filepath.Join(env.dataDir, "inside")
	if err := os.MkdirAll(insideDataDir, 0700); err != nil {
		t.Fatal(err)
	}
	pathCases := []struct {
		name string
		path string
	}{
		{"relative", relativePath},
		{"missing", missingPath},
		{"file", filePath},
		{"data directory", env.dataDir},
		{"inside data directory", insideDataDir},
	}
	for _, testCase := range pathCases {
		_, err := env.manager.Create(context.Background(), "Valid Name", testCase.path)
		if !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Create(%s path %q) error = %v, want ErrInvalidPath", testCase.name, testCase.path, err)
		}
	}
	if library := env.library; library.collectionCount() != 0 {
		t.Fatalf("the collection factory ran %d times for rejected workspaces", library.collectionCount())
	}

	// Unreadable directory.
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.MkdirAll(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0700) })
	if _, err := env.manager.Create(context.Background(), "Blocked", blocked); err == nil {
		t.Skip("directory permissions are not enforced for the test user")
	} else if !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Create for unreadable directory error = %v, want ErrInvalidPath", err)
	}

	// A valid workspace exists.
	first := env.create(t, "  Shoots  ", root, 0)
	if first.Name != "Shoots" {
		t.Fatalf("workspace name = %q, want trimmed %q", first.Name, "Shoots")
	}
	if first.Path != root {
		t.Fatalf("workspace path = %q, want %q", first.Path, root)
	}
	if first.CollectionID != "collection-1" {
		t.Fatalf("workspace collection = %q, want collection-1", first.CollectionID)
	}
	if first.CreatedAt.IsZero() || first.UpdatedAt.IsZero() {
		t.Fatal("workspace timestamps are not set")
	}
	if got := env.library.collectionNames(); len(got) != 1 || got[0] != "Shoots" {
		t.Fatalf("collection names = %v, want [Shoots]", got)
	}
	if record, ok := env.manager.Get(first.ID); !ok || record.ID != first.ID {
		t.Fatalf("Get(%q) = %+v, %v", first.ID, record, ok)
	}
	if list := env.manager.List(); len(list) != 1 || list[0].ID != first.ID {
		t.Fatalf("List() = %+v, want just the created workspace", list)
	}

	otherRoot := t.TempDir()
	second := env.create(t, "Archive", otherRoot, 0)

	// Duplicate name (case-insensitive, after trimming).
	for _, name := range []string{"shoots", "SHOOTS", "  Shoots "} {
		if _, err := env.manager.Create(context.Background(), name, t.TempDir()); !errors.Is(err, ErrConflict) {
			t.Fatalf("Create with duplicate name %q error = %v, want ErrConflict", name, err)
		}
	}
	// Duplicate, nested and containing roots.
	if _, err := env.manager.Create(context.Background(), "Duplicate root", root); !errors.Is(err, ErrConflict) {
		t.Fatalf("Create with duplicate root error = %v, want ErrConflict", err)
	}
	nested := filepath.Join(root, "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := env.manager.Create(context.Background(), "Nested", nested); !errors.Is(err, ErrConflict) {
		t.Fatalf("Create with nested root error = %v, want ErrConflict", err)
	}
	if _, err := env.manager.Create(context.Background(), "Parent", filepath.Dir(root)); !errors.Is(err, ErrConflict) {
		t.Fatalf("Create with containing root error = %v, want ErrConflict", err)
	}
	// Unknown ids.
	if _, err := env.manager.SetPaused("missing", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetPaused(unknown) error = %v, want ErrNotFound", err)
	}
	if err := env.manager.Scan("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Scan(unknown) error = %v, want ErrNotFound", err)
	}
	if _, err := env.manager.Entries("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Entries(unknown) error = %v, want ErrNotFound", err)
	}
	if err := env.manager.Remove(context.Background(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Remove(unknown) error = %v, want ErrNotFound", err)
	}
	if list := env.manager.List(); len(list) != 2 || list[0].ID != first.ID || list[1].ID != second.ID {
		t.Fatalf("List() = %+v, want the two workspaces in creation order", list)
	}
}

// TestInitialScanImportsExistingFiles covers the startup scan: existing files
// become assets of the workspace collection, entries map each path to its
// asset, counters and the change callback agree, and the callback runs outside
// the manager lock.
func TestInitialScanImportsExistingFiles(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "apple.txt"), "apple")
	writeFile(t, filepath.Join(root, "nested", "banana.bin"), strings.Repeat("b", 200))

	ws := env.create(t, "Shoots", root, 2)
	waitFor(t, "the initial workspace scan to settle", func() bool {
		record := env.workspace(t, ws.ID)
		return record.Files == 2 && record.Phase == phaseIdle
	})

	record := env.workspace(t, ws.ID)
	if record.Files != 2 || record.Missing != 0 || record.Versions != 0 {
		t.Fatalf("counters = files %d, missing %d, versions %d; want 2/0/0", record.Files, record.Missing, record.Versions)
	}
	if record.Phase != phaseIdle {
		t.Fatalf("phase = %q, want idle", record.Phase)
	}
	if record.LastScanAt.IsZero() {
		t.Fatal("LastScanAt was not recorded")
	}
	if !strings.Contains(record.LastEvent, "2 added") {
		t.Fatalf("last event = %q, want a summary with 2 added", record.LastEvent)
	}
	if record.LastEventAt.IsZero() {
		t.Fatal("LastEventAt was not recorded")
	}

	entries := env.entries(t, ws.ID)
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want 2", entries)
	}
	if entries[0].Path != "apple.txt" || entries[1].Path != "nested/banana.bin" {
		t.Fatalf("entries are not sorted by path: %+v", entries)
	}
	apple := findEntry(t, entries, "apple.txt")
	if apple.SHA256 != sha256Text("apple") || apple.Size != int64(len("apple")) {
		t.Fatalf("apple entry = %+v, want sha and size of its content", apple)
	}
	if apple.AssetID == "" {
		t.Fatal("apple entry has no asset id")
	}
	if want := mustStat(t, filepath.Join(root, "apple.txt")).ModTime().UnixNano(); apple.ModTime != want {
		t.Fatalf("apple entry mod time = %d, want %d", apple.ModTime, want)
	}
	if apple.Missing {
		t.Fatal("apple entry is marked missing")
	}

	calls := env.library.importCalls()
	if len(calls) != 2 {
		t.Fatalf("import calls = %+v, want 2", calls)
	}
	for _, call := range calls {
		if call.collectionID != ws.CollectionID {
			t.Fatalf("import call collection = %q, want %q", call.collectionID, ws.CollectionID)
		}
		if call.versionOf != "" {
			t.Fatalf("initial import call versionOf = %q, want empty", call.versionOf)
		}
	}
	assets := map[string]string{
		calls[0].path: findEntry(t, entries, "apple.txt").AssetID,
		calls[1].path: findEntry(t, entries, "nested/banana.bin").AssetID,
	}
	if assets[filepath.Join(root, "apple.txt")] != apple.AssetID {
		t.Fatalf("entry asset id does not match the imported asset")
	}

	change := env.waitChange(t, "initial scan change", func(change Change) bool {
		return change.WorkspaceID == ws.ID && change.Added == 2
	})
	if change.Updated != 0 || change.Removed != 0 || change.Errors != 0 {
		t.Fatalf("change = %+v, want only 2 additions", change)
	}
	if !strings.Contains(change.Message, "2 added") {
		t.Fatalf("change message = %q, want a summary with 2 added", change.Message)
	}
	if change.Err != "" {
		t.Fatalf("change error = %q, want empty", change.Err)
	}
	if change.Name != "Shoots" {
		t.Fatalf("change name = %q, want Shoots", change.Name)
	}
}

// TestNewFileAppears covers a file added after the initial scan: it is imported
// once, after two identical polls, into the workspace collection.
func TestNewFileAppears(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	ws := env.create(t, "Add", root, 0)

	writeFile(t, filepath.Join(root, "new.txt"), "brand new content")
	env.poll(t, ws.ID)
	if calls := env.library.importCount(); calls != 0 {
		t.Fatalf("a file that appeared once was imported (%d calls), want it to wait for a second poll", calls)
	}
	env.poll(t, ws.ID)
	record := env.workspace(t, ws.ID)
	if record.Files != 1 {
		t.Fatalf("files = %d, want 1 (last error %q)", record.Files, record.LastError)
	}
	if calls := env.library.importCalls(); len(calls) != 1 || calls[0].versionOf != "" {
		t.Fatalf("import calls = %+v, want one new-asset import", calls)
	}
	change := env.waitChange(t, "added change", func(change Change) bool { return change.Added == 1 })
	if change.Errors != 0 {
		t.Fatalf("change = %+v, want no errors", change)
	}
	entry := findEntry(t, env.entries(t, ws.ID), "new.txt")
	if entry.SHA256 != sha256Text("brand new content") || entry.Missing {
		t.Fatalf("entry = %+v, want the imported content and not missing", entry)
	}
	if entry.AssetID != "asset-1" {
		t.Fatalf("entry asset = %q, want asset-1", entry.AssetID)
	}
}

// TestModifiedFileCreatesVersion covers a file whose content changed: it is
// imported as a new version of the same asset.
func TestModifiedFileCreatesVersion(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	path := filepath.Join(root, "photo.jpg")
	writeFile(t, path, "first version of the photo")
	ws := env.create(t, "Versioned", root, 1)
	firstEntry := findEntry(t, env.entries(t, ws.ID), "photo.jpg")
	env.drainChanges()

	writeFile(t, path, "second version of the photo, with more bytes")
	env.poll(t, ws.ID)
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("a changed file was imported after one poll (%d calls), want hash only after two identical polls", calls)
	}
	env.poll(t, ws.ID)
	record := env.workspace(t, ws.ID)
	if record.Versions != 1 || record.Files != 1 || record.Missing != 0 {
		t.Fatalf("counters = versions %d, files %d, missing %d; want 1/1/0", record.Versions, record.Files, record.Missing)
	}
	entries := env.entries(t, ws.ID)
	entry := findEntry(t, entries, "photo.jpg")
	if entry.AssetID != firstEntry.AssetID {
		t.Fatalf("entry asset = %q, want the same asset %q", entry.AssetID, firstEntry.AssetID)
	}
	if entry.SHA256 != sha256Text("second version of the photo, with more bytes") {
		t.Fatalf("entry sha = %q, want the new content hash", entry.SHA256)
	}
	if entry.Size != int64(len("second version of the photo, with more bytes")) {
		t.Fatalf("entry size = %d, want the new size", entry.Size)
	}
	calls := env.library.importCalls()
	if len(calls) != 2 {
		t.Fatalf("import calls = %+v, want 2", calls)
	}
	if calls[1].versionOf != firstEntry.AssetID {
		t.Fatalf("version import versionOf = %q, want %q", calls[1].versionOf, firstEntry.AssetID)
	}
	if calls[1].collectionID != ws.CollectionID {
		t.Fatalf("version import collection = %q, want %q", calls[1].collectionID, ws.CollectionID)
	}
	change := env.waitChange(t, "updated change", func(change Change) bool { return change.Updated == 1 })
	if change.Added != 0 || change.Errors != 0 {
		t.Fatalf("change = %+v, want one update", change)
	}
}

// TestTouchSameContent covers a file whose size/mtime changed but whose content
// did not: no version is imported, the entry records the new timestamps.
func TestTouchSameContent(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	path := filepath.Join(root, "document.md")
	writeFile(t, path, "stable content")
	ws := env.create(t, "Touched", root, 1)
	before := findEntry(t, env.entries(t, ws.ID), "document.md")
	env.drainChanges()

	// A touch keeps whole seconds, which every filesystem can represent.
	touched := time.Unix(before.ModTime/1e9+3600, 0)
	if err := os.Chtimes(path, touched, touched); err != nil {
		t.Fatal(err)
	}
	env.poll(t, ws.ID)
	env.poll(t, ws.ID)
	after := findEntry(t, env.entries(t, ws.ID), "document.md")
	if after.ModTime != touched.UnixNano() {
		t.Fatalf("entry mod time = %d, want %d", after.ModTime, touched.UnixNano())
	}
	if after.SHA256 != before.SHA256 || after.AssetID != before.AssetID {
		t.Fatalf("entry content changed: %+v -> %+v", before, after)
	}
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("touching a file imported a version (%d calls), want no extra import", calls)
	}
	record := env.workspace(t, ws.ID)
	if record.Versions != 0 {
		t.Fatalf("versions = %d, want 0", record.Versions)
	}
	// A later poll that sees the new timestamps must not do anything either.
	env.poll(t, ws.ID)
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("a quiet poll imported again (%d calls)", calls)
	}
	select {
	case change := <-env.changes:
		t.Fatalf("a touch reported a change: %+v", change)
	case <-time.After(20 * time.Millisecond):
	}
}

// TestDeleteMarksMissingAndReturns covers the missing lifecycle: a deleted file
// is only marked missing, its asset stays, and a file that comes back clears
// the flag without an import or imports a version when its content differs.
func TestDeleteMarksMissingAndReturns(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	path := filepath.Join(root, "shot.raw")
	writeFile(t, path, "raw bytes of the shot")
	ws := env.create(t, "Deletes", root, 1)
	tracked := findEntry(t, env.entries(t, ws.ID), "shot.raw")
	env.drainChanges()

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	env.poll(t, ws.ID)
	if record := env.workspace(t, ws.ID); record.Missing != 0 {
		t.Fatalf("missing = %d after one poll, want it to wait for a second poll", record.Missing)
	}
	env.poll(t, ws.ID)
	record := env.workspace(t, ws.ID)
	if record.Missing != 1 || record.Files != 0 {
		t.Fatalf("counters = missing %d, files %d; want 1/0", record.Missing, record.Files)
	}
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("deleting a file caused %d imports, want the original one only", calls)
	}
	missing := findEntry(t, env.entries(t, ws.ID), "shot.raw")
	if !missing.Missing || missing.AssetID != tracked.AssetID {
		t.Fatalf("missing entry = %+v, want the asset preserved and the flag set", missing)
	}
	change := env.waitChange(t, "removed change", func(change Change) bool { return change.Removed == 1 })
	if change.Errors != 0 {
		t.Fatalf("change = %+v, want no errors", change)
	}

	// Same content returns: clear the flag, no import.
	writeFile(t, path, "raw bytes of the shot")
	env.poll(t, ws.ID)
	env.poll(t, ws.ID)
	record = env.workspace(t, ws.ID)
	if record.Missing != 0 || record.Files != 1 {
		t.Fatalf("counters after the file returned = missing %d, files %d; want 0/1", record.Missing, record.Files)
	}
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("a returned unchanged file caused %d imports, want 1", calls)
	}
	if entry := findEntry(t, env.entries(t, ws.ID), "shot.raw"); entry.Missing {
		t.Fatalf("entry still marked missing: %+v", entry)
	}

	// Different content returns: a new version of the same asset.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	env.poll(t, ws.ID)
	env.poll(t, ws.ID)
	if record := env.workspace(t, ws.ID); record.Missing != 1 {
		t.Fatalf("missing = %d, want 1", record.Missing)
	}
	writeFile(t, path, "different bytes after the file came back")
	env.poll(t, ws.ID)
	env.poll(t, ws.ID)
	record = env.workspace(t, ws.ID)
	if record.Missing != 0 || record.Files != 1 || record.Versions != 1 {
		t.Fatalf("counters = missing %d, files %d, versions %d; want 0/1/1", record.Missing, record.Files, record.Versions)
	}
	entry := findEntry(t, env.entries(t, ws.ID), "shot.raw")
	if entry.SHA256 != sha256Text("different bytes after the file came back") {
		t.Fatalf("entry sha = %q, want the new content", entry.SHA256)
	}
	calls := env.library.importCalls()
	if len(calls) != 2 || calls[1].versionOf != tracked.AssetID {
		t.Fatalf("import calls = %+v, want a version import of %q", calls, tracked.AssetID)
	}
}

// TestPauseResume covers that pausing stops detection and resuming catches up.
func TestPauseResume(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	first := filepath.Join(root, "first.txt")
	writeFile(t, first, "first file")
	ws := env.create(t, "Paused", root, 1)

	paused, err := env.manager.SetPaused(ws.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if !paused.Paused || paused.Phase != phasePaused {
		t.Fatalf("paused workspace = %+v, want paused/paused phase", paused)
	}
	env.drainScans()
	writeFile(t, filepath.Join(root, "second.txt"), "second file")
	if err := env.manager.Scan(ws.ID); err != nil {
		t.Fatalf("Scan of a paused workspace: %v", err)
	}
	select {
	case <-env.scans:
		t.Fatal("a paused workspace was scanned")
	case <-time.After(100 * time.Millisecond):
	}
	if record := env.workspace(t, ws.ID); record.Files != 1 {
		t.Fatalf("files = %d while paused, want 1", record.Files)
	}
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("imports = %d while paused, want 1", calls)
	}

	resumed, err := env.manager.SetPaused(ws.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Paused || resumed.Phase != phaseIdle {
		t.Fatalf("resumed workspace = %+v, want idle", resumed)
	}
	env.waitScan(t) // the resume asks for a catch-up scan
	if record := env.workspace(t, ws.ID); record.Files != 1 {
		t.Fatalf("files = %d after the resume scan, want the new file to wait for stability", record.Files)
	}
	env.poll(t, ws.ID)
	if record := env.workspace(t, ws.ID); record.Files != 2 {
		t.Fatalf("files = %d after resuming, want 2", record.Files)
	}
	// Pausing an already paused workspace is a no-op, not an error.
	if again, err := env.manager.SetPaused(ws.ID, false); err != nil || again.Paused {
		t.Fatalf("SetPaused(false) on a running workspace = %+v, %v", again, err)
	}
}

// TestHiddenAndSymlinksIgnored covers the skip rules of the walk.
func TestHiddenAndSymlinksIgnored(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "visible.txt"), "visible")
	writeFile(t, filepath.Join(root, ".hidden.txt"), "hidden")
	writeFile(t, filepath.Join(root, ".hidden", "inside.txt"), "hidden directory")
	writeFile(t, filepath.Join(root, "sub", "nested.txt"), "nested")
	writeFile(t, filepath.Join(root, "sub", ".hidden-nested.txt"), "hidden nested")
	if err := os.Symlink(filepath.Join(root, "visible.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("symlinks are not supported here: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "sub"), filepath.Join(root, "link-dir")); err != nil {
		t.Skipf("symlinks are not supported here: %v", err)
	}

	ws := env.create(t, "Filtered", root, 2)
	entries := env.entries(t, ws.ID)
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want the two visible files only", entries)
	}
	if entries[0].Path != "sub/nested.txt" || entries[1].Path != "visible.txt" {
		t.Fatalf("entries = %+v, want sub/nested.txt and visible.txt", entries)
	}
	calls := env.library.importCalls()
	if len(calls) != 2 {
		t.Fatalf("import calls = %+v, want the two visible files", calls)
	}
	for _, call := range calls {
		relative, err := filepath.Rel(root, call.path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(relative, ".hidden") || strings.HasPrefix(relative, "link") {
			t.Fatalf("imported an ignored path: %s", relative)
		}
	}
}

// TestDataDirectorySubtreeIgnored covers that the library's own data directory
// is never imported, even when the workspace root contains it.
func TestDataDirectorySubtreeIgnored(t *testing.T) {
	parent := t.TempDir()
	dataDir := filepath.Join(parent, "app-data")
	env := newTestEnvWithDataDir(t, dataDir, time.Hour, nil)
	writeFile(t, filepath.Join(parent, "notes.txt"), "notes")
	// A file inside the data directory, as the library itself would write.
	writeFile(t, filepath.Join(dataDir, "catalog", "secret.bin"), "library internals")

	ws := env.create(t, "Parent", parent, 1)
	entries := env.entries(t, ws.ID)
	if len(entries) != 1 || entries[0].Path != "notes.txt" {
		t.Fatalf("entries = %+v, want only notes.txt", entries)
	}
	env.poll(t, ws.ID)
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("import calls = %+v, want the file outside the data directory only", env.library.importCalls())
	}
}

// TestStabilityDebounce covers that a file which keeps changing is not imported
// until two consecutive polls see the same size and modification time.
func TestStabilityDebounce(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	ws := env.create(t, "Copying", root, 0)
	path := filepath.Join(root, "copy.bin")

	writeFile(t, path, "stage one")
	env.poll(t, ws.ID)
	if calls := env.library.importCount(); calls != 0 {
		t.Fatalf("an unstable file was imported after one poll (%d calls)", calls)
	}
	writeFile(t, path, "stage two, still being copied")
	env.poll(t, ws.ID)
	if calls := env.library.importCount(); calls != 0 {
		t.Fatalf("a file that changed between polls was imported (%d calls)", calls)
	}
	env.poll(t, ws.ID) // first poll with the file unchanged
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("stable file import calls = %d, want 1", calls)
	}
	if record := env.workspace(t, ws.ID); record.Files != 1 {
		t.Fatalf("files = %d, want 1", record.Files)
	}

	// The debounce also gates versions of a tracked file.
	env.drainChanges()
	writeFile(t, path, "stage three, a real edit")
	env.poll(t, ws.ID)
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("a changed tracked file was imported after one poll (%d calls)", calls)
	}
	env.poll(t, ws.ID)
	if calls := env.library.importCount(); calls != 2 {
		t.Fatalf("stable changed file import calls = %d, want 2", calls)
	}
	if record := env.workspace(t, ws.ID); record.Versions != 1 {
		t.Fatalf("versions = %d, want 1", record.Versions)
	}
}

// TestImporterErrorRecordedAndRetried covers a failing importer: the failure is
// visible in the record and the change, and the retry (after the short backoff
// the test configures) succeeds.
func TestImporterErrorRecordedAndRetried(t *testing.T) {
	env := newTestEnv(t, 10*time.Millisecond)
	// Keep retry backoff wide enough that slow CI runners reliably observe the error phase before auto-retry clears it.
	env.manager.setRetryDelay(250 * time.Millisecond)
	root := t.TempDir()
	path := filepath.Join(root, "report.pdf")
	writeFile(t, path, "the report")
	env.library.failNextImport(path, errors.New("the catalogue is locked"))
	ws := env.createNow(t, "Errors", root)

	waitFor(t, "the failing import", func() bool { return env.library.importCount() >= 1 })
	waitFor(t, "the error in the record", func() bool {
		record := env.workspace(t, ws.ID)
		return record.LastError != "" && record.Phase == phaseError
	})
	change := env.waitChange(t, "an error change", func(change Change) bool {
		return change.WorkspaceID == ws.ID && change.Errors > 0
	})
	if !strings.Contains(change.Err, "the catalogue is locked") {
		t.Fatalf("change error = %q, want the importer error", change.Err)
	}
	waitFor(t, "the retried import", func() bool {
		record := env.workspace(t, ws.ID)
		return record.Files == 1 && record.LastError == ""
	})
	if calls := env.library.importCount(); calls < 2 {
		t.Fatalf("import attempts = %d, want the retry", calls)
	}
	if record := env.workspace(t, ws.ID); record.Phase != phaseIdle {
		t.Fatalf("phase = %q after the retry, want idle", record.Phase)
	}
}

// TestScanRetriesAfterError covers that an explicit Scan bypasses the error
// backoff, so the window's "Rescan" button retries right away.
func TestScanRetriesAfterError(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	path := filepath.Join(root, "retry.txt")
	writeFile(t, path, "retry me")
	env.library.failNextImport(path, errors.New("transient failure"))
	ws := env.createNow(t, "Retry", root)
	env.waitScan(t)    // first observation: pending
	env.poll(t, ws.ID) // stable: import fails
	record := env.workspace(t, ws.ID)
	if record.LastError == "" || record.Files != 0 {
		t.Fatalf("record after the failed import = %+v, want an error and no files", record)
	}
	// No auto scan happens for an hour; Scan must force the retry now.
	env.poll(t, ws.ID)
	for attempt := 0; attempt < 20 && env.workspace(t, ws.ID).Files == 0; attempt++ {
		env.poll(t, ws.ID)
	}
	record = env.workspace(t, ws.ID)
	if record.Files != 1 || record.LastError != "" {
		t.Fatalf("record after the retry = %+v, want 1 file and no error", record)
	}
	if calls := env.library.importCount(); calls != 2 {
		t.Fatalf("import attempts = %d, want 2", calls)
	}
}

// TestScanWakesWatcher covers that Scan makes the watcher poll immediately
// instead of waiting for the (one hour) interval.
func TestScanWakesWatcher(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	ws := env.create(t, "Wake", root, 0)
	writeFile(t, filepath.Join(root, "wake.txt"), "wake me")
	env.poll(t, ws.ID) // a schedule-free poll still only observed the file
	env.poll(t, ws.ID)
	if record := env.workspace(t, ws.ID); record.Files != 1 {
		t.Fatalf("files = %d, want 1", record.Files)
	}
}

// TestSetPollInterval covers that a new interval is used by the next poll.
func TestSetPollInterval(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	ws := env.create(t, "Interval", root, 0)
	writeFile(t, filepath.Join(root, "fast.txt"), "fast")
	env.manager.SetPollInterval(10 * time.Millisecond)
	waitFor(t, "a poll with the new interval", func() bool {
		return env.workspace(t, ws.ID).Files == 1
	})
}

// TestImportProgressAndPhase covers the phase and progress fields the window
// shows while an import runs.
func TestImportProgressAndPhase(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	path := filepath.Join(root, "doc.bin")
	writeFile(t, path, "version one")
	ws := env.create(t, "Progress", root, 1)
	writeFile(t, path, "version two, longer than version one")
	env.poll(t, ws.ID) // pending observation only

	started, release := env.library.holdImports()
	env.drainScans()
	if err := env.manager.Scan(ws.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the import did not start")
	}
	record := env.workspace(t, ws.ID)
	size := int64(len("version two, longer than version one"))
	if record.Phase != phaseImporting {
		t.Fatalf("phase = %q while importing, want importing", record.Phase)
	}
	if record.Importing != "doc.bin" {
		t.Fatalf("importing path = %q, want doc.bin", record.Importing)
	}
	if record.ImportTotal != size {
		t.Fatalf("import total = %d, want %d", record.ImportTotal, size)
	}
	if record.ImportDone <= 0 || record.ImportDone >= size {
		t.Fatalf("import progress = %d, want a partial byte count", record.ImportDone)
	}
	close(release)
	env.waitScan(t)
	waitFor(t, "the workspace import to settle", func() bool {
		record := env.workspace(t, ws.ID)
		return record.Files == 1 && record.Phase == phaseIdle && record.Importing == "" &&
			record.ImportDone == 0 && record.ImportTotal == 0
	})
	record = env.workspace(t, ws.ID)
	if record.Phase != phaseIdle || record.Importing != "" || record.ImportDone != 0 || record.ImportTotal != 0 {
		t.Fatalf("record after the import = %+v, want idle and cleared progress", record)
	}
	if record.Versions != 1 {
		t.Fatalf("versions = %d, want 1", record.Versions)
	}
}

// TestCloseIdempotent covers Close stopping the watcher, saving the state and
// being callable again, and the error of the other methods afterwards.
func TestCloseIdempotent(t *testing.T) {
	env := newTestEnv(t, 10*time.Millisecond)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "closed.txt"), "closed")
	ws := env.createNow(t, "Closes", root)
	waitFor(t, "the initial import", func() bool { return env.workspace(t, ws.ID).Files == 1 })

	if err := env.manager.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := env.manager.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	env.drainScans()
	writeFile(t, filepath.Join(root, "after-close.txt"), "too late")
	select {
	case <-env.scans:
		t.Fatal("the watcher scanned after Close")
	case <-time.After(50 * time.Millisecond):
	}
	if list := env.manager.List(); len(list) != 1 || list[0].ID != ws.ID {
		t.Fatalf("List() after Close = %+v, want the last state", list)
	}
	if record, ok := env.manager.Get(ws.ID); !ok || record.ID != ws.ID {
		t.Fatalf("Get() after Close = %+v, %v, want the last state", record, ok)
	}
	if _, err := env.manager.Create(context.Background(), "Later", t.TempDir()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Create after Close error = %v, want ErrClosed", err)
	}
	if err := env.manager.Remove(context.Background(), ws.ID); !errors.Is(err, ErrClosed) {
		t.Fatalf("Remove after Close error = %v, want ErrClosed", err)
	}
	if _, err := env.manager.SetPaused(ws.ID, true); !errors.Is(err, ErrClosed) {
		t.Fatalf("SetPaused after Close error = %v, want ErrClosed", err)
	}
	if err := env.manager.Scan(ws.ID); !errors.Is(err, ErrClosed) {
		t.Fatalf("Scan after Close error = %v, want ErrClosed", err)
	}
	if _, err := env.manager.Entries(ws.ID); !errors.Is(err, ErrClosed) {
		t.Fatalf("Entries after Close error = %v, want ErrClosed", err)
	}
	// Close saved the state.
	if _, err := os.Stat(filepath.Join(env.dataDir, "workspaces", "workspaces.json")); err != nil {
		t.Fatalf("the workspace store was not saved: %v", err)
	}
}

// TestCloseCancelsInFlightImport covers that Close cancels the importer through
// its context and does not commit the half-finished import.
func TestCloseCancelsInFlightImport(t *testing.T) {
	env := newTestEnv(t, 10*time.Millisecond)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "big.bin"), strings.Repeat("data", 100))
	started, _ := env.library.holdImports()
	ws := env.createNow(t, "Cancels", root)
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the import did not start")
	}
	began := time.Now()
	if err := env.manager.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if elapsed := time.Since(began); elapsed > 5*time.Second {
		t.Fatalf("Close took %v, want the cancelled import to return quickly", elapsed)
	}
	record, ok := env.manager.Get(ws.ID)
	if !ok {
		t.Fatal("the workspace disappeared on Close")
	}
	if record.Files != 0 {
		t.Fatalf("files = %d after a cancelled import, want the import not to be committed", record.Files)
	}
	if _, err := os.Stat(filepath.Join(env.dataDir, "workspaces", "entries", ws.ID+".json")); err != nil {
		t.Fatalf("the entries file was not saved by Close: %v", err)
	}
}

// TestCollectionFactoryFailure covers that a failing collection factory leaves
// no workspace and nothing persisted.
func TestCollectionFactoryFailure(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	env.library.failCollections(errors.New("the catalogue is unavailable"))
	root := t.TempDir()
	if _, err := env.manager.Create(context.Background(), "Broken", root); err == nil {
		t.Fatal("Create with a failing collection factory succeeded")
	} else if !strings.Contains(err.Error(), "catalogue is unavailable") {
		t.Fatalf("Create error = %v, want the factory error", err)
	}
	if list := env.manager.List(); len(list) != 0 {
		t.Fatalf("List() = %+v after a failed Create, want empty", list)
	}
	if _, err := os.Stat(filepath.Join(env.dataDir, "workspaces", "workspaces.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a failed Create persisted a workspace store (stat error %v)", err)
	}
	if err := env.manager.Close(); err != nil {
		t.Fatal(err)
	}
	// Reopening the same library must not resurrect anything.
	reopened := newTestEnvWithDataDir(t, env.dataDir, time.Hour, newFakeLibrary())
	if list := reopened.manager.List(); len(list) != 0 {
		t.Fatalf("reopened List() = %+v, want empty", list)
	}
}

// TestPersistenceReload covers that reopening a manager on the same data
// directory keeps the records, the missing flags and the counters, and does not
// re-import unchanged files.
func TestPersistenceReload(t *testing.T) {
	env := newTestEnv(t, 10*time.Millisecond)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "keep.txt"), "keep me")
	writeFile(t, filepath.Join(root, "gone.txt"), "delete me")
	writeFile(t, filepath.Join(root, "versioned.txt"), "first version")
	ws := env.createNow(t, "Reload", root)
	waitFor(t, "the initial import", func() bool { return env.workspace(t, ws.ID).Files == 3 })
	writeFile(t, filepath.Join(root, "versioned.txt"), "second version with different bytes")
	waitFor(t, "the version import", func() bool { return env.workspace(t, ws.ID).Versions == 1 })
	if err := os.Remove(filepath.Join(root, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the missing file", func() bool { return env.workspace(t, ws.ID).Missing == 1 })
	waitFor(t, "the counters to settle", func() bool {
		record := env.workspace(t, ws.ID)
		return record.Files == 2 && record.Missing == 1 && record.Versions == 1
	})
	importsBefore := env.library.importCount()
	collectionsBefore := env.library.collectionCount()

	// The store is private and atomic.
	storePath := filepath.Join(env.dataDir, "workspaces", "workspaces.json")
	info, err := os.Stat(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if permissions := info.Mode().Perm(); permissions != 0600 {
			t.Fatalf("workspace store permissions = %o, want 600", permissions)
		}
	}
	if content, err := os.ReadFile(storePath); err != nil {
		t.Fatal(err)
	} else if !strings.Contains(string(content), `"version": 1`) {
		t.Fatalf("workspace store is not versioned: %s", content)
	}

	if err := env.manager.Close(); err != nil {
		t.Fatal(err)
	}
	env.managerPointer.Store(nil)

	// Reopen with the same data directory and library.
	reopened := newTestEnvWithDataDir(t, env.dataDir, 10*time.Millisecond, env.library)
	waitFor(t, "the reloaded workspace to appear", func() bool { return len(reopened.manager.List()) == 1 })
	reloaded := reopened.manager.List()[0]
	if reloaded.ID != ws.ID || reloaded.Name != ws.Name || reloaded.Path != ws.Path || reloaded.CollectionID != ws.CollectionID {
		t.Fatalf("reloaded workspace = %+v, want %+v", reloaded, ws)
	}
	if reloaded.Files != 2 || reloaded.Missing != 1 || reloaded.Versions != 1 {
		t.Fatalf("reloaded counters = files %d, missing %d, versions %d; want 2/1/1",
			reloaded.Files, reloaded.Missing, reloaded.Versions)
	}
	entries := reopened.entries(t, ws.ID)
	if len(entries) != 3 {
		t.Fatalf("reloaded entries = %+v, want 3", entries)
	}
	if gone := findEntry(t, entries, "gone.txt"); !gone.Missing {
		t.Fatalf("gone.txt entry = %+v, want it still marked missing", gone)
	}
	versioned := findEntry(t, entries, "versioned.txt")
	if versioned.SHA256 != sha256Text("second version with different bytes") {
		t.Fatalf("versioned.txt sha = %q, want the second version", versioned.SHA256)
	}
	// No file changed while the manager was closed, so nothing is re-imported.
	waitFor(t, "the reloaded workspace to scan", func() bool { return !reopened.workspace(t, ws.ID).LastScanAt.IsZero() })
	time.Sleep(50 * time.Millisecond)
	if calls := env.library.importCount(); calls != importsBefore {
		t.Fatalf("reopening imported %d files, want no imports (before %d)", calls-importsBefore, importsBefore)
	}
	if collections := env.library.collectionCount(); collections != collectionsBefore {
		t.Fatalf("reopening created %d collections, want none", collections-collectionsBefore)
	}
}

// TestScanErrorRecorded covers a failed walk (an unreadable root): the failure
// is recorded with the retry backoff and the next successful scan clears it.
func TestScanErrorRecorded(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "there.txt"), "content")
	ws := env.create(t, "Unreadable", root, 1)
	env.drainChanges()
	if err := os.Chmod(root, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0700) })
	env.poll(t, ws.ID)
	record := env.workspace(t, ws.ID)
	if record.Phase != phaseError || record.LastError == "" {
		t.Skipf("directory permissions are not enforced for the test user (record %+v)", record)
	}
	change := env.waitChange(t, "a scan error change", func(change Change) bool {
		return change.WorkspaceID == ws.ID && change.Errors > 0
	})
	if change.Err == "" {
		t.Fatalf("change = %+v, want an error message", change)
	}
	// The failure must not have marked the file missing.
	if record.Files != 1 {
		t.Fatalf("files = %d after a failed walk, want 1 (no false missing flags)", record.Files)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	env.poll(t, ws.ID)
	waitFor(t, "the error to clear", func() bool {
		record := env.workspace(t, ws.ID)
		return record.LastError == "" && record.Phase == phaseIdle
	})
}

// TestRemoveStopsAndForgets covers Remove: the watcher stops, the record and
// the tracked-file file are deleted, and the same directory can be bound again.
func TestRemoveStopsAndForgets(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "kept.txt"), "kept")
	ws := env.create(t, "Removable", root, 1)

	if err := env.manager.Remove(context.Background(), ws.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if list := env.manager.List(); len(list) != 0 {
		t.Fatalf("List() = %+v after Remove, want empty", list)
	}
	if _, ok := env.manager.Get(ws.ID); ok {
		t.Fatal("Get returned a removed workspace")
	}
	if _, err := env.manager.Entries(ws.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Entries after Remove error = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(filepath.Join(env.dataDir, "workspaces", "entries", ws.ID+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the removed workspace still has a tracked-file file (stat error %v)", err)
	}
	if _, err := os.Stat(filepath.Join(env.dataDir, "workspaces", "workspaces.json")); err != nil {
		t.Fatalf("the record store was not saved after Remove: %v", err)
	}

	// Nothing watches the directory anymore.
	env.drainScans()
	writeFile(t, filepath.Join(root, "later.txt"), "later")
	select {
	case <-env.scans:
		t.Fatal("a removed workspace was still scanned")
	case <-time.After(50 * time.Millisecond):
	}

	// The directory can be bound again: a new workspace and collection.
	again := env.create(t, "Removable again", root, 2)
	if again.ID == ws.ID {
		t.Fatal("the re-created workspace reused the removed id")
	}
	if again.CollectionID == ws.CollectionID {
		t.Fatalf("the re-created workspace reused collection %q", ws.CollectionID)
	}
	if entries := env.entries(t, again.ID); len(entries) != 2 {
		t.Fatalf("entries after re-creating = %+v, want 2", entries)
	}
	if names := env.library.collectionNames(); len(names) != 2 || names[0] != "Removable" || names[1] != "Removable again" {
		t.Fatalf("collection names = %v, want one per workspace", names)
	}
}

// TestNewManagerRejectsBadInput covers the constructor contract: the
// dependencies and the data directory are required, and a corrupt or newer
// store is refused instead of silently dropping workspaces.
func TestNewManagerRejectsBadInput(t *testing.T) {
	library := newFakeLibrary()
	deps := Deps{
		Import:           library.importFile,
		CreateCollection: library.createCollection,
	}
	if _, err := NewManager("", deps); err == nil {
		t.Fatal("NewManager accepted an empty data directory")
	}
	if _, err := NewManager(t.TempDir(), Deps{CreateCollection: library.createCollection}); err == nil {
		t.Fatal("NewManager accepted a nil importer")
	}
	if _, err := NewManager(t.TempDir(), Deps{Import: library.importFile}); err == nil {
		t.Fatal("NewManager accepted a nil collection factory")
	}

	dataDir := t.TempDir()
	storePath := filepath.Join(dataDir, "workspaces", "workspaces.json")
	if err := os.MkdirAll(filepath.Dir(storePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(storePath, []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewManager(dataDir, deps); err == nil {
		t.Fatal("NewManager accepted a corrupt workspace store")
	}
	if err := os.WriteFile(storePath, []byte(`{"version": 99, "workspaces": []}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewManager(dataDir, deps); err == nil {
		t.Fatal("NewManager accepted an unsupported workspace store version")
	}
}

// TestEmptyFilesIgnored covers that a zero-byte file — which the library's
// importer rejects — is ignored instead of being retried forever, and that it
// is imported as a new file once it has content.
func TestEmptyFilesIgnored(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "empty.txt"), "")
	writeFile(t, filepath.Join(root, "nested", "empty.bin"), "")
	writeFile(t, filepath.Join(root, "filled.txt"), "content")
	ws := env.create(t, "Empty", root, 1)

	entries := env.entries(t, ws.ID)
	if len(entries) != 1 || entries[0].Path != "filled.txt" {
		t.Fatalf("entries = %+v, want only the non-empty file", entries)
	}
	// Lazy polls must not send the empty files to the importer.
	env.poll(t, ws.ID)
	env.poll(t, ws.ID)
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("import calls = %d, want the non-empty file only", calls)
	}
	if record := env.workspace(t, ws.ID); record.LastError != "" || record.Files != 1 {
		t.Fatalf("record = %+v, want one file and no error from the empty ones", record)
	}

	// Once the empty file gets content it is a normal new file.
	writeFile(t, filepath.Join(root, "empty.txt"), "now it has content")
	env.poll(t, ws.ID)
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("a file that just gained content was imported before it was stable (%d calls)", calls)
	}
	env.poll(t, ws.ID)
	if record := env.workspace(t, ws.ID); record.Files != 2 {
		t.Fatalf("files = %d after the file gained content, want 2 (last error %q)", record.Files, record.LastError)
	}
	entry := findEntry(t, env.entries(t, ws.ID), "empty.txt")
	if entry.SHA256 != sha256Text("now it has content") {
		t.Fatalf("entry sha = %q, want the new content", entry.SHA256)
	}
	if calls := env.library.importCount(); calls != 2 {
		t.Fatalf("import calls = %d, want 2", calls)
	}
}

// TestTrackedFileTruncatedToEmptyBecomesMissing covers the consequence of
// ignoring zero-byte files: a tracked file truncated to nothing looks gone, is
// marked missing with its asset kept, and re-enters through the returning-file
// path when it gets content again.
func TestTrackedFileTruncatedToEmptyBecomesMissing(t *testing.T) {
	env := newTestEnv(t, time.Hour)
	root := t.TempDir()
	path := filepath.Join(root, "edit.txt")
	writeFile(t, path, "original content")
	ws := env.create(t, "Truncated", root, 1)
	tracked := findEntry(t, env.entries(t, ws.ID), "edit.txt")
	env.drainChanges()

	// Truncated to zero bytes: two polls mark it missing, nothing is imported.
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	env.poll(t, ws.ID)
	if record := env.workspace(t, ws.ID); record.Missing != 0 {
		t.Fatalf("missing = %d after one poll, want it to wait for a second poll", record.Missing)
	}
	env.poll(t, ws.ID)
	record := env.workspace(t, ws.ID)
	if record.Missing != 1 || record.Files != 0 {
		t.Fatalf("counters after truncation = missing %d, files %d; want 1/0", record.Missing, record.Files)
	}
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("truncating a file caused %d imports, want the original one only", calls)
	}
	missing := findEntry(t, env.entries(t, ws.ID), "edit.txt")
	if !missing.Missing || missing.AssetID != tracked.AssetID {
		t.Fatalf("missing entry = %+v, want the asset preserved and the flag set", missing)
	}
	removed := env.waitChange(t, "removed change", func(change Change) bool { return change.Removed == 1 })
	if removed.Errors != 0 {
		t.Fatalf("change = %+v, want no import errors", removed)
	}

	// The same content comes back: the flag clears without an import.
	writeFile(t, path, "original content")
	env.poll(t, ws.ID)
	env.poll(t, ws.ID)
	record = env.workspace(t, ws.ID)
	if record.Missing != 0 || record.Files != 1 {
		t.Fatalf("counters after the file returned = missing %d, files %d; want 0/1", record.Missing, record.Files)
	}
	if calls := env.library.importCount(); calls != 1 {
		t.Fatalf("a returned unchanged file caused %d imports, want 1", calls)
	}
	if entry := findEntry(t, env.entries(t, ws.ID), "edit.txt"); entry.SHA256 != tracked.SHA256 {
		t.Fatalf("entry sha = %q, want the tracked content", entry.SHA256)
	}

	// Truncated again, then different content returns as a version.
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	env.poll(t, ws.ID)
	env.poll(t, ws.ID)
	if record := env.workspace(t, ws.ID); record.Missing != 1 {
		t.Fatalf("missing = %d after the second truncation, want 1", record.Missing)
	}
	writeFile(t, path, "an edited version with different bytes")
	env.poll(t, ws.ID)
	env.poll(t, ws.ID)
	record = env.workspace(t, ws.ID)
	if record.Missing != 0 || record.Files != 1 || record.Versions != 1 {
		t.Fatalf("counters = missing %d, files %d, versions %d; want 0/1/1", record.Missing, record.Files, record.Versions)
	}
	calls := env.library.importCalls()
	if len(calls) != 2 || calls[1].versionOf != tracked.AssetID {
		t.Fatalf("import calls = %+v, want a version import of %q", calls, tracked.AssetID)
	}
	entry := findEntry(t, env.entries(t, ws.ID), "edit.txt")
	if entry.SHA256 != sha256Text("an edited version with different bytes") || entry.AssetID != tracked.AssetID {
		t.Fatalf("entry = %+v, want the new content of the same asset", entry)
	}
}
