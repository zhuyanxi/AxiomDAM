package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/axiomdam/axiomdam/desktop/cloudsync"
	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/internal/blobstore"
)

const desktopVersion = "0.1.0"

var desktopUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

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
	uploads        map[string]*pendingUpload
	uploadsMutex   sync.Mutex
}

type BridgeResponse struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

type desktopLibrary struct {
	localstore.Library
	Storage blobstore.Capacity `json:"storage"`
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
		uploads: make(map[string]*pendingUpload),
	}
	service.startAutoSync()
	return service, nil
}

func (service *DesktopService) shutdown() error {
	service.dataMutex.Lock()
	defer service.dataMutex.Unlock()
	service.stopAutoSync()
	service.uploadsMutex.Lock()
	uploads := make([]*pendingUpload, 0, len(service.uploads))
	for id, upload := range service.uploads {
		uploads = append(uploads, upload)
		delete(service.uploads, id)
	}
	service.uploadsMutex.Unlock()
	for _, upload := range uploads {
		upload.mutex.Lock()
		_ = upload.file.Close()
		_ = os.Remove(upload.path)
		upload.mutex.Unlock()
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

func (service *DesktopService) Request(method, requestPath, body string) BridgeResponse {
	parsed, err := url.ParseRequestURI(requestPath)
	if err != nil {
		return bridgeProblem(400, "invalid_path", "Request path is invalid")
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	query := parsed.Query()
	if method == "POST" && len(parts) == 3 && parts[0] == "api" && parts[1] == "storage" && parts[2] == "migrate" {
		var request struct {
			Directory string `json:"directory"`
		}
		if err := decodeBridgeBody(body, &request); err != nil {
			return bridgeProblem(400, "invalid_json", "Invalid storage migration request")
		}
		location, err := service.migrateStorageDirectory(request.Directory)
		if err != nil {
			return bridgeProblem(400, "storage_migration_failed", err.Error())
		}
		return bridgeResponse(200, location)
	}
	service.dataMutex.RLock()
	defer service.dataMutex.RUnlock()
	ctx := context.Background()
	if len(parts) == 2 && parts[0] == "api" && parts[1] == "session" {
		switch method {
		case "GET", "POST":
			return bridgeResponse(200, map[string]any{"authenticated": true, "max_upload_bytes": service.maxUploadBytes,
				"version": desktopVersion, "library_id": service.store.Identity()})
		case "DELETE":
			return BridgeResponse{Status: 204}
		}
	}
	if len(parts) == 3 && parts[0] == "api" && parts[1] == "storage" {
		switch parts[2] {
		case "location":
			if method == "GET" {
				return bridgeResponse(200, service.storageLocation(""))
			}
		case "open":
			if method == "POST" {
				if err := openStorageDirectory(service.dataDir); err != nil {
					return bridgeProblem(500, "storage_open_failed", err.Error())
				}
				return bridgeResponse(200, service.storageLocation(""))
			}
		}
	}
	if len(parts) == 2 && parts[0] == "api" {
		switch parts[1] {
		case "library":
			if method != "GET" {
				break
			}
			library, err := service.store.Library(ctx)
			if err != nil {
				return bridgeError(err)
			}
			capacity, err := service.capacity()
			if err != nil {
				return bridgeError(err)
			}
			return bridgeResponse(200, desktopLibrary{Library: library, Storage: capacity})
		case "storage":
			if method != "GET" {
				break
			}
			capacity, err := service.capacity()
			if err != nil {
				return bridgeError(err)
			}
			return bridgeResponse(200, capacity)
		case "assets":
			if method == "GET" {
				filter, err := parseAssetFilter(query)
				if err != nil {
					return bridgeProblem(400, "invalid_filter", err.Error())
				}
				page, err := service.store.List(ctx, filter)
				if err != nil {
					return bridgeError(err)
				}
				return bridgeResponse(200, page)
			}
		}
	}
	if len(parts) == 3 && parts[0] == "api" && parts[1] == "cloud-sync" {
		switch parts[2] {
		case "settings":
			if method == "GET" {
				settings, err := service.cloudSync.Settings()
				if err != nil {
					return bridgeError(err)
				}
				return bridgeResponse(200, settings)
			}
			if method == "PUT" {
				var settings cloudsync.Settings
				if err := decodeBridgeBody(body, &settings); err != nil {
					return bridgeProblem(400, "invalid_json", "Invalid cloud sync settings")
				}
				if err := service.cloudSync.SaveSettings(settings); err != nil {
					return bridgeProblem(400, "invalid_settings", err.Error())
				}
				return bridgeResponse(200, settings)
			}
		case "status":
			if method == "GET" {
				status := service.cloudSync.Status()
				settings, err := service.cloudSync.Settings()
				status.Enabled = err == nil && settings.Enabled
				if err != nil {
					status.LastError = err.Error()
				}
				return bridgeResponse(200, status)
			}
		case "test":
			if method == "POST" {
				if err := service.cloudSync.TestConnection(ctx); err != nil {
					return bridgeProblem(502, "cloud_unavailable", err.Error())
				}
				return bridgeResponse(200, map[string]bool{"ok": true})
			}
		case "run":
			if method == "POST" {
				var request struct {
					Mode           string `json:"mode"`
					ConfirmReplace bool   `json:"confirm_replace"`
				}
				if err := decodeBridgeBody(body, &request); err != nil {
					return bridgeProblem(400, "invalid_json", "Invalid sync request")
				}
				status, err := service.cloudSync.Sync(ctx, request.Mode, request.ConfirmReplace)
				if err != nil {
					if status.Conflict {
						return bridgeResponse(409, map[string]any{"error": map[string]string{"code": "sync_conflict", "message": status.Message}, "status": status})
					}
					return bridgeResponse(500, map[string]any{"error": map[string]string{"code": "sync_failed", "message": status.Message}, "status": status})
				}
				return bridgeResponse(200, status)
			}
		}
	}
	if len(parts) == 4 && parts[0] == "api" && parts[1] == "public" && parts[2] == "shares" && method == "GET" {
		share, err := service.store.ResolveShare(ctx, parts[3])
		if err != nil {
			return bridgeError(err)
		}
		return bridgeResponse(200, share)
	}
	if len(parts) == 2 && parts[0] == "api" && parts[1] == "collections" && method == "POST" {
		var request struct {
			Name string `json:"name"`
		}
		if err := decodeBridgeBody(body, &request); err != nil {
			return bridgeProblem(400, "invalid_json", "Invalid collection request")
		}
		collection, err := service.store.CreateCollection(ctx, request.Name)
		if err != nil {
			return bridgeError(err)
		}
		return bridgeResponse(201, collection)
	}
	if len(parts) == 3 && parts[0] == "api" && parts[1] == "collections" && method == "DELETE" {
		if !desktopUUIDPattern.MatchString(parts[2]) {
			return bridgeProblem(400, "invalid_id", "Invalid collection identifier")
		}
		if err := service.store.DeleteCollection(ctx, parts[2]); err != nil {
			return bridgeError(err)
		}
		return BridgeResponse{Status: 204}
	}
	if len(parts) < 3 || parts[0] != "api" || parts[1] != "assets" {
		return bridgeProblem(404, "not_found", "Endpoint not found")
	}
	assetID := parts[2]
	if !desktopUUIDPattern.MatchString(assetID) {
		return bridgeProblem(400, "invalid_id", "Invalid resource identifier")
	}
	if len(parts) == 3 {
		switch method {
		case "GET":
			asset, err := service.store.Get(ctx, assetID)
			if err != nil {
				return bridgeError(err)
			}
			return bridgeResponse(200, asset)
		case "PATCH":
			var metadata localstore.Metadata
			if err := decodeBridgeBody(body, &metadata); err != nil {
				return bridgeProblem(400, "invalid_json", "Invalid metadata")
			}
			asset, err := service.store.Update(ctx, assetID, metadata)
			if err != nil {
				return bridgeError(err)
			}
			return bridgeResponse(200, asset)
		case "DELETE":
			if err := service.store.Trash(ctx, assetID); err != nil {
				return bridgeError(err)
			}
			return BridgeResponse{Status: 204}
		}
	}
	if len(parts) == 4 {
		switch parts[3] {
		case "restore":
			if method != "POST" {
				break
			}
			asset, err := service.store.Restore(ctx, assetID)
			if err != nil {
				return bridgeError(err)
			}
			return bridgeResponse(200, asset)
		case "versions":
			if method != "GET" {
				break
			}
			versions, err := service.store.Versions(ctx, assetID)
			if err != nil {
				return bridgeError(err)
			}
			return bridgeResponse(200, versions)
		case "current-version":
			if method != "PUT" {
				break
			}
			var request struct {
				VersionID string `json:"version_id"`
			}
			if err := decodeBridgeBody(body, &request); err != nil || !desktopUUIDPattern.MatchString(request.VersionID) {
				return bridgeProblem(400, "invalid_id", "Invalid version identifier")
			}
			asset, err := service.store.MakeCurrent(ctx, assetID, request.VersionID)
			if err != nil {
				return bridgeError(err)
			}
			return bridgeResponse(200, asset)
		case "collections":
			if method != "PUT" {
				break
			}
			var request struct {
				CollectionIDs []string `json:"collection_ids"`
			}
			if err := decodeBridgeBody(body, &request); err != nil || len(request.CollectionIDs) > 30 {
				return bridgeProblem(400, "invalid_collections", "Invalid collection list")
			}
			asset, err := service.store.SetCollections(ctx, assetID, request.CollectionIDs)
			if err != nil {
				return bridgeError(err)
			}
			return bridgeResponse(200, asset)
		case "relations":
			if method == "GET" {
				relations, err := service.store.Relations(ctx, assetID)
				if err != nil {
					return bridgeError(err)
				}
				return bridgeResponse(200, relations)
			}
			if method == "POST" {
				var request struct {
					TargetID string `json:"target_id"`
					Kind     string `json:"kind"`
				}
				if err := decodeBridgeBody(body, &request); err != nil || !desktopUUIDPattern.MatchString(request.TargetID) {
					return bridgeProblem(400, "invalid_relation", "Invalid relationship request")
				}
				relation, err := service.store.CreateRelation(ctx, assetID, request.TargetID, request.Kind)
				if err != nil {
					return bridgeError(err)
				}
				return bridgeResponse(201, relation)
			}
		case "shares":
			if method == "GET" {
				shares, err := service.store.Shares(ctx, assetID)
				if err != nil {
					return bridgeError(err)
				}
				return bridgeResponse(200, shares)
			}
			if method == "POST" {
				var request struct {
					ExpiresInHours int `json:"expires_in_hours"`
				}
				if err := decodeBridgeBody(body, &request); err != nil || request.ExpiresInHours < 1 || request.ExpiresInHours > 720 {
					return bridgeProblem(400, "invalid_expiry", "Share lifetime must be 1 to 720 hours")
				}
				share, token, err := service.store.CreateShare(ctx, assetID, time.Duration(request.ExpiresInHours)*time.Hour)
				if err != nil {
					return bridgeError(err)
				}
				return bridgeResponse(201, map[string]any{"share": share, "url": "/s/" + token})
			}
		}
	}
	if len(parts) == 5 && parts[3] == "relations" && method == "DELETE" {
		if !desktopUUIDPattern.MatchString(parts[4]) {
			return bridgeProblem(400, "invalid_id", "Invalid relationship identifier")
		}
		if err := service.store.RemoveRelation(ctx, assetID, parts[4]); err != nil {
			return bridgeError(err)
		}
		return BridgeResponse{Status: 204}
	}
	if len(parts) == 5 && parts[3] == "shares" && method == "DELETE" {
		if !desktopUUIDPattern.MatchString(parts[4]) {
			return bridgeProblem(400, "invalid_id", "Invalid share identifier")
		}
		if err := service.store.RevokeShare(ctx, assetID, parts[4]); err != nil {
			return bridgeError(err)
		}
		return BridgeResponse{Status: 204}
	}
	return bridgeProblem(404, "not_found", "Endpoint not found")
}

func (service *DesktopService) capacity() (blobstore.Capacity, error) {
	capacity, err := service.blobs.Capacity()
	return capacity.Classify(service.minFreeBytes, uint64(service.maxUploadBytes), service.warningPercent), err
}

func parseAssetFilter(query url.Values) (localstore.Filter, error) {
	filter := localstore.Filter{Query: query.Get("q"), Tag: query.Get("tag"), Kind: query.Get("kind"),
		Fields: map[string]string{}, Collection: query.Get("collection"), Favorite: query.Get("favorite") == "true",
		Trash: query.Get("trash") == "true", Shared: query.Get("shared") == "true", Sort: query.Get("sort"), Limit: 60}
	if len(filter.Query) > 512 || utf8.RuneCountInString(filter.Tag) > 64 ||
		(filter.Collection != "" && !desktopUUIDPattern.MatchString(filter.Collection)) {
		return filter, errors.New("Search filter is invalid or too long")
	}
	for name, values := range query {
		if !strings.HasPrefix(name, "field.") {
			continue
		}
		key := strings.TrimPrefix(name, "field.")
		if strings.TrimSpace(key) == "" || utf8.RuneCountInString(key) > 64 || len(values) != 1 ||
			utf8.RuneCountInString(values[0]) > 1000 || len(filter.Fields) >= 10 {
			return filter, errors.New("Use up to 10 valid custom field filters")
		}
		filter.Fields[key] = values[0]
	}
	for name, destination := range map[string]*int{"limit": &filter.Limit, "offset": &filter.Offset} {
		if value := query.Get(name); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 0 || parsed > 1000000 || (name == "limit" && (parsed < 1 || parsed > 100)) {
				return filter, errors.New("Limit must be 1 to 100 and offset 0 to 1000000")
			}
			*destination = parsed
		}
	}
	for name, destination := range map[string]**time.Time{"after": &filter.After, "before": &filter.Before} {
		if value := query.Get(name); value != "" {
			parsed, err := time.Parse(time.RFC3339, value)
			if err != nil {
				return filter, errors.New("Date filters must be RFC3339 timestamps")
			}
			*destination = &parsed
		}
	}
	return filter, nil
}

func decodeBridgeBody(body string, destination any) error {
	decoder := json.NewDecoder(strings.NewReader(body))
	decoder.DisallowUnknownFields()
	return decoder.Decode(destination)
}

func bridgeResponse(status int, value any) BridgeResponse {
	body, err := json.Marshal(value)
	if err != nil {
		return bridgeProblem(500, "internal_error", "The request could not be completed")
	}
	return BridgeResponse{Status: status, Body: string(body)}
}

func bridgeProblem(status int, code, message string) BridgeResponse {
	return bridgeResponse(status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func bridgeError(err error) BridgeResponse {
	switch {
	case errors.Is(err, localstore.ErrNotFound):
		return bridgeProblem(404, "not_found", "Resource not found")
	case errors.Is(err, localstore.ErrConflict):
		return bridgeProblem(409, "conflict", "A resource with this name already exists or a referenced resource is unavailable")
	case errors.Is(err, localstore.ErrContentExists):
		return bridgeProblem(409, "content_exists", "This content already belongs to another asset")
	case errors.Is(err, localstore.ErrInvalidRelation):
		return bridgeProblem(400, "invalid_relation", err.Error())
	case errors.Is(err, localstore.ErrRelationCycle):
		return bridgeProblem(409, "relation_cycle", err.Error())
	default:
		return bridgeProblem(500, "internal_error", "The request could not be completed")
	}
}
