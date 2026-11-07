package main

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"strings"

	"github.com/axiomdam/axiomdam/desktop/localstore"
	"github.com/axiomdam/axiomdam/internal/media"
)

type desktopAssetHandler struct {
	service *DesktopService
	static  http.Handler
}

func newDesktopAssetHandler(service *DesktopService, static http.Handler) http.Handler {
	return &desktopAssetHandler{service: service, static: static}
}

func (handler *desktopAssetHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		handler.static.ServeHTTP(writer, request)
		return
	}
	handler.service.dataMutex.RLock()
	defer handler.service.dataMutex.RUnlock()
	if request.URL.Path == "/api/export" {
		writer.Header().Set("Content-Type", "application/x-ndjson")
		writer.Header().Set("Content-Disposition", `attachment; filename="axiomdam-metadata.ndjson"`)
		_ = handler.service.store.Export(request.Context(), writer)
		return
	}
	parts := strings.Split(strings.Trim(request.URL.Path, "/"), "/")
	if len(parts) == 2 && parts[0] == "s" && parts[1] != "" {
		indexRequest := request.Clone(request.Context())
		indexURL := *request.URL
		indexURL.Path = "/"
		indexRequest.URL = &indexURL
		handler.static.ServeHTTP(writer, indexRequest)
		return
	}
	if len(parts) == 4 && parts[0] == "api" && parts[1] == "assets" && (parts[3] == "file" || parts[3] == "thumbnail") {
		asset, err := handler.service.store.Get(request.Context(), parts[2])
		if err != nil {
			writeFileProblem(writer, http.StatusNotFound, "not_found", "Resource not found")
			return
		}
		version, err := handler.findVersion(request.Context(), asset, request.URL.Query().Get("version"))
		if err != nil {
			writeFileProblem(writer, http.StatusNotFound, "not_found", "Resource not found")
			return
		}
		handler.serveVersion(writer, request, version, parts[3] == "thumbnail")
		return
	}
	if len(parts) == 6 && parts[0] == "api" && parts[1] == "assets" && parts[3] == "versions" && parts[5] == "file" {
		versions, err := handler.service.store.Versions(request.Context(), parts[2])
		if err != nil {
			writeFileProblem(writer, http.StatusNotFound, "not_found", "Resource not found")
			return
		}
		for _, version := range versions {
			if version.ID == parts[4] {
				handler.serveVersion(writer, request, version, false)
				return
			}
		}
		writeFileProblem(writer, http.StatusNotFound, "not_found", "Resource not found")
		return
	}
	if len(parts) == 5 && parts[0] == "api" && parts[1] == "public" && parts[2] == "shares" &&
		(parts[4] == "file" || parts[4] == "thumbnail") {
		share, err := handler.service.store.ResolveShare(request.Context(), parts[3])
		if err != nil {
			writeFileProblem(writer, http.StatusNotFound, "not_found", "Share link is unavailable")
			return
		}
		handler.serveVersion(writer, request, share.Version, parts[4] == "thumbnail")
		return
	}
	handler.static.ServeHTTP(writer, request)
}

func (handler *desktopAssetHandler) findVersion(ctx context.Context, asset localstore.Asset, id string) (localstore.Version, error) {
	if id == "" || id == asset.CurrentVersion.ID {
		return asset.CurrentVersion, nil
	}
	versions, err := handler.service.store.Versions(ctx, asset.ID)
	if err != nil {
		return localstore.Version{}, err
	}
	for _, version := range versions {
		if version.ID == id {
			return version, nil
		}
	}
	return localstore.Version{}, localstore.ErrNotFound
}

func (handler *desktopAssetHandler) serveVersion(writer http.ResponseWriter, request *http.Request, version localstore.Version, thumbnail bool) {
	reference, contentType, filename := version.BlobRef, version.MIMEType, version.Filename
	if thumbnail {
		if version.ThumbnailRef == "" {
			writeFileProblem(writer, http.StatusNotFound, "not_found", "Thumbnail is unavailable")
			return
		}
		reference, contentType, filename = version.ThumbnailRef, "image/jpeg", "thumbnail.jpg"
	}
	reader, err := handler.service.blobs.Open(request.Context(), reference)
	if err != nil {
		writeFileProblem(writer, http.StatusNotFound, "not_found", "File is unavailable")
		return
	}
	defer reader.Close()
	disposition := "attachment"
	if media.InlineSafe(contentType) && request.URL.Query().Get("download") != "1" {
		disposition = "inline"
	}
	writer.Header().Set("Content-Type", contentType)
	writer.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": filename}))
	writer.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	writer.Header().Set("ETag", `"`+reference+`"`)
	http.ServeContent(writer, request, filename, version.CreatedAt, reader)
}

func writeFileProblem(writer http.ResponseWriter, status int, code, message string) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(map[string]any{"error": map[string]any{"code": code, "message": message}})
}
