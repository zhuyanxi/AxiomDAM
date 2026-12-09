package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// fileObservation is what one poll saw of a file: the cheap identity the
// watcher compares between polls. Content is only hashed once a file that
// changed looked identical on two consecutive polls.
type fileObservation struct {
	size    int64
	modTime int64 // Unix nanoseconds
}

// hashBufferSize is the read size used to stream a file into SHA-256; large
// enough to keep an import's hash from being the bottleneck on big files.
const hashBufferSize = 128 * 1024

// scanRun is what one scan of one workspace works with. The path, collection
// and name are captured once at the start so the rest of the scan does not
// race with the window pausing, removing or renaming the workspace.
type scanRun struct {
	state         *managedWorkspace
	id            string
	name          string
	root          string
	canonicalRoot string
	collectionID  string
	ctx           context.Context
	firstScan     bool
	change        Change
}

// scanCandidate is a file that looked stable on two consecutive polls and now
// has to be hashed and maybe imported.
type scanCandidate struct {
	path        string // relative to the root, slash separated
	observation fileObservation
	entry       Entry
	hasEntry    bool
	// returning is set when the file had been missing and came back; it only
	// clears the flag and records the timestamps unless the content changed.
	returning bool
}

// scan walks one workspace, reconciles what is on disk with the tracked
// entries and imports what has to be imported. It runs on the watcher
// goroutine; every mutation of the manager state happens in a short locked
// section, and the hashing and importing run without the lock.
func (m *Manager) scan(st *managedWorkspace) {
	now := time.Now()
	m.mu.Lock()
	if m.closed || m.byID[st.record.ID] != st || st.record.Paused || st.ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	run := &scanRun{
		state:         st,
		id:            st.record.ID,
		name:          st.record.Name,
		root:          st.record.Path,
		canonicalRoot: st.canonicalPath,
		collectionID:  st.record.CollectionID,
		ctx:           st.ctx,
		firstScan:     st.record.LastScanAt.IsZero(),
		change:        Change{WorkspaceID: st.record.ID, Name: st.record.Name},
	}
	st.record.Phase = phaseScanning
	st.record.LastScanAt = now
	m.mu.Unlock()
	defer m.runScanHook(run.id)

	observed, err := m.observeWorkspace(run.ctx, run.root, run.canonicalRoot)
	if err != nil {
		if run.ctx.Err() != nil {
			return // paused, removed or closed: not an error of the directory
		}
		run.change.Errors++
		run.change.Err = err.Error()
		m.setScanError(run, err)
		m.finishScan(run)
		return
	}
	candidates := m.reconcile(run, observed)
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].path < candidates[j].path })
	for _, candidate := range candidates {
		if run.ctx.Err() != nil || m.ctx.Err() != nil {
			return
		}
		m.processCandidate(run, candidate)
	}
	m.finishScan(run)
}

// observeWorkspace walks root and records the size and modify time of every
// regular file it may watch. Hidden names, symlinks and the desktop data
// directory (when the root contains it) are skipped. Any walk error aborts the
// reconciliation: marking files missing because a directory became temporarily
// unreadable would be worse than one failed poll.
func (m *Manager) observeWorkspace(ctx context.Context, root, canonicalRoot string) (map[string]fileObservation, error) {
	observations := make(map[string]fileObservation)
	root = filepath.Clean(root)
	dataDirectory := m.dataDirCanonical
	// The data directory can only appear inside the tree when the root
	// contains it; checking that once saves a symlink resolution per directory
	// on the common case.
	skipDataDirectory := dataDirectory != "" && sameOrNestedPath(canonicalRoot, dataDirectory)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			// Never follow links: they may leave the workspace, loop or point
			// into the library itself.
			return nil
		}
		if entry.IsDir() {
			if skipDataDirectory && sameOrNestedPath(dataDirectory, canonicalPath(path)) {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if info.Size() == 0 {
			// The library cannot ingest an empty file (the importer rejects
			// zero-byte files), so it is not tracked: retrying it forever only
			// produced an error every backoff. It is picked up once it has
			// content, and a tracked file truncated to nothing looks missing.
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		observations[filepath.ToSlash(relative)] = fileObservation{
			size:    info.Size(),
			modTime: info.ModTime().UnixNano(),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return observations, nil
}

// reconcile compares one poll with the tracked entries: it marks files that
// stayed missing as missing, remembers the files that changed so the next poll
// can confirm they are stable, and returns the candidates that are stable
// now. It only mutates the manager state under the lock.
func (m *Manager) reconcile(run *scanRun, observed map[string]fileObservation) []scanCandidate {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := run.state
	if m.closed || m.byID[run.id] != st || st.record.Paused || run.ctx.Err() != nil {
		return nil
	}
	var candidates []scanCandidate
	for relative, observation := range observed {
		entry, tracked := st.entries[relative]
		switch {
		case !tracked:
			// A file the workspace has never imported: it is new once it
			// looked identical on two consecutive polls.
			if previous, waiting := st.pending[relative]; waiting && previous == observation {
				delete(st.pending, relative)
				candidates = append(candidates, scanCandidate{path: relative, observation: observation})
			} else {
				st.pending[relative] = observation
			}
		case entry.Missing:
			// The file came back. Confirm stability, then let processCandidate
			// decide between clearing the flag and importing a new version.
			if previous, waiting := st.pending[relative]; waiting && previous == observation {
				delete(st.pending, relative)
				candidates = append(candidates, scanCandidate{
					path: relative, observation: observation,
					entry: entry, hasEntry: true, returning: true,
				})
			} else {
				st.pending[relative] = observation
			}
		case entry.Size == observation.size && entry.ModTime == observation.modTime:
			// Unchanged, or touched with the same content later: no work.
			delete(st.pending, relative)
		default:
			// Changed: hash only after it looked identical on two polls, so a
			// file still being written is not read mid-copy.
			if previous, waiting := st.pending[relative]; waiting && previous == observation {
				delete(st.pending, relative)
				candidates = append(candidates, scanCandidate{
					path: relative, observation: observation, entry: entry, hasEntry: true,
				})
			} else {
				st.pending[relative] = observation
			}
		}
	}
	for relative := range st.pending {
		if _, observed := observed[relative]; !observed {
			delete(st.pending, relative)
		}
	}
	for relative := range st.pendingMissing {
		if _, observed := observed[relative]; observed {
			delete(st.pendingMissing, relative)
		}
	}
	missingChanged := false
	for relative, entry := range st.entries {
		if _, present := observed[relative]; present || entry.Missing {
			continue
		}
		if st.pendingMissing[relative] {
			// Gone on two consecutive polls: only mark it, never trash the
			// asset. The library keeps the asset and its collections.
			delete(st.pendingMissing, relative)
			entry.Missing = true
			entry.UpdatedAt = time.Now()
			st.entries[relative] = entry
			missingChanged = true
			run.change.Removed++
		} else {
			st.pendingMissing[relative] = true
		}
	}
	if missingChanged {
		st.entriesDirty = true
		m.recountLocked(st)
	}
	return candidates
}

// processCandidate hashes a stable candidate, compares it with the tracked
// content and either records the new timestamps, imports a new version or
// imports a new asset.
func (m *Manager) processCandidate(run *scanRun, candidate scanCandidate) {
	fullPath := filepath.Join(run.root, filepath.FromSlash(candidate.path))
	var digest string
	if candidate.hasEntry {
		hashed, err := hashFile(run.ctx, fullPath)
		if err != nil {
			if run.ctx.Err() != nil {
				return
			}
			m.recordCandidateError(run, candidate, err)
			return
		}
		digest = hashed
		// The file may have changed while it was hashed. Do not import a
		// mixture: record the newer observation and wait for stability again.
		info, err := os.Stat(fullPath)
		if err != nil {
			if run.ctx.Err() != nil {
				return
			}
			if errors.Is(err, os.ErrNotExist) {
				return // gone again; the next poll marks it missing
			}
			m.recordCandidateError(run, candidate, err)
			return
		}
		if !info.Mode().IsRegular() {
			return
		}
		observation := fileObservation{size: info.Size(), modTime: info.ModTime().UnixNano()}
		if observation != candidate.observation {
			m.rearmObservation(run, candidate.path, observation)
			return
		}
		if digest == candidate.entry.SHA256 {
			// Same bytes, new timestamps: keep the asset, record the metadata.
			m.applyTouch(run, candidate)
			return
		}
	}
	versionOf := ""
	if candidate.hasEntry && candidate.entry.AssetID != "" {
		versionOf = candidate.entry.AssetID
	}
	if !m.beginImport(run, candidate) {
		return
	}
	result, err := m.deps.Import(run.ctx, fullPath, run.collectionID, versionOf, func(done, total int64) {
		m.setImportProgress(run, candidate.path, done, total)
	})
	if err != nil {
		if run.ctx.Err() != nil || m.ctx.Err() != nil {
			return // cancelled by pause, remove or Close
		}
		m.recordCandidateError(run, candidate, err)
		return
	}
	if run.ctx.Err() != nil || m.ctx.Err() != nil {
		// The import may have reached the library after the workspace was
		// paused or removed; forget the record instead of resurrecting it.
		return
	}
	if digest == "" {
		digest = result.SHA256
		if digest == "" {
			// The importer should report the hash; hash the file ourselves so
			// the entry still detects a later unchanged touch.
			if hashed, hashErr := hashFile(run.ctx, fullPath); hashErr == nil {
				digest = hashed
			}
		}
	}
	m.commitImport(run, candidate, digest, result)
}

// applyTouch records the new timestamps of a file whose content did not
// change. No version is imported and the asset stays as it is.
func (m *Manager) applyTouch(run *scanRun, candidate scanCandidate) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := run.state
	if m.closed || m.byID[run.id] != st || st.record.Paused || run.ctx.Err() != nil {
		return
	}
	entry, tracked := st.entries[candidate.path]
	if !tracked {
		return
	}
	entry.Missing = false
	entry.Size = candidate.observation.size
	entry.ModTime = candidate.observation.modTime
	entry.UpdatedAt = time.Now()
	st.entries[candidate.path] = entry
	st.entriesDirty = true
	m.recountLocked(st)
	delete(st.pending, candidate.path)
	delete(st.pendingMissing, candidate.path)
}

// beginImport switches the workspace to the importing phase for the UI. It
// reports whether the scan may go on.
func (m *Manager) beginImport(run *scanRun, candidate scanCandidate) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := run.state
	if m.closed || m.byID[run.id] != st || st.record.Paused || run.ctx.Err() != nil || m.ctx.Err() != nil {
		return false
	}
	st.record.Phase = phaseImporting
	st.record.Importing = candidate.path
	st.record.ImportDone = 0
	st.record.ImportTotal = candidate.observation.size
	return true
}

// setImportProgress publishes the importer's byte progress to the window.
func (m *Manager) setImportProgress(run *scanRun, relative string, done, total int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := run.state
	if m.closed || m.byID[run.id] != st || st.record.Paused {
		return
	}
	st.record.Phase = phaseImporting
	st.record.Importing = relative
	st.record.ImportDone = done
	if total > 0 {
		st.record.ImportTotal = total
	}
}

// commitImport stores the result of a successful import in the entry map.
func (m *Manager) commitImport(run *scanRun, candidate scanCandidate, digest string, result ImportResult) {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	st := run.state
	if m.closed || m.byID[run.id] != st || st.record.Paused || run.ctx.Err() != nil {
		return
	}
	entry := Entry{
		Path:      candidate.path,
		AssetID:   result.AssetID,
		SHA256:    digest,
		Size:      result.Size,
		ModTime:   candidate.observation.modTime,
		UpdatedAt: now,
	}
	if entry.AssetID == "" && candidate.hasEntry {
		entry.AssetID = candidate.entry.AssetID
	}
	if entry.SHA256 == "" {
		entry.SHA256 = candidate.entry.SHA256
	}
	if entry.Size <= 0 {
		entry.Size = candidate.observation.size
	}
	st.entries[candidate.path] = entry
	st.entriesDirty = true
	delete(st.pending, candidate.path)
	delete(st.pendingMissing, candidate.path)
	if candidate.hasEntry {
		st.record.Versions++
		run.change.Updated++
	} else {
		run.change.Added++
	}
	st.record.Phase = phaseScanning
	st.record.Importing = ""
	st.record.ImportDone = 0
	st.record.ImportTotal = 0
	m.recountLocked(st)
}

// rearmObservation remembers a file that changed while it was hashed, so the
// next poll confirms the new state before acting on it.
func (m *Manager) rearmObservation(run *scanRun, relative string, observation fileObservation) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := run.state
	if m.closed || m.byID[run.id] != st || st.record.Paused {
		return
	}
	st.pending[relative] = observation
}

// recordCandidateError keeps the failed file confirmed, so a retry imports it
// on the next scan instead of waiting for two more identical polls, and makes
// the failure visible in the record and in the Change.
func (m *Manager) recordCandidateError(run *scanRun, candidate scanCandidate, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := run.state
	if m.closed || m.byID[run.id] != st || st.record.Paused || run.ctx.Err() != nil {
		return
	}
	st.record.Phase = phaseError
	st.record.LastError = fmt.Sprintf("%s: %v", candidate.path, err)
	st.record.Importing = ""
	st.record.ImportDone = 0
	st.record.ImportTotal = 0
	st.pending[candidate.path] = candidate.observation
	run.change.Errors++
	if run.change.Err == "" {
		run.change.Err = st.record.LastError
	}
}

// setScanError records a failure of the walk itself (a directory that could
// not be read, a file that vanished mid-walk).
func (m *Manager) setScanError(run *scanRun, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := run.state
	if m.closed || m.byID[run.id] != st || st.record.Paused {
		return
	}
	st.record.Phase = phaseError
	st.record.LastError = err.Error()
}

// finishScan publishes the end of a scan: phases, error and retry state,
// counters, persistence and the window callback. It runs exactly once per scan
// that reaches this point.
func (m *Manager) finishScan(run *scanRun) {
	now := time.Now()
	m.mu.Lock()
	st := run.state
	if m.closed || m.byID[run.id] != st {
		m.mu.Unlock()
		return
	}
	if st.record.Paused || run.ctx.Err() != nil {
		st.record.Importing = ""
		st.record.ImportDone = 0
		st.record.ImportTotal = 0
		m.mu.Unlock()
		return
	}
	st.record.Importing = ""
	st.record.ImportDone = 0
	st.record.ImportTotal = 0
	if run.change.Errors > 0 {
		st.record.Phase = phaseError
		if st.record.LastError == "" {
			st.record.LastError = "the scan failed"
		}
		st.nextAttempt = now.Add(m.retryDelay)
	} else {
		st.record.Phase = phaseIdle
		st.record.LastError = ""
		st.nextAttempt = time.Time{}
	}
	persist := run.firstScan || st.entriesDirty || run.change.Errors > 0
	if run.change.Added+run.change.Updated+run.change.Removed+run.change.Errors > 0 {
		run.change.Message = changeMessage(run.name, run.change)
		st.record.LastEvent = run.change.Message
		st.record.LastEventAt = now
		persist = true
	}
	m.recountLocked(st)
	if persist {
		st.record.UpdatedAt = now
		if err := m.saveWorkspaceRecordLocked(); err != nil {
			m.failPersistenceLocked(st, err, now)
		} else if st.entriesDirty {
			if err := m.saveEntriesLocked(st); err != nil {
				m.failPersistenceLocked(st, err, now)
			} else {
				st.entriesDirty = false
			}
		} else {
			st.entriesDirty = false
		}
	}
	change := run.change
	m.mu.Unlock()
	if hasChanges(change) && m.deps.OnChange != nil {
		// Outside the mutex: the window callback may read the manager.
		m.deps.OnChange(change)
	}
}

// failPersistenceLocked reports a workspace that could not be saved and backs
// off, so a full disk does not turn into a busy loop. The caller holds m.mu.
func (m *Manager) failPersistenceLocked(st *managedWorkspace, err error, now time.Time) {
	st.record.Phase = phaseError
	st.record.LastError = fmt.Sprintf("save workspace state: %v", err)
	st.nextAttempt = now.Add(m.retryDelay)
}

// changeMessage is the human summary the window toasts.
func changeMessage(name string, change Change) string {
	var parts []string
	if change.Added > 0 {
		parts = append(parts, fmt.Sprintf("%d added", change.Added))
	}
	if change.Updated > 0 {
		parts = append(parts, fmt.Sprintf("%d updated", change.Updated))
	}
	if change.Removed > 0 {
		parts = append(parts, fmt.Sprintf("%d missing", change.Removed))
	}
	if change.Errors > 0 {
		parts = append(parts, fmt.Sprintf("%d errors", change.Errors))
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("Workspace %q: %s", name, strings.Join(parts, ", "))
}

// hasChanges reports whether a scan has anything to tell the window.
func hasChanges(change Change) bool {
	return change.Added+change.Updated+change.Removed+change.Errors > 0
}

// hashFile streams a file through SHA-256, checking the context between
// blocks so pausing or closing the manager stops a large hash quickly.
func hashFile(ctx context.Context, path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	buffer := make([]byte, hashBufferSize)
	for {
		if err := ctx.Err(); err != nil {
			file.Close()
			return "", err
		}
		read, readErr := file.Read(buffer)
		if read > 0 {
			if _, err := hasher.Write(buffer[:read]); err != nil {
				file.Close()
				return "", err
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			file.Close()
			return "", readErr
		}
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}
