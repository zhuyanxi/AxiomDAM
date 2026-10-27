package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/axiomdam/axiomdam/internal/blobstore"
	"github.com/axiomdam/axiomdam/internal/catalog"
	"github.com/axiomdam/axiomdam/internal/config"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type Server struct {
	configuration config.Config
	catalog       *catalog.Store
	blobs         *blobstore.Store
	logger        *slog.Logger
	assets        fs.FS
	router        *http.ServeMux
	uploads       chan struct{}
	images        chan struct{}
	sessions      sessionStore
	loginLimit    rateLimiter
	publicLimit   rateLimiter
}

func New(configuration config.Config, storage *catalog.Store, blobs *blobstore.Store, assets fs.FS, logger *slog.Logger) (*Server, error) {
	if err := os.MkdirAll(filepath.Join(configuration.DataDir, "tmp"), 0700); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	server := &Server{configuration: configuration, catalog: storage, blobs: blobs, assets: assets,
		logger: logger, router: http.NewServeMux(), uploads: make(chan struct{}, 2), images: make(chan struct{}, 1),
		sessions: newSessionStore(), loginLimit: newRateLimiter(10), publicLimit: newRateLimiter(240)}
	server.routes()
	return server, nil
}

func (server *Server) routes() {
	server.router.HandleFunc("GET /healthz", func(writer http.ResponseWriter, request *http.Request) {
		respond(writer, http.StatusOK, map[string]string{"status": "ok"})
	})
	server.router.HandleFunc("GET /readyz", func(writer http.ResponseWriter, request *http.Request) {
		ctx, cancel := context.WithTimeout(request.Context(), 3*time.Second)
		defer cancel()
		if err := server.catalog.Ping(ctx); err != nil {
			problem(writer, http.StatusServiceUnavailable, "not_ready", "Database is unavailable")
			return
		}
		respond(writer, http.StatusOK, map[string]string{"status": "ready"})
	})
	server.router.HandleFunc("POST /api/session", server.login)
	server.private("GET /api/session", server.sessionInfo)
	server.private("DELETE /api/session", server.logout)
	server.private("GET /api/library", server.library)
	server.private("GET /api/storage", server.storageInfo)
	server.private("GET /api/assets", server.listAssets)
	server.private("POST /api/assets", server.upload)
	server.private("GET /api/assets/{id}", server.getAsset)
	server.private("PATCH /api/assets/{id}", server.updateAsset)
	server.private("DELETE /api/assets/{id}", server.trashAsset)
	server.private("POST /api/assets/{id}/restore", server.restoreAsset)
	server.private("GET /api/assets/{id}/file", server.assetFile)
	server.private("GET /api/assets/{id}/thumbnail", server.assetThumbnail)
	server.private("GET /api/assets/{id}/versions", server.versions)
	server.private("POST /api/assets/{id}/versions", server.upload)
	server.private("PUT /api/assets/{id}/current-version", server.makeCurrent)
	server.private("GET /api/assets/{id}/versions/{version}/file", server.assetFile)
	server.private("PUT /api/assets/{id}/collections", server.setCollections)
	server.private("GET /api/assets/{id}/relations", server.relations)
	server.private("POST /api/assets/{id}/relations", server.createRelation)
	server.private("DELETE /api/assets/{id}/relations/{relation}", server.removeRelation)
	server.private("POST /api/collections", server.createCollection)
	server.private("DELETE /api/collections/{id}", server.deleteCollection)
	server.private("GET /api/assets/{id}/shares", server.shares)
	server.private("POST /api/assets/{id}/shares", server.createShare)
	server.private("DELETE /api/assets/{id}/shares/{share}", server.revokeShare)
	server.private("GET /api/export", server.export)
	server.router.HandleFunc("GET /api/public/shares/{token}", server.publicShare)
	server.router.HandleFunc("GET /api/public/shares/{token}/file", server.publicFile)
	server.router.HandleFunc("GET /api/public/shares/{token}/thumbnail", server.publicThumbnail)
	server.router.HandleFunc("GET /api/", func(writer http.ResponseWriter, request *http.Request) {
		problem(writer, http.StatusNotFound, "not_found", "Endpoint not found")
	})
	server.router.HandleFunc("GET /", server.frontend)
}

func (server *Server) private(pattern string, handler http.HandlerFunc) {
	server.router.HandleFunc(pattern, func(writer http.ResponseWriter, request *http.Request) {
		valid, bearer := server.authenticated(request)
		if !valid {
			problem(writer, http.StatusUnauthorized, "unauthorized", "Sign in to continue")
			return
		}
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			origin := request.Header.Get("Origin")
			if (origin != "" && origin != server.configuration.PublicURL) || (origin == "" && !bearer) {
				problem(writer, http.StatusForbidden, "origin_mismatch", "Request origin is not allowed")
				return
			}
		}
		for _, name := range []string{"id", "version", "share", "relation"} {
			if id := request.PathValue(name); id != "" && !uuidPattern.MatchString(id) {
				problem(writer, http.StatusBadRequest, "invalid_id", "Invalid resource identifier")
				return
			}
		}
		handler(writer, request)
	})
}

func (server *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Referrer-Policy", "no-referrer")
	writer.Header().Set("X-Frame-Options", "DENY")
	writer.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	writer.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	writer.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob:; media-src 'self' blob:; font-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; object-src 'none'; form-action 'self'")
	writer.Header().Set("Cache-Control", "no-store")
	if server.configuration.SecureCookies {
		writer.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			if recovered == http.ErrAbortHandler {
				panic(recovered)
			}
			server.logger.Error("request panic", "route", request.Pattern)
			problem(writer, http.StatusInternalServerError, "internal_error", "The request could not be completed")
		}
	}()
	server.router.ServeHTTP(writer, request)
}

func respond(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	if value != nil {
		_ = json.NewEncoder(writer).Encode(value)
	}
}

func problem(writer http.ResponseWriter, status int, code, message string) {
	respond(writer, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func decodeJSON(writer http.ResponseWriter, request *http.Request, destination any) bool {
	mediaType, _, _ := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		problem(writer, http.StatusUnsupportedMediaType, "json_required", "Content-Type must be application/json")
		return false
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 128<<10)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		problem(writer, http.StatusBadRequest, "invalid_json", "Invalid or oversized JSON request")
		return false
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		problem(writer, http.StatusBadRequest, "invalid_json", "Exactly one JSON object is required")
		return false
	}
	return true
}

func (server *Server) failure(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		problem(writer, http.StatusNotFound, "not_found", "Resource not found")
	case errors.Is(err, catalog.ErrConflict):
		problem(writer, http.StatusConflict, "conflict", "A resource with this name already exists or a referenced resource is unavailable")
	case errors.Is(err, catalog.ErrContentExists):
		problem(writer, http.StatusConflict, "content_exists", "This content already belongs to another asset")
	case errors.Is(err, catalog.ErrInvalidRelation):
		problem(writer, http.StatusBadRequest, "invalid_relation", err.Error())
	case errors.Is(err, catalog.ErrRelationCycle):
		problem(writer, http.StatusConflict, "relation_cycle", err.Error())
	case errors.Is(err, context.Canceled):
		problem(writer, http.StatusRequestTimeout, "cancelled", "Request cancelled")
	case errors.Is(err, context.DeadlineExceeded):
		problem(writer, http.StatusGatewayTimeout, "timeout", "Request timed out")
	default:
		server.logger.Error("request failed", "error", err)
		problem(writer, http.StatusInternalServerError, "internal_error", "The request could not be completed")
	}
}

func (server *Server) frontend(writer http.ResponseWriter, request *http.Request) {
	if server.assets == nil {
		problem(writer, http.StatusServiceUnavailable, "frontend_missing", "Build the frontend before starting AxiomDAM")
		return
	}
	path := strings.TrimPrefix(request.URL.Path, "/")
	if strings.HasPrefix(path, "assets/") || path == "favicon.svg" {
		if !fs.ValidPath(path) {
			http.NotFound(writer, request)
			return
		}
		if _, err := fs.Stat(server.assets, path); err != nil {
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.FileServer(http.FS(server.assets)).ServeHTTP(writer, request)
		return
	}
	if path != "" && !strings.HasPrefix(path, "s/") {
		http.NotFound(writer, request)
		return
	}
	index, err := fs.ReadFile(server.assets, "index.html")
	if err != nil {
		problem(writer, http.StatusServiceUnavailable, "frontend_missing", "Frontend bundle is unavailable")
		return
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache")
	_, _ = writer.Write(index)
}
