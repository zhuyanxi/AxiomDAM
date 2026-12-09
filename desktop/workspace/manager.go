package workspace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// phaseIdle is the state of a workspace that has nothing to do.
	phaseIdle = "idle"
	// phaseScanning is set while the watcher walks a workspace.
	phaseScanning = "scanning"
	// phaseImporting is set while the watcher imports a file.
	phaseImporting = "importing"
	// phasePaused is set while the user paused a workspace.
	phasePaused = "paused"
	// phaseError is set after a failed scan or import, until the retry works.
	phaseError = "error"

	// retryBackoff is how long a workspace waits after a failed scan before
	// the watcher touches it again.
	retryBackoff = 30 * time.Second
	// minPollInterval keeps a pathological SetPollInterval from turning the
	// watcher into a busy loop.
	minPollInterval = time.Millisecond
	// maxWorkspaceNameLength matches the title rules of the rest of the app.
	maxWorkspaceNameLength = 100
)

// managedWorkspace is the mutable state of one workspace. The record is the
// copy handed to the window; entries and the persistence flags are what the
// watcher works with.
type managedWorkspace struct {
	record  Workspace
	entries map[string]Entry
	// entriesDirty is set when entries changed and still have to be written.
	entriesDirty bool

	// canonicalPath is the symlink-free form of record.Path, used to reject
	// nested workspace roots.
	canonicalPath string

	// ctx is the lifetime of scans and imports of this workspace; pausing,
	// removing and closing the manager cancel it.
	ctx    context.Context
	cancel context.CancelFunc

	// nextAttempt is when an errored workspace may be scanned again; force asks
	// for a scan regardless (Create, Scan and resume set it).
	nextAttempt time.Time
	force       bool

	// pending holds the last observation of a file that is not stable yet, so
	// a file still being copied is not imported half-written. pendingMissing
	// counts polls in which a file was already gone. Both are only touched by
	// the watcher goroutine, which is the manager's single scanner.
	pending        map[string]fileObservation
	pendingMissing map[string]bool
}

// NewManager loads the workspaces saved under dataDir and starts watching
// them. context of a manager is its own: Close stops it.
func NewManager(dataDir string, deps Deps) (*Manager, error) {
	if deps.Import == nil {
		return nil, errors.New("workspace manager needs an importer")
	}
	if deps.CreateCollection == nil {
		return nil, errors.New("workspace manager needs a collection factory")
	}
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("workspace manager needs a data directory")
	}
	directory, err := filepath.Abs(strings.TrimSpace(dataDir))
	if err != nil {
		return nil, fmt.Errorf("resolve the workspace storage directory: %w", err)
	}
	manager := &Manager{
		dataDir:          filepath.Clean(directory),
		dataDirCanonical: canonicalPath(directory),
		deps:             deps,
		interval:         normalizeInterval(deps.Interval),
		retryDelay:       retryBackoff,
		byID:             make(map[string]*managedWorkspace),
		wake:             make(chan struct{}, 1),
		closeDone:        make(chan struct{}),
	}
	manager.ctx, manager.cancel = context.WithCancel(context.Background())
	if err := manager.load(); err != nil {
		manager.cancel()
		return nil, err
	}
	for _, st := range manager.workspaces {
		// Phase, progress and messages are runtime state; a crashed session
		// must not leave the window showing an import that is over.
		st.record.Phase = phaseIdle
		st.record.Importing = ""
		st.record.ImportDone = 0
		st.record.ImportTotal = 0
		if st.record.Paused {
			st.record.Phase = phasePaused
			continue
		}
		// Scan at startup: changes made while the app was closed are caught
		// here, not after the first interval.
		st.force = true
	}
	manager.wg.Add(1)
	go manager.watch()
	return manager, nil
}

// Close stops the watcher and saves the current state. It cancels in-flight
// imports and waits for the watcher goroutine, and it is safe to call more
// than once.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		done := m.closeDone
		m.mu.Unlock()
		<-done
		m.mu.Lock()
		err := m.closeErr
		m.mu.Unlock()
		return err
	}
	m.closed = true
	m.cancel()
	done := m.closeDone
	m.mu.Unlock()
	m.wg.Wait()
	m.mu.Lock()
	m.closeErr = m.saveLocked()
	err := m.closeErr
	m.mu.Unlock()
	close(done)
	return err
}

// List returns the workspaces, copies of the manager's state, in creation
// order.
func (m *Manager) List() []Workspace {
	m.mu.Lock()
	defer m.mu.Unlock()
	workspaces := make([]Workspace, 0, len(m.workspaces))
	for _, st := range m.workspaces {
		workspaces = append(workspaces, st.record)
	}
	return workspaces
}

// Get returns one workspace by id.
func (m *Manager) Get(id string) (Workspace, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.byID[id]
	if !ok {
		return Workspace{}, false
	}
	return st.record, true
}

// Create binds name to the directory path, makes its collection, and starts
// its first scan right away. The scan runs in the background.
func (m *Manager) Create(ctx context.Context, name, path string) (Workspace, error) {
	m.createMu.Lock()
	defer m.createMu.Unlock()
	if err := ctx.Err(); err != nil {
		return Workspace{}, err
	}
	name = strings.TrimSpace(name)
	if length := utf8.RuneCountInString(name); length < 1 || length > maxWorkspaceNameLength {
		return Workspace{}, fmt.Errorf("workspace name must contain 1 to %d characters", maxWorkspaceNameLength)
	}
	cleanPath, err := validateWorkspacePath(path)
	if err != nil {
		return Workspace{}, err
	}
	canonical := canonicalPath(cleanPath)
	if sameOrNestedPath(m.dataDirCanonical, canonical) {
		return Workspace{}, fmt.Errorf("%w: a workspace cannot be the desktop data directory or a directory inside it", ErrInvalidPath)
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Workspace{}, ErrClosed
	}
	if err := m.conflictLocked(name, canonical); err != nil {
		m.mu.Unlock()
		return Workspace{}, err
	}
	m.mu.Unlock()
	collectionID, err := m.deps.CreateCollection(ctx, name)
	if err != nil {
		return Workspace{}, fmt.Errorf("create the workspace collection: %w", err)
	}
	now := time.Now()
	record := Workspace{
		ID:           newWorkspaceID(),
		Name:         name,
		Path:         cleanPath,
		CollectionID: collectionID,
		CreatedAt:    now,
		UpdatedAt:    now,
		Phase:        phaseIdle,
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Workspace{}, ErrClosed
	}
	// Remove cannot introduce a conflict while createMu is held and another
	// Create is serialized by createMu, but check anyway in case the locked
	// section above ever changes.
	if err := m.conflictLocked(name, canonical); err != nil {
		m.mu.Unlock()
		return Workspace{}, err
	}
	st := m.newManagedLocked(record, canonical)
	st.force = true
	m.workspaces = append(m.workspaces, st)
	m.byID[record.ID] = st
	if err := m.saveWorkspaceRecordLocked(); err != nil {
		st.cancel()
		m.removeLocked(record.ID)
		m.mu.Unlock()
		return Workspace{}, fmt.Errorf("save the new workspace: %w", err)
	}
	m.mu.Unlock()
	m.wakeWatcher()
	return record, nil
}

// Remove stops watching a workspace and forgets it and its files. The
// collection and its assets stay in the library.
func (m *Manager) Remove(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrClosed
	}
	st, ok := m.byID[id]
	if !ok {
		m.mu.Unlock()
		return ErrNotFound
	}
	st.cancel()
	m.removeLocked(id)
	saveErr := m.saveWorkspaceRecordLocked()
	m.mu.Unlock()
	removeErr := os.Remove(m.entriesPath(id))
	if errors.Is(removeErr, os.ErrNotExist) {
		removeErr = nil
	}
	m.wakeWatcher()
	return errors.Join(saveErr, removeErr)
}

// SetPaused pauses or resumes a workspace and returns its new state.
func (m *Manager) SetPaused(id string, paused bool) (Workspace, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Workspace{}, ErrClosed
	}
	st, ok := m.byID[id]
	if !ok {
		m.mu.Unlock()
		return Workspace{}, ErrNotFound
	}
	if st.record.Paused == paused {
		record := st.record
		m.mu.Unlock()
		return record, nil
	}
	now := time.Now()
	st.record.Paused = paused
	st.record.UpdatedAt = now
	st.record.Importing = ""
	st.record.ImportDone = 0
	st.record.ImportTotal = 0
	if paused {
		st.record.Phase = phasePaused
		st.cancel()
	} else {
		st.record.Phase = phaseIdle
		// A fresh context: the previous one died with the pause.
		st.ctx, st.cancel = context.WithCancel(m.ctx)
		st.nextAttempt = time.Time{}
		st.force = true // catch up with whatever changed while paused
	}
	err := m.saveWorkspaceRecordLocked()
	record := st.record
	m.mu.Unlock()
	m.wakeWatcher()
	return record, err
}

// Scan asks for an immediate scan of a workspace. It does not wait for it.
func (m *Manager) Scan(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	st, ok := m.byID[id]
	if !ok {
		return ErrNotFound
	}
	if st.record.Paused {
		return nil
	}
	st.force = true
	m.wakeWatcher()
	return nil
}

// Entries returns the files a workspace tracks, sorted by path.
func (m *Manager) Entries(id string) ([]Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	st, ok := m.byID[id]
	if !ok {
		return nil, ErrNotFound
	}
	entries := make([]Entry, 0, len(st.entries))
	for _, entry := range st.entries {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

// SetPollInterval changes how often the watcher polls. Tests use a short
// interval; the window leaves it at DefaultPollInterval.
func (m *Manager) SetPollInterval(interval time.Duration) {
	interval = normalizeInterval(interval)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	changed := interval != m.interval
	m.interval = interval
	m.mu.Unlock()
	if changed {
		// Wake the watcher so the new interval applies at once: the watcher
		// re-reads it before it goes back to waiting.
		m.wakeWatcher()
	}
}

// setRetryDelay shortens or lengthens the error backoff. Tests use it to see a
// retry within a test's lifetime; the app keeps retryBackoff.
func (m *Manager) setRetryDelay(delay time.Duration) {
	if delay <= 0 {
		return
	}
	m.mu.Lock()
	m.retryDelay = delay
	m.mu.Unlock()
}

// setTestHookScan installs a callback that the watcher runs after every scan.
// Only the unit tests use it to step the watcher.
func (m *Manager) setTestHookScan(hook func(id string)) {
	m.mu.Lock()
	m.testHookScan = hook
	m.mu.Unlock()
}

// watch is the manager's single watcher goroutine: it scans what is due, then
// waits for the poll interval, a wake-up or Close.
func (m *Manager) watch() {
	defer m.wg.Done()
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	for {
		if m.ctx.Err() != nil {
			return
		}
		m.scanDue()
		if m.ctx.Err() != nil {
			return
		}
		timer.Reset(m.pollInterval())
		select {
		case <-m.ctx.Done():
			timer.Stop()
			return
		case <-m.wake:
			timer.Stop()
			select {
			case <-timer.C:
			default:
			}
		case <-timer.C:
		}
	}
}

// scanDue scans every workspace that is not paused and not backing off. It is
// the watcher goroutine that runs the scans, one at a time, so imports never
// overlap.
func (m *Manager) scanDue() {
	m.mu.Lock()
	states := make([]*managedWorkspace, len(m.workspaces))
	copy(states, m.workspaces)
	m.mu.Unlock()
	for _, st := range states {
		if m.ctx.Err() != nil {
			return
		}
		if !m.beginScan(st) {
			continue
		}
		m.scan(st)
	}
}

// beginScan reports whether st is due for a scan and clears its force flag.
func (m *Manager) beginScan(st *managedWorkspace) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil || m.byID[st.record.ID] != st || st.record.Paused {
		return false
	}
	if !st.force && time.Now().Before(st.nextAttempt) {
		return false
	}
	st.force = false
	return true
}

// pollInterval is read under the lock because SetPollInterval may change it
// from another goroutine.
func (m *Manager) pollInterval() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.interval
}

// wakeWatcher nudges the watcher without blocking: the buffered token stays
// until the watcher picks it up.
func (m *Manager) wakeWatcher() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// newManagedLocked builds the runtime state of a workspace. The caller holds
// m.mu.
func (m *Manager) newManagedLocked(record Workspace, canonical string) *managedWorkspace {
	ctx, cancel := context.WithCancel(m.ctx)
	return &managedWorkspace{
		record:         record,
		entries:        make(map[string]Entry),
		canonicalPath:  canonical,
		ctx:            ctx,
		cancel:         cancel,
		pending:        make(map[string]fileObservation),
		pendingMissing: make(map[string]bool),
	}
}

// conflictLocked reports a name or directory that another workspace already
// uses. The caller holds m.mu.
func (m *Manager) conflictLocked(name, canonical string) error {
	for _, existing := range m.workspaces {
		if strings.EqualFold(strings.TrimSpace(existing.record.Name), name) {
			return fmt.Errorf("%w: a workspace named %q already exists", ErrConflict, existing.record.Name)
		}
		if sameOrNestedPath(existing.canonicalPath, canonical) || sameOrNestedPath(canonical, existing.canonicalPath) {
			return fmt.Errorf("%w: %q is the directory of the workspace %q or a directory inside it", ErrConflict, existing.record.Path, existing.record.Name)
		}
	}
	return nil
}

// removeLocked forgets a workspace. The caller holds m.mu.
func (m *Manager) removeLocked(id string) {
	delete(m.byID, id)
	for index, st := range m.workspaces {
		if st.record.ID == id {
			m.workspaces = append(m.workspaces[:index], m.workspaces[index+1:]...)
			return
		}
	}
}

// recountLocked recomputes the file counters from the entries, so the numbers
// the window shows can never drift from what is tracked. The caller holds
// m.mu.
func (m *Manager) recountLocked(st *managedWorkspace) {
	files, missing := 0, 0
	for _, entry := range st.entries {
		if entry.Missing {
			missing++
		} else {
			files++
		}
	}
	st.record.Files = files
	st.record.Missing = missing
}

// runScanHook lets the tests step the watcher. It reads the hook under the
// lock and calls it outside, so a hook may call back into the manager.
func (m *Manager) runScanHook(id string) {
	m.mu.Lock()
	hook := m.testHookScan
	m.mu.Unlock()
	if hook != nil {
		hook(id)
	}
}

// normalizeInterval turns an unusable interval into the default and keeps the
// watcher out of a busy loop.
func normalizeInterval(interval time.Duration) time.Duration {
	if interval <= 0 {
		return DefaultPollInterval
	}
	if interval < minPollInterval {
		return minPollInterval
	}
	return interval
}

// validateWorkspacePath turns a user-provided directory into an absolute clean
// path and checks that it is an existing readable directory.
func validateWorkspacePath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("%w: choose a directory", ErrInvalidPath)
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%w: the path must be absolute", ErrInvalidPath)
	}
	cleanPath := filepath.Clean(path)
	info, err := os.Stat(cleanPath)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%w: %q does not exist", ErrInvalidPath, cleanPath)
	}
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w: %q is not a directory", ErrInvalidPath, cleanPath)
	}
	directory, err := os.Open(cleanPath)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	_, readErr := directory.ReadDir(1)
	closeErr := directory.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return "", fmt.Errorf("%w: the directory cannot be read: %v", ErrInvalidPath, readErr)
	}
	if closeErr != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidPath, closeErr)
	}
	return cleanPath, nil
}

// canonicalPath resolves symlinks in the longest existing prefix of path, so
// two spellings of the same directory compare equal.
func canonicalPath(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	absolute = filepath.Clean(absolute)
	current := absolute
	var suffix []string
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			for index := len(suffix) - 1; index >= 0; index-- {
				resolved = filepath.Join(resolved, suffix[index])
			}
			return filepath.Clean(resolved)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return absolute
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
}

// sameOrNestedPath reports whether candidate is parent itself or lives inside
// it.
func sameOrNestedPath(parent, candidate string) bool {
	relative, err := filepath.Rel(parent, candidate)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator)))
}

// newWorkspaceID makes an identifier that is unique and safe to use as a file
// name, in the UUID shape the rest of the catalog uses.
func newWorkspaceID() string {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		// crypto/rand only fails when the OS random source is broken; a
		// timestamp keeps the manager usable instead of panicking.
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	buffer[6] = (buffer[6] & 0x0f) | 0x40
	buffer[8] = (buffer[8] & 0x3f) | 0x80
	var encoded [36]byte
	hex.Encode(encoded[0:8], buffer[0:4])
	encoded[8] = '-'
	hex.Encode(encoded[9:13], buffer[4:6])
	encoded[13] = '-'
	hex.Encode(encoded[14:18], buffer[6:8])
	encoded[18] = '-'
	hex.Encode(encoded[19:23], buffer[8:10])
	encoded[23] = '-'
	hex.Encode(encoded[24:36], buffer[10:16])
	return string(encoded[:])
}

// validWorkspaceID checks that an id read from disk cannot escape the entries
// directory.
func validWorkspaceID(id string) bool {
	if length := len(id); length < 1 || length > 64 {
		return false
	}
	for _, char := range id {
		switch {
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case char >= '0' && char <= '9':
		case char == '-' || char == '_':
		default:
			return false
		}
	}
	return true
}
