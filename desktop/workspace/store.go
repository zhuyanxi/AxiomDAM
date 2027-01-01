package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// storeVersion is the on-disk format version of both workspace files. It
	// changes when the JSON shape changes incompatibly.
	storeVersion = 1

	workspacesDirectoryName = "workspaces"
	entriesDirectoryName    = "entries"
	workspacesFileName      = "workspaces.json"
)

// workspaceFile is the envelope of <dataDir>/workspaces/workspaces.json.
type workspaceFile struct {
	Version    int         `json:"version"`
	Workspaces []Workspace `json:"workspaces"`
}

// entriesFile is the envelope of <dataDir>/workspaces/entries/<id>.json. The
// map key is the path relative to the workspace root, so a workspace's files
// can be compared without loading the whole record.
type entriesFile struct {
	Version int              `json:"version"`
	Entries map[string]Entry `json:"entries"`
}

// workspacesDirectory is where all workspace persistence of one library lives.
func (m *Manager) workspacesDirectory() string {
	return filepath.Join(m.dataDir, workspacesDirectoryName)
}

// workspacesPath is the workspace record file.
func (m *Manager) workspacesPath() string {
	return filepath.Join(m.workspacesDirectory(), workspacesFileName)
}

// entriesDirectory holds one file per workspace with the files it tracks.
func (m *Manager) entriesDirectory() string {
	return filepath.Join(m.workspacesDirectory(), entriesDirectoryName)
}

// entriesPath is the tracked-file file of one workspace.
func (m *Manager) entriesPath(id string) string {
	return filepath.Join(m.entriesDirectory(), id+".json")
}

// load reads the workspace records and the tracked files of each of them. It
// is called before the watcher starts, so it does not lock.
func (m *Manager) load() error {
	records, err := loadWorkspaceFile(m.workspacesPath())
	if err != nil {
		return err
	}
	for _, record := range records {
		if !validWorkspaceID(record.ID) {
			return fmt.Errorf("workspace store %q holds an invalid workspace id %q", m.workspacesPath(), record.ID)
		}
		if _, exists := m.byID[record.ID]; exists {
			return fmt.Errorf("workspace store %q holds the workspace id %q twice", m.workspacesPath(), record.ID)
		}
		if strings.TrimSpace(record.Name) == "" {
			return fmt.Errorf("workspace store %q holds a workspace without a name", m.workspacesPath())
		}
		path, err := filepath.Abs(strings.TrimSpace(record.Path))
		if err != nil {
			return fmt.Errorf("workspace store %q holds an invalid directory %q: %w", m.workspacesPath(), record.Path, err)
		}
		record.Path = filepath.Clean(path)
		entries, err := loadEntriesFile(m.entriesPath(record.ID))
		if err != nil {
			return err
		}
		st := m.newManagedLocked(record, canonicalPath(record.Path))
		st.entries = entries
		m.recountLocked(st)
		m.workspaces = append(m.workspaces, st)
		m.byID[record.ID] = st
	}
	return nil
}

// loadWorkspaceFile reads the workspace record file; a missing file is an
// empty library.
func loadWorkspaceFile(path string) ([]Workspace, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the workspace store: %w", err)
	}
	var file workspaceFile
	if err := json.Unmarshal(content, &file); err != nil {
		return nil, fmt.Errorf("read the workspace store %q: %w", path, err)
	}
	if file.Version < 0 || file.Version > storeVersion {
		return nil, fmt.Errorf("workspace store %q has unsupported version %d", path, file.Version)
	}
	return file.Workspaces, nil
}

// loadEntriesFile reads the tracked files of one workspace; a missing file
// means the workspace has no tracked files yet.
func loadEntriesFile(path string) (map[string]Entry, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]Entry), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the workspace files: %w", err)
	}
	var file entriesFile
	if err := json.Unmarshal(content, &file); err != nil {
		return nil, fmt.Errorf("read the workspace files %q: %w", path, err)
	}
	if file.Version < 0 || file.Version > storeVersion {
		return nil, fmt.Errorf("workspace files %q have unsupported version %d", path, file.Version)
	}
	entries := make(map[string]Entry, len(file.Entries))
	for relative, entry := range file.Entries {
		if relative == "" {
			continue
		}
		// The path is both the map key and a field of the entry; trust the key
		// and repair the copy so both always agree.
		entry.Path = relative
		entries[relative] = entry
	}
	return entries, nil
}

// saveWorkspaceRecordLocked writes the workspace record file. The caller
// holds m.mu, so the snapshot and the write cannot interleave with another
// persistence of the manager.
func (m *Manager) saveWorkspaceRecordLocked() error {
	file := workspaceFile{
		Version:    storeVersion,
		Workspaces: make([]Workspace, 0, len(m.workspaces)),
	}
	for _, st := range m.workspaces {
		file.Workspaces = append(file.Workspaces, st.record)
	}
	return writeJSONFile(m.workspacesPath(), file)
}

// saveEntriesLocked writes the tracked files of one workspace. The caller
// holds m.mu.
func (m *Manager) saveEntriesLocked(st *managedWorkspace) error {
	file := entriesFile{
		Version: storeVersion,
		Entries: make(map[string]Entry, len(st.entries)),
	}
	for relative, entry := range st.entries {
		file.Entries[relative] = entry
	}
	return writeJSONFile(m.entriesPath(st.record.ID), file)
}

// saveLocked writes the complete state: used by Close, which runs after the
// watcher stopped and therefore owns the state exclusively.
func (m *Manager) saveLocked() error {
	errs := []error{m.saveWorkspaceRecordLocked()}
	for _, st := range m.workspaces {
		errs = append(errs, m.saveEntriesLocked(st))
	}
	return errors.Join(errs...)
}

// writeJSONFile marshals value and writes it atomically: a temporary file in
// the target directory, then a rename, so a crash never leaves a half-written
// workspace store. The files and their directories are private to the user.
func writeJSONFile(path string, value any) error {
	content, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", filepath.Base(path), err)
	}
	content = append(content, '\n')
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return fmt.Errorf("create the workspace store directory: %w", err)
	}
	if err := os.Chmod(directory, 0700); err != nil {
		return fmt.Errorf("protect the workspace store directory: %w", err)
	}
	temporary, err := os.CreateTemp(directory, ".workspace-*")
	if err != nil {
		return fmt.Errorf("create a temporary workspace file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0600); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(content); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("replace %s: %w", filepath.Base(path), err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	handle, err := os.Open(directory)
	if err != nil {
		return err
	}
	return errors.Join(handle.Sync(), handle.Close())
}
