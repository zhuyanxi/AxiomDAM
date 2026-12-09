package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/desktop/workspace"
)

// This file connects the native workspace manager to the window. The manager
// and its persistence live in desktop/workspace; this adapter hands it the
// importer and the collection factory of the local library, and exposes the
// manager's API to the window.

// workspaceImportLimit is the file size cap of workspace imports. It is only a
// sanity bound against importing something absurd: the storage capacity check
// of the importer still refuses files that leave too little free space.
// Manual imports keep the window's configured upload limit.
const workspaceImportLimit int64 = 1 << 40

// workspacePollIntervalEnv overrides how often the watcher polls, in
// milliseconds. Tests and development use it to keep the watcher fast; the
// window leaves it unset and polls at workspace.DefaultPollInterval.
const workspacePollIntervalEnv = "AXIOMDAM_WORKSPACE_POLL_MS"

// workspacePollIntervalMin and workspacePollIntervalMax bound the override so
// a typo cannot turn the watcher into a busy loop or a once-an-hour scanner.
const (
	workspacePollIntervalMin = 10
	workspacePollIntervalMax = 60000
)

// workspaceCollectionNameLimit is the catalog's collection name limit.
const workspaceCollectionNameLimit = 100

// workspaceCollectionNameAttempts bounds the search for a free collection name.
const workspaceCollectionNameAttempts = 1000

// errWorkspacesUnavailable reports that the service has no running workspace
// watcher, which happens only while the service is shutting down or while a
// storage migration restarts it.
var errWorkspacesUnavailable = errors.New("the workspace watcher is not running")

// setWorkspaceListener registers the window callback for background scans. It
// is safe to call before the window exists or while scans are running: the
// watcher reads the callback for every change.
func (service *DesktopService) setWorkspaceListener(fn func(workspace.Change)) {
	service.workspaceMu.Lock()
	defer service.workspaceMu.Unlock()
	service.workspaceListener = fn
}

// workspaceManager returns the running manager, if any.
func (service *DesktopService) workspaceManager() *workspace.Manager {
	service.workspaceMu.RLock()
	defer service.workspaceMu.RUnlock()
	return service.workspaces
}

// requireWorkspaceManager returns the running manager or an error while the
// watcher is stopped. When startup failed because the workspace store cannot
// be read, the error names that store so the window can tell the user what to
// fix.
func (service *DesktopService) requireWorkspaceManager() (*workspace.Manager, error) {
	service.workspaceMu.RLock()
	defer service.workspaceMu.RUnlock()
	if service.workspaces != nil {
		return service.workspaces, nil
	}
	if service.workspaceErr != nil {
		return nil, fmt.Errorf("workspaces are unavailable: %w", service.workspaceErr)
	}
	return nil, errWorkspacesUnavailable
}

// workspaceStoragePath is the record file of the workspace store, named in
// startup warnings and errors so the user can find and recover it.
func workspaceStoragePath(dataDir string) string {
	return filepath.Join(dataDir, "workspaces", "workspaces.json")
}

// startWorkspaces creates the manager for dataDir and starts watching the
// saved workspaces. It is called at startup and by a storage migration after
// the new directory is live; once the service is shutting down it leaves the
// watcher off.
func (service *DesktopService) startWorkspaces(dataDir string) error {
	service.workspaceMu.Lock()
	if service.workspaceStopped {
		service.workspaceMu.Unlock()
		return nil
	}
	service.workspaceMu.Unlock()
	manager, err := workspace.NewManager(dataDir, workspace.Deps{
		Import:           service.importWorkspaceFile,
		CreateCollection: service.createWorkspaceCollection,
		Interval:         workspacePollInterval(),
		OnChange:         service.notifyWorkspaceChange,
	})
	if err != nil {
		// Keep the reason: the app opens without workspaces, and the adapter
		// methods report this error until the workspace store is repaired.
		wrapped := fmt.Errorf("open the workspace storage %s: %w", workspaceStoragePath(dataDir), err)
		service.workspaceMu.Lock()
		service.workspaceErr = wrapped
		service.workspaceMu.Unlock()
		return wrapped
	}
	service.workspaceMu.Lock()
	if service.workspaceStopped {
		// Shutdown began while this manager was being created: close it
		// again instead of watching a store that is about to close.
		service.workspaceMu.Unlock()
		return manager.Close()
	}
	previous := service.workspaces
	service.workspaces = manager
	service.workspaceErr = nil
	service.workspaceMu.Unlock()
	if previous != nil {
		// Migration and shutdown quiesce the previous manager first; Close is
		// idempotent, this only releases a manager a failed startup left over.
		_ = previous.Close()
	}
	return nil
}

// stopWorkspaces quiesces the watcher and waits for in-flight workspace
// imports. The manager stays reachable (and returns its last state) until a
// migration or shutdown finishes, and a later startWorkspaces replaces it.
func (service *DesktopService) stopWorkspaces() error {
	manager := service.workspaceManager()
	if manager == nil {
		return nil
	}
	return manager.Close()
}

// workspacePollInterval reads the poll interval override.
func workspacePollInterval() time.Duration {
	raw := strings.TrimSpace(os.Getenv(workspacePollIntervalEnv))
	if raw == "" {
		return workspace.DefaultPollInterval
	}
	milliseconds, err := strconv.Atoi(raw)
	if err != nil || milliseconds < workspacePollIntervalMin || milliseconds > workspacePollIntervalMax {
		return workspace.DefaultPollInterval
	}
	return time.Duration(milliseconds) * time.Millisecond
}

// importWorkspaceFile is the watcher's importer: it runs the same pipeline as
// a manual import, under the workspace file size limit, and reports the
// content hash and size so the watcher can record them in its entries.
func (service *DesktopService) importWorkspaceFile(ctx context.Context, path, collectionID, versionOf string, progress func(done, total int64)) (workspace.ImportResult, error) {
	imported, err := service.importFile(ctx, path, collectionID, versionOf, workspaceImportLimit, progress)
	if err != nil {
		return workspace.ImportResult{}, err
	}
	if imported.Duplicate && versionOf != "" {
		// The watcher imported bytes that already exist as an older version of
		// this asset, because the user edited the file back to them. The
		// catalog reports that as a duplicate and leaves the current version
		// alone, which would leave the library showing a later version while
		// the workspace tracks the reverted file; make the matching version
		// current again. The caller only records the file after this succeeds,
		// so a failure is retried with the next scan.
		if err := service.makeVersionCurrentByHash(ctx, versionOf, imported.SHA256); err != nil {
			return workspace.ImportResult{}, err
		}
	}
	return workspace.ImportResult{
		AssetID:   imported.Asset.ID,
		SHA256:    imported.SHA256,
		Size:      imported.Size,
		Duplicate: imported.Duplicate,
	}, nil
}

// makeVersionCurrentByHash makes the version of assetID with content hash
// sha256 the current one, if it is not already. It runs under the service's
// read lock like the other catalog access, so a storage migration cannot swap
// the store under it.
func (service *DesktopService) makeVersionCurrentByHash(ctx context.Context, assetID, sha256 string) error {
	return service.readData(func() error {
		versions, err := service.store.Versions(ctx, assetID)
		if err != nil {
			return err
		}
		var target localstore.Version
		found := false
		for _, version := range versions {
			if version.SHA256 == sha256 {
				target = version
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("asset %s has no version with content hash %s", assetID, sha256)
		}
		asset, err := service.store.Get(ctx, assetID)
		if err != nil {
			return err
		}
		if asset.CurrentVersion.ID == target.ID {
			return nil
		}
		if _, err := service.store.MakeCurrent(ctx, assetID, target.ID); err != nil {
			return fmt.Errorf("make version %d of asset %s current: %w", target.Number, assetID, err)
		}
		return nil
	})
}

// createWorkspaceCollection is the watcher's collection factory: it names the
// workspace's collection after the workspace and keeps it unique in the
// library, because a collection of that name may already exist.
func (service *DesktopService) createWorkspaceCollection(ctx context.Context, name string) (string, error) {
	for attempt := 0; attempt < workspaceCollectionNameAttempts; attempt++ {
		candidate := workspaceCollectionName(name, attempt)
		var collection localstore.Collection
		err := service.readData(func() error {
			var err error
			collection, err = service.store.CreateCollection(ctx, candidate)
			return err
		})
		if err == nil {
			return collection.ID, nil
		}
		if !errors.Is(err, localstore.ErrConflict) {
			return "", err
		}
	}
	return "", fmt.Errorf("could not find an unused collection name for workspace %q", strings.TrimSpace(name))
}

// workspaceCollectionName derives the attempt-th candidate name for a
// workspace's collection: the workspace name first, then "Name (workspace)",
// "Name (workspace 2)" and so on, each within the catalog's 100 character
// limit.
func workspaceCollectionName(name string, attempt int) string {
	suffix := ""
	switch {
	case attempt == 1:
		suffix = " (workspace)"
	case attempt > 1:
		suffix = fmt.Sprintf(" (workspace %d)", attempt)
	}
	base := []rune(strings.TrimSpace(name))
	limit := workspaceCollectionNameLimit - utf8.RuneCountInString(suffix)
	if limit < 1 {
		limit = 1
	}
	if len(base) > limit {
		base = base[:limit]
	}
	base = []rune(strings.TrimSpace(string(base)))
	if len(base) == 0 {
		base = []rune("Workspace")
	}
	return string(base) + suffix
}

// notifyWorkspaceChange forwards a scan result to the window callback.
func (service *DesktopService) notifyWorkspaceChange(change workspace.Change) {
	service.workspaceMu.RLock()
	listener := service.workspaceListener
	service.workspaceMu.RUnlock()
	if listener != nil {
		listener(change)
	}
}

// readData runs fn while holding the service's read data lock, the lock a
// storage migration takes for writing.
func (service *DesktopService) readData(fn func() error) error {
	service.dataMutex.RLock()
	defer service.dataMutex.RUnlock()
	return fn()
}

// ListWorkspaces returns the workspaces of the library.
func (api *desktopAPI) ListWorkspaces(ctx context.Context) ([]workspace.Workspace, error) {
	manager, err := api.service.requireWorkspaceManager()
	if err != nil {
		return nil, err
	}
	return manager.List(), nil
}

// CreateWorkspace binds a directory to the library and starts indexing it.
func (api *desktopAPI) CreateWorkspace(ctx context.Context, name, path string) (workspace.Workspace, error) {
	manager, err := api.service.requireWorkspaceManager()
	if err != nil {
		return workspace.Workspace{}, err
	}
	return manager.Create(ctx, name, path)
}

// RemoveWorkspace stops watching a workspace. Its collection and assets stay
// in the library.
func (api *desktopAPI) RemoveWorkspace(ctx context.Context, id string) error {
	manager, err := api.service.requireWorkspaceManager()
	if err != nil {
		return err
	}
	return manager.Remove(ctx, id)
}

// SetWorkspacePaused pauses or resumes a workspace.
func (api *desktopAPI) SetWorkspacePaused(ctx context.Context, id string, paused bool) (workspace.Workspace, error) {
	manager, err := api.service.requireWorkspaceManager()
	if err != nil {
		return workspace.Workspace{}, err
	}
	return manager.SetPaused(id, paused)
}

// ScanWorkspace asks for an immediate rescan of a workspace.
func (api *desktopAPI) ScanWorkspace(ctx context.Context, id string) error {
	manager, err := api.service.requireWorkspaceManager()
	if err != nil {
		return err
	}
	return manager.Scan(id)
}

// OpenWorkspaceFolder opens the workspace's directory in the file manager.
func (api *desktopAPI) OpenWorkspaceFolder(ctx context.Context, id string) error {
	manager, err := api.service.requireWorkspaceManager()
	if err != nil {
		return err
	}
	bound, ok := manager.Get(id)
	if !ok {
		return fmt.Errorf("workspace %s: %w", id, workspace.ErrNotFound)
	}
	return openWorkspaceDirectory(bound.Path)
}
