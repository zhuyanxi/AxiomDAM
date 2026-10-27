package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/axiomdam/axiomdam/internal/blobstore"
	"github.com/axiomdam/axiomdam/internal/catalog"
)

func (server *Server) library(writer http.ResponseWriter, request *http.Request) {
	library, err := server.catalog.Library(request.Context())
	if err != nil {
		server.failure(writer, err)
		return
	}
	capacity, err := server.capacity()
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, struct {
		catalog.Library
		Storage blobstore.Capacity `json:"storage"`
	}{Library: library, Storage: capacity})
}

func (server *Server) listAssets(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	filter := catalog.Filter{Query: query.Get("q"), Tag: query.Get("tag"), Kind: query.Get("kind"),
		Fields: map[string]string{}, Collection: query.Get("collection"), Favorite: query.Get("favorite") == "true", Trash: query.Get("trash") == "true",
		Shared: query.Get("shared") == "true", Sort: query.Get("sort"), Limit: 60}
	if len(filter.Query) > 512 || utf8.RuneCountInString(filter.Tag) > 64 ||
		(filter.Collection != "" && !uuidPattern.MatchString(filter.Collection)) {
		problem(writer, http.StatusBadRequest, "invalid_filter", "Search filter is invalid or too long")
		return
	}
	for name, values := range query {
		if !strings.HasPrefix(name, "field.") {
			continue
		}
		key := strings.TrimPrefix(name, "field.")
		if strings.TrimSpace(key) == "" || utf8.RuneCountInString(key) > 64 || len(values) != 1 || utf8.RuneCountInString(values[0]) > 1000 || len(filter.Fields) >= 10 {
			problem(writer, http.StatusBadRequest, "invalid_field_filter", "Use up to 10 field.<key>=<value> filters; field keys are limited to 64 and values to 1000 characters")
			return
		}
		filter.Fields[key] = values[0]
	}
	for name, destination := range map[string]*int{"limit": &filter.Limit, "offset": &filter.Offset} {
		if value := query.Get(name); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 0 || parsed > 1000000 || (name == "limit" && (parsed < 1 || parsed > 100)) {
				problem(writer, http.StatusBadRequest, "invalid_pagination", "Limit must be 1 to 100 and offset 0 to 1000000")
				return
			}
			*destination = parsed
		}
	}
	for name, destination := range map[string]**time.Time{"after": &filter.After, "before": &filter.Before} {
		if value := query.Get(name); value != "" {
			parsed, err := time.Parse(time.RFC3339, value)
			if err != nil {
				problem(writer, http.StatusBadRequest, "invalid_date", "Date filters must be RFC3339 timestamps")
				return
			}
			*destination = &parsed
		}
	}
	page, err := server.catalog.List(request.Context(), filter)
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, page)
}

func (server *Server) getAsset(writer http.ResponseWriter, request *http.Request) {
	asset, err := server.catalog.Get(request.Context(), request.PathValue("id"))
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, asset)
}

func (server *Server) updateAsset(writer http.ResponseWriter, request *http.Request) {
	var metadata catalog.Metadata
	if !decodeJSON(writer, request, &metadata) {
		return
	}
	if err := metadata.Validate(); err != nil {
		problem(writer, http.StatusBadRequest, "invalid_metadata", err.Error())
		return
	}
	asset, err := server.catalog.Update(request.Context(), request.PathValue("id"), metadata)
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, asset)
}

func (server *Server) trashAsset(writer http.ResponseWriter, request *http.Request) {
	if err := server.catalog.Trash(request.Context(), request.PathValue("id")); err != nil {
		server.failure(writer, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (server *Server) restoreAsset(writer http.ResponseWriter, request *http.Request) {
	asset, err := server.catalog.Restore(request.Context(), request.PathValue("id"))
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, asset)
}

func (server *Server) versions(writer http.ResponseWriter, request *http.Request) {
	if _, err := server.catalog.Get(request.Context(), request.PathValue("id")); err != nil {
		server.failure(writer, err)
		return
	}
	versions, err := server.catalog.Versions(request.Context(), request.PathValue("id"))
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, versions)
}

func (server *Server) makeCurrent(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		VersionID string `json:"version_id"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	if !uuidPattern.MatchString(body.VersionID) {
		problem(writer, http.StatusBadRequest, "invalid_id", "Invalid version identifier")
		return
	}
	asset, err := server.catalog.MakeCurrent(request.Context(), request.PathValue("id"), body.VersionID)
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, asset)
}

func (server *Server) createCollection(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if length := utf8.RuneCountInString(body.Name); length < 1 || length > 100 {
		problem(writer, http.StatusBadRequest, "invalid_name", "Collection name must contain 1 to 100 characters")
		return
	}
	collection, err := server.catalog.CreateCollection(request.Context(), body.Name)
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusCreated, collection)
}

func (server *Server) deleteCollection(writer http.ResponseWriter, request *http.Request) {
	if err := server.catalog.DeleteCollection(request.Context(), request.PathValue("id")); err != nil {
		server.failure(writer, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (server *Server) setCollections(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		CollectionIDs []string `json:"collection_ids"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	if len(body.CollectionIDs) > 30 {
		problem(writer, http.StatusBadRequest, "invalid_collections", "At most 30 collections are allowed")
		return
	}
	for _, id := range body.CollectionIDs {
		if !uuidPattern.MatchString(id) {
			problem(writer, http.StatusBadRequest, "invalid_id", "Invalid collection identifier")
			return
		}
	}
	asset, err := server.catalog.SetCollections(request.Context(), request.PathValue("id"), body.CollectionIDs)
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, asset)
}

func (server *Server) requestedVersion(request *http.Request) (catalog.Version, error) {
	asset, err := server.catalog.Get(request.Context(), request.PathValue("id"))
	if err != nil {
		return catalog.Version{}, err
	}
	versionID := request.PathValue("version")
	if versionID == "" {
		versionID = request.URL.Query().Get("version")
	}
	if versionID == "" || versionID == asset.CurrentVersion.ID {
		return asset.CurrentVersion, nil
	}
	if !uuidPattern.MatchString(versionID) {
		return catalog.Version{}, catalog.ErrNotFound
	}
	versions, err := server.catalog.Versions(request.Context(), asset.ID)
	if err != nil {
		return catalog.Version{}, err
	}
	for _, version := range versions {
		if version.ID == versionID {
			return version, nil
		}
	}
	return catalog.Version{}, catalog.ErrNotFound
}

func (server *Server) export(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/x-ndjson")
	writer.Header().Set("Content-Disposition", `attachment; filename="axiomdam-metadata.ndjson"`)
	if err := server.catalog.Export(request.Context(), writer); err != nil {
		if !errors.Is(err, request.Context().Err()) {
			server.logger.Error("metadata export interrupted", "error", err)
		}
		panic(http.ErrAbortHandler)
	}
}
