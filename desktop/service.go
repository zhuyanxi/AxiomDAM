package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/axiomdam/axiomdam/desktop/cloudsync"
	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/internal/blobstore"
)

const desktopVersion = "0.1.0"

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
	cloudSync      *cloudsync.Manager
	syncCancel     context.CancelFunc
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
	service.startAutoSync()
	return service, nil
}

func (service *DesktopService) shutdown() error {
	service.dataMutex.Lock()
	defer service.dataMutex.Unlock()
	service.stopAutoSync()
	if service.store == nil {
		return nil
	}
	return service.store.Close()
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
	capacity, err := service.blobs.Capacity()
	return capacity.Classify(service.minFreeBytes, uint64(service.maxUploadBytes), service.warningPercent), err
}
