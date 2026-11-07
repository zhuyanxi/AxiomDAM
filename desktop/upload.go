package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/internal/media"
)

type pendingUpload struct {
	file         *os.File
	path         string
	filename     string
	collectionID string
	versionOf    string
	size         int64
	digest       hash.Hash
	mutex        sync.Mutex
}

func cleanInterruptedUploads(directory string) error {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "upload-") || !entry.Type().IsRegular() {
			continue
		}
		if err := os.Remove(filepath.Join(directory, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (service *DesktopService) UploadStart(filename, collectionID, versionOf string) (string, error) {
	service.dataMutex.RLock()
	defer service.dataMutex.RUnlock()
	filename, err := safeUploadFilename(filename)
	if err != nil {
		return "", err
	}
	if collectionID != "" && !desktopUUIDPattern.MatchString(collectionID) {
		return "", errors.New("invalid collection identifier")
	}
	if versionOf != "" && !desktopUUIDPattern.MatchString(versionOf) {
		return "", errors.New("invalid asset identifier")
	}
	capacity, err := service.capacity()
	if err != nil {
		return "", errors.New("storage capacity could not be checked")
	}
	if capacity.State == "critical" {
		return "", errors.New("storage reserve is low; free space before uploading")
	}
	file, err := os.CreateTemp(filepath.Join(service.dataDir, "tmp"), "upload-")
	if err != nil {
		return "", err
	}
	if err := file.Chmod(0600); err != nil {
		file.Close()
		os.Remove(file.Name())
		return "", err
	}
	id, err := localUploadID()
	if err != nil {
		file.Close()
		os.Remove(file.Name())
		return "", err
	}
	service.uploadsMutex.Lock()
	if len(service.uploads) >= 2 {
		service.uploadsMutex.Unlock()
		file.Close()
		os.Remove(file.Name())
		return "", errors.New("two uploads are already running")
	}
	service.uploads[id] = &pendingUpload{file: file, path: file.Name(), filename: filename,
		collectionID: collectionID, versionOf: versionOf, digest: sha256.New()}
	service.uploadsMutex.Unlock()
	return id, nil
}

func (service *DesktopService) UploadChunk(id, encoded string) (int64, error) {
	service.dataMutex.RLock()
	defer service.dataMutex.RUnlock()
	service.uploadsMutex.Lock()
	upload := service.uploads[id]
	service.uploadsMutex.Unlock()
	if upload == nil {
		return 0, errors.New("upload session is no longer available")
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return 0, errors.New("invalid upload chunk")
	}
	if len(decoded) > 1<<20 {
		return 0, errors.New("upload chunk exceeds 1 MiB")
	}
	upload.mutex.Lock()
	defer upload.mutex.Unlock()
	if upload.size+int64(len(decoded)) > service.maxUploadBytes {
		return upload.size, errors.New("file exceeds the configured upload limit")
	}
	if _, err := upload.file.Write(decoded); err != nil {
		return upload.size, err
	}
	_, _ = upload.digest.Write(decoded)
	upload.size += int64(len(decoded))
	return upload.size, nil
}

func (service *DesktopService) UploadFinish(id string) (BridgeResponse, error) {
	service.dataMutex.RLock()
	defer service.dataMutex.RUnlock()
	service.uploadsMutex.Lock()
	upload := service.uploads[id]
	service.uploadsMutex.Unlock()
	if upload == nil {
		return BridgeResponse{}, errors.New("upload session is no longer available")
	}
	defer service.forgetUpload(id, upload)
	upload.mutex.Lock()
	defer upload.mutex.Unlock()
	defer os.Remove(upload.path)
	if upload.size == 0 {
		upload.file.Close()
		return bridgeProblem(400, "empty_file", "Empty files cannot be imported"), nil
	}
	if err := upload.file.Sync(); err != nil {
		upload.file.Close()
		return BridgeResponse{}, err
	}
	if err := upload.file.Close(); err != nil {
		return BridgeResponse{}, err
	}
	ctx := context.Background()
	info, thumbnail, err := media.Prepare(ctx, upload.path, upload.filename)
	if err != nil {
		return BridgeResponse{}, fmt.Errorf("prepare media: %w", err)
	}
	file, err := os.Open(upload.path)
	if err != nil {
		return BridgeResponse{}, err
	}
	original, putErr := service.blobs.Put(ctx, file)
	closeErr := file.Close()
	if err := errors.Join(putErr, closeErr); err != nil {
		return BridgeResponse{}, err
	}
	if hex.EncodeToString(upload.digest.Sum(nil)) != original.Hash {
		return bridgeProblem(400, "source_changed", "Uploaded content checksum changed during import"), nil
	}
	thumbnailRef := ""
	if len(thumbnail) > 0 {
		stored, err := service.blobs.Put(ctx, bytes.NewReader(thumbnail))
		if err != nil {
			return BridgeResponse{}, err
		}
		thumbnailRef = stored.Ref
	}
	asset, duplicate, err := service.store.Ingest(ctx, localstore.IngestInput{
		BlobRef: original.Ref, SHA256: original.Hash, Size: original.Size, Filename: upload.filename,
		MIMEType: info.MIMEType, Kind: info.Kind, Width: info.Width, Height: info.Height,
		ThumbnailRef: thumbnailRef, VersionOf: upload.versionOf, CollectionID: upload.collectionID,
	})
	if err != nil {
		return bridgeError(err), nil
	}
	return bridgeResponse(200, map[string]any{"asset": asset, "duplicate": duplicate}), nil
}

func (service *DesktopService) forgetUpload(id string, expected *pendingUpload) {
	service.uploadsMutex.Lock()
	if service.uploads[id] == expected {
		delete(service.uploads, id)
	}
	service.uploadsMutex.Unlock()
}

func (service *DesktopService) UploadAbort(id string) {
	service.dataMutex.RLock()
	defer service.dataMutex.RUnlock()
	service.uploadsMutex.Lock()
	upload := service.uploads[id]
	delete(service.uploads, id)
	service.uploadsMutex.Unlock()
	if upload == nil {
		return
	}
	upload.mutex.Lock()
	_ = upload.file.Close()
	_ = os.Remove(upload.path)
	upload.mutex.Unlock()
}

func safeUploadFilename(filename string) (string, error) {
	filename = filepath.Base(strings.ReplaceAll(filename, `\`, "/"))
	filename = strings.TrimSpace(filename)
	if filename == "." || filename == "" || filename == "/" || !utf8.ValidString(filename) || utf8.RuneCountInString(filename) > 240 {
		return "", errors.New("filename must contain 1 to 240 characters")
	}
	for _, character := range filename {
		if unicode.IsControl(character) {
			return "", errors.New("filename cannot contain control characters")
		}
	}
	return filename, nil
}

func localUploadID() (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(random[:]), nil
}
