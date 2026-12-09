package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/internal/blobstore"
)

type storageLocation struct {
	Directory          string `json:"directory"`
	DefaultDirectory   string `json:"default_directory"`
	EnvironmentManaged bool   `json:"environment_managed"`
	PreviousDirectory  string `json:"previous_directory,omitempty"`
}

type storagePreference struct {
	Directory string `json:"directory"`
}

func resolveStorageDirectory(environmentDirectory, preferencePath, defaultDirectory string) (string, bool, error) {
	directory := environmentDirectory
	managedByEnvironment := directory != ""
	if !managedByEnvironment {
		preference, err := readStoragePreference(preferencePath)
		if err != nil {
			return "", false, err
		}
		directory = preference
	}
	if directory == "" {
		directory = defaultDirectory
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return "", false, err
	}
	return filepath.Clean(absolute), managedByEnvironment, nil
}

func readStoragePreference(path string) (string, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var preference storagePreference
	if err := json.Unmarshal(content, &preference); err != nil {
		return "", fmt.Errorf("read local storage preference: %w", err)
	}
	if strings.TrimSpace(preference.Directory) == "" {
		return "", errors.New("local storage preference has an empty directory")
	}
	directory, err := filepath.Abs(preference.Directory)
	if err != nil {
		return "", err
	}
	return filepath.Clean(directory), nil
}

func writeStoragePreference(path, directory string) error {
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	if err := os.Chmod(parent, 0700); err != nil {
		return err
	}
	content, err := json.Marshal(storagePreference{Directory: directory})
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(parent, ".storage-location-")
	if err != nil {
		return err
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
		return fmt.Errorf("save local storage preference: %w", err)
	}
	return nil
}

func openLocalStorage(dataDirectory string) (*localstore.Store, *blobstore.Store, error) {
	if err := os.MkdirAll(dataDirectory, 0700); err != nil {
		return nil, nil, err
	}
	if err := os.Chmod(dataDirectory, 0700); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := localstore.Open(ctx, filepath.Join(dataDirectory, "catalog.sqlite"))
	if err != nil {
		return nil, nil, fmt.Errorf("open local catalog: %w", err)
	}
	blobs, err := blobstore.New(filepath.Join(dataDirectory, "blobs"))
	if err != nil {
		store.Close()
		return nil, nil, fmt.Errorf("open local Perkeep store: %w", err)
	}
	roots, err := store.BlobRoots(ctx)
	if err == nil {
		err = blobs.Bind(ctx, store.Identity(), roots, true)
	}
	if err != nil {
		store.Close()
		return nil, nil, fmt.Errorf("verify local catalog and Perkeep store: %w", err)
	}
	temporaryDirectory := filepath.Join(dataDirectory, "tmp")
	if err := os.MkdirAll(temporaryDirectory, 0700); err != nil {
		store.Close()
		return nil, nil, err
	}
	if err := os.Chmod(temporaryDirectory, 0700); err != nil {
		store.Close()
		return nil, nil, err
	}
	return store, blobs, nil
}

func canonicalStoragePath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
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
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return absolute, nil
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
}

func validateStorageDestination(sourceDirectory, destination string) (string, bool, error) {
	if strings.TrimSpace(destination) == "" {
		return "", false, errors.New("choose a destination directory")
	}
	source, err := canonicalStoragePath(sourceDirectory)
	if err != nil {
		return "", false, fmt.Errorf("resolve current storage directory: %w", err)
	}
	target, err := canonicalStoragePath(destination)
	if err != nil {
		return "", false, fmt.Errorf("resolve destination directory: %w", err)
	}
	if sameOrNestedPath(source, target) || sameOrNestedPath(target, source) {
		return "", false, errors.New("destination must be separate from the current storage directory")
	}
	info, err := os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		return target, false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !info.IsDir() {
		return "", false, errors.New("destination must be a directory")
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return "", false, err
	}
	if len(entries) != 0 {
		return "", false, errors.New("destination directory must be empty")
	}
	return target, true, nil
}

func sameOrNestedPath(parent, candidate string) bool {
	relative, err := filepath.Rel(parent, candidate)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator)))
}

func copyStorageDirectory(sourceDirectory, destinationDirectory string) error {
	return filepath.WalkDir(sourceDirectory, func(sourcePath string, entry os.DirEntry, walkError error) error {
		if walkError != nil {
			return walkError
		}
		if sourcePath == sourceDirectory {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("cannot migrate symbolic link %q", sourcePath)
		}
		relative, err := filepath.Rel(sourceDirectory, sourcePath)
		if err != nil {
			return err
		}
		targetPath := filepath.Join(destinationDirectory, relative)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.IsDir() {
			return os.Mkdir(targetPath, 0700)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("cannot migrate unsupported file %q", sourcePath)
		}
		input, err := os.Open(sourcePath)
		if err != nil {
			return err
		}
		output, err := os.OpenFile(targetPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			input.Close()
			return err
		}
		_, copyError := io.Copy(output, input)
		return errors.Join(copyError, output.Sync(), output.Close(), input.Close())
	})
}

func fileBrowserCommand(goos, directory string) (string, []string, error) {
	switch goos {
	case "darwin":
		return "open", []string{directory}, nil
	case "windows":
		return "explorer.exe", []string{directory}, nil
	case "linux":
		return "xdg-open", []string{directory}, nil
	default:
		return "", nil, fmt.Errorf("opening folders is not supported on %s", goos)
	}
}

func openStorageDirectory(directory string) error {
	return openDirectoryInFileBrowser(directory, "local storage path is not a directory")
}

// openWorkspaceDirectory opens a workspace root in the system's file manager.
func openWorkspaceDirectory(directory string) error {
	return openDirectoryInFileBrowser(directory, "workspace path is not a directory")
}

func openDirectoryInFileBrowser(directory, notDirectoryMessage string) error {
	info, err := os.Stat(directory)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New(notDirectoryMessage)
	}
	program, arguments, err := fileBrowserCommand(runtime.GOOS, directory)
	if err != nil {
		return err
	}
	command := exec.Command(program, arguments...)
	if err := command.Start(); err != nil {
		return fmt.Errorf("open directory in the system file browser: %w", err)
	}
	go func() { _ = command.Wait() }()
	return nil
}

func (service *DesktopService) storageLocation(previousDirectory string) storageLocation {
	return storageLocation{
		Directory:          service.dataDir,
		DefaultDirectory:   service.defaultDataDir,
		EnvironmentManaged: service.storageEnv,
		PreviousDirectory:  previousDirectory,
	}
}

// migrateStorageDirectory copies the library to destination and switches to
// it. The workspace watcher is quiesced before the copy: an in-flight
// workspace import holds the read data lock, and the watcher's Close waits for
// it, so stopping the watcher under the write lock would deadlock. The watcher
// is started again on whichever directory is active afterwards, the new one on
// success or the previous one when the migration failed and reopened it.
func (service *DesktopService) migrateStorageDirectory(destination string) (storageLocation, error) {
	service.migrationMutex.Lock()
	defer service.migrationMutex.Unlock()
	stopErr := service.stopWorkspaces()
	if stopErr != nil {
		// The watcher is stopped even when its final save failed; do not copy
		// the library with unpersisted watcher state, restart it instead.
		restartErr := service.startWorkspaces(service.dataDir)
		return storageLocation{}, errors.Join(fmt.Errorf("stop the workspace watcher: %w", stopErr), restartErr)
	}
	service.dataMutex.Lock()
	location, migrateErr := service.migrateStorageLocked(destination)
	activeDirectory := service.dataDir
	service.dataMutex.Unlock()
	if restartErr := service.startWorkspaces(activeDirectory); restartErr != nil {
		// The migration itself succeeded; a watcher that cannot reopen must not
		// turn a successful move into a reported failure.
		log.Printf("AxiomDAM: workspaces are unavailable after the storage migration: %v", restartErr)
	}
	return location, migrateErr
}

// migrateStorageLocked is migrateStorageDirectory's working part; the caller
// holds the data write lock and has stopped the workspace watcher.
func (service *DesktopService) migrateStorageLocked(destination string) (storageLocation, error) {
	if service.storageEnv {
		return storageLocation{}, errors.New("storage directory is controlled by AXIOMDAM_DESKTOP_DATA_DIR")
	}
	sourceDirectory, err := canonicalStoragePath(service.dataDir)
	if err != nil {
		return storageLocation{}, fmt.Errorf("resolve current storage directory: %w", err)
	}
	targetDirectory, err := canonicalStoragePath(destination)
	if err != nil {
		return storageLocation{}, fmt.Errorf("resolve destination directory: %w", err)
	}
	if sourceDirectory == targetDirectory {
		return service.storageLocation(""), nil
	}
	targetDirectory, targetExists, err := validateStorageDestination(sourceDirectory, targetDirectory)
	if err != nil {
		return storageLocation{}, err
	}
	if service.storagePref == "" {
		return storageLocation{}, errors.New("local storage preference path is unavailable")
	}
	preferenceDirectory, err := canonicalStoragePath(filepath.Dir(service.storagePref))
	if err != nil {
		return storageLocation{}, fmt.Errorf("resolve storage preference directory: %w", err)
	}
	if sameOrNestedPath(preferenceDirectory, targetDirectory) || sameOrNestedPath(targetDirectory, preferenceDirectory) {
		return storageLocation{}, errors.New("destination must be separate from the desktop settings directory")
	}
	parent := filepath.Dir(targetDirectory)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return storageLocation{}, fmt.Errorf("create destination parent directory: %w", err)
	}
	stagingDirectory, err := os.MkdirTemp(parent, ".axiomdam-migration-")
	if err != nil {
		return storageLocation{}, fmt.Errorf("create migration staging directory: %w", err)
	}
	defer os.RemoveAll(stagingDirectory)

	service.stopAutoSync()
	if err := service.store.Close(); err != nil {
		return storageLocation{}, service.resumeAfterMigrationFailure(sourceDirectory, fmt.Errorf("close current catalog: %w", err))
	}
	if err := copyStorageDirectory(sourceDirectory, stagingDirectory); err != nil {
		return storageLocation{}, service.resumeAfterMigrationFailure(sourceDirectory, fmt.Errorf("copy local library: %w", err))
	}
	if targetExists {
		entries, err := os.ReadDir(targetDirectory)
		if err != nil {
			return storageLocation{}, service.resumeAfterMigrationFailure(sourceDirectory, err)
		}
		if len(entries) != 0 {
			return storageLocation{}, service.resumeAfterMigrationFailure(sourceDirectory, errors.New("destination directory is no longer empty"))
		}
		if err := os.Remove(targetDirectory); err != nil {
			return storageLocation{}, service.resumeAfterMigrationFailure(sourceDirectory, fmt.Errorf("prepare destination directory: %w", err))
		}
	} else if _, err := os.Lstat(targetDirectory); err == nil {
		return storageLocation{}, service.resumeAfterMigrationFailure(sourceDirectory, errors.New("destination directory appeared during migration"))
	} else if !errors.Is(err, os.ErrNotExist) {
		return storageLocation{}, service.resumeAfterMigrationFailure(sourceDirectory, err)
	}
	if err := os.Rename(stagingDirectory, targetDirectory); err != nil {
		return storageLocation{}, service.resumeAfterMigrationFailure(sourceDirectory, fmt.Errorf("install migrated library: %w", err))
	}
	newStore, newBlobs, err := openLocalStorage(targetDirectory)
	if err != nil {
		_ = os.RemoveAll(targetDirectory)
		return storageLocation{}, service.resumeAfterMigrationFailure(sourceDirectory, fmt.Errorf("open migrated library: %w", err))
	}
	if err := writeStoragePreference(service.storagePref, targetDirectory); err != nil {
		newStore.Close()
		_ = os.RemoveAll(targetDirectory)
		return storageLocation{}, service.resumeAfterMigrationFailure(sourceDirectory, err)
	}
	previousDirectory := service.dataDir
	service.dataDir = targetDirectory
	service.store = newStore
	service.blobs = newBlobs
	service.startAutoSync()
	return service.storageLocation(previousDirectory), nil
}

func (service *DesktopService) resumeAfterMigrationFailure(directory string, cause error) error {
	store, blobs, err := openLocalStorage(directory)
	if err != nil {
		return errors.Join(cause, fmt.Errorf("reopen previous local library: %w", err))
	}
	service.dataDir = directory
	service.store = store
	service.blobs = blobs
	service.startAutoSync()
	return cause
}
