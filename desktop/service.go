package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/axiomdam/axiomdam/desktop/cloudsync"
	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/desktop/workspace"
	"github.com/axiomdam/axiomdam/internal/blobstore"
)

const desktopVersion = "0.2.0"

// desktopUUIDPattern validates the identifiers native_bridge.go receives from
// the native UI before they reach the catalog or the file system.
var desktopUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// DesktopService owns the local library: the SQLite catalog, the Perkeep blob
// store, the storage directory preference and the cloud sync manager. The
// native UI reaches it through the adapter in native_bridge.go; dataMutex
// keeps a running storage migration from moving the directory under a call.
type DesktopService struct {
	dataMutex      sync.RWMutex
	store          *localstore.Store
	blobs          *blobstore.Store
	dataDir        string
	defaultDataDir string
	storagePref    string
	storageEnv     bool
	maxUploadBytes int64
	minFreeBytes   uint64
	warningPercent int
	capacitySource func() (blobstore.Capacity, error)
	cloudSync      *cloudsync.Manager
	syncCancel     context.CancelFunc
	// migrationMutex serializes storage migrations, which stop and restart the
	// workspace watcher around the copy.
	migrationMutex sync.Mutex
	// workspaceMu guards the workspace watcher and the window callback it
	// reports through: the watcher goroutine notifies while the window and a
	// storage migration replace the manager.
	workspaceMu       sync.RWMutex
	workspaces        *workspace.Manager
	workspaceListener func(workspace.Change)
	// workspaceErr keeps why the watcher could not be started (for example a
	// corrupt workspace store), so the window's workspace calls can explain it.
	workspaceErr     error
	workspaceStopped bool
}

func NewDesktopService() (*DesktopService, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("locate the local AxiomDAM data directory: %w", err)
	}
	defaultDataDir, err := filepath.Abs(filepath.Join(configDir, "AxiomDAM"))
	if err != nil {
		return nil, err
	}
	storagePreference := filepath.Join(configDir, "AxiomDAMDesktop", "storage-location.json")
	dataDir, storageEnv, err := resolveStorageDirectory(os.Getenv("AXIOMDAM_DESKTOP_DATA_DIR"), storagePreference, defaultDataDir)
	if err != nil {
		return nil, err
	}
	store, blobs, err := openLocalStorage(dataDir)
	if err != nil {
		return nil, err
	}
	service := &DesktopService{
		store: store, blobs: blobs, dataDir: dataDir, defaultDataDir: defaultDataDir,
		storagePref: storagePreference, storageEnv: storageEnv,
		maxUploadBytes: 512 << 20, minFreeBytes: 1024 << 20, warningPercent: 85,
	}
	if err := service.startWorkspaces(dataDir); err != nil {
		// The catalog and the blob store are independent of the workspace
		// store: a corrupt or unreadable workspace file disables workspaces for
		// this run, with the error surfaced by the workspace calls, but must
		// never keep the library from opening.
		log.Printf("AxiomDAM: workspaces are unavailable until the workspace storage is fixed: %v", err)
	}
	service.startAutoSync()
	return service, nil
}

func (service *DesktopService) shutdown() error {
	// Stop the workspace watcher before taking the write lock: an in-flight
	// workspace import holds the read lock and the watcher's Close waits for
	// it, so closing the watcher after locking would deadlock. Marking the
	// watcher stopped first keeps a storage migration that finishes meanwhile
	// from starting a new one over the store being closed.
	service.workspaceMu.Lock()
	service.workspaceStopped = true
	service.workspaceMu.Unlock()
	workspaceErr := service.stopWorkspaces()
	service.dataMutex.Lock()
	defer service.dataMutex.Unlock()
	service.stopAutoSync()
	if service.store == nil {
		return workspaceErr
	}
	return errors.Join(workspaceErr, service.store.Close())
}

func (service *DesktopService) startAutoSync() {
	syncContext, cancel := context.WithCancel(context.Background())
	service.syncCancel = cancel
	service.cloudSync = cloudsync.NewDefaultManager(service.dataDir, service.store, service.blobs)
	service.cloudSync.StartAutoSync(syncContext)
}

func (service *DesktopService) stopAutoSync() {
	if service.syncCancel != nil {
		service.syncCancel()
		service.syncCancel = nil
	}
	if service.cloudSync != nil {
		service.cloudSync.Wait()
	}
}

func (service *DesktopService) capacity() (blobstore.Capacity, error) {
	var capacity blobstore.Capacity
	var err error
	if service.capacitySource != nil {
		capacity, err = service.capacitySource()
	} else {
		capacity, err = service.blobs.Capacity()
	}
	return capacity.Classify(service.minFreeBytes, uint64(service.maxUploadBytes), service.warningPercent), err
}
