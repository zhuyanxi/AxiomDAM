package httpapi

import (
	"mime"
	"net/http"
	"time"

	"github.com/axiomdam/axiomdam/internal/catalog"
	"github.com/axiomdam/axiomdam/internal/media"
)

func (server *Server) shares(writer http.ResponseWriter, request *http.Request) {
	if _, err := server.catalog.Get(request.Context(), request.PathValue("id")); err != nil {
		server.failure(writer, err)
		return
	}
	shares, err := server.catalog.Shares(request.Context(), request.PathValue("id"))
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, shares)
}

func (server *Server) createShare(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		ExpiresInHours int `json:"expires_in_hours"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	if body.ExpiresInHours < 1 || body.ExpiresInHours > 720 {
		problem(writer, http.StatusBadRequest, "invalid_expiry", "Share lifetime must be 1 to 720 hours")
		return
	}
	share, token, err := server.catalog.CreateShare(request.Context(), request.PathValue("id"), time.Duration(body.ExpiresInHours)*time.Hour)
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusCreated, map[string]any{"share": share, "url": server.configuration.PublicURL + "/s/" + token})
}

func (server *Server) revokeShare(writer http.ResponseWriter, request *http.Request) {
	if err := server.catalog.RevokeShare(request.Context(), request.PathValue("id"), request.PathValue("share")); err != nil {
		server.failure(writer, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (server *Server) resolvePublic(writer http.ResponseWriter, request *http.Request) (catalog.PublicShare, bool) {
	if !server.publicLimit.allow(server.clientIP(request)) {
		writer.Header().Set("Retry-After", "60")
		problem(writer, http.StatusTooManyRequests, "rate_limited", "Too many requests. Try again in a minute")
		return catalog.PublicShare{}, false
	}
	share, err := server.catalog.ResolveShare(request.Context(), request.PathValue("token"))
	if err != nil {
		server.failure(writer, err)
		return catalog.PublicShare{}, false
	}
	return share, true
}

func (server *Server) publicShare(writer http.ResponseWriter, request *http.Request) {
	if share, valid := server.resolvePublic(writer, request); valid {
		respond(writer, http.StatusOK, share)
	}
}

func (server *Server) publicFile(writer http.ResponseWriter, request *http.Request) {
	if share, valid := server.resolvePublic(writer, request); valid {
		server.serveVersion(writer, request, share.Version, false)
	}
}

func (server *Server) publicThumbnail(writer http.ResponseWriter, request *http.Request) {
	if share, valid := server.resolvePublic(writer, request); valid {
		server.serveVersion(writer, request, share.Version, true)
	}
}

func (server *Server) assetFile(writer http.ResponseWriter, request *http.Request) {
	version, err := server.requestedVersion(request)
	if err != nil {
		server.failure(writer, err)
		return
	}
	server.serveVersion(writer, request, version, false)
}

func (server *Server) assetThumbnail(writer http.ResponseWriter, request *http.Request) {
	version, err := server.requestedVersion(request)
	if err != nil {
		server.failure(writer, err)
		return
	}
	server.serveVersion(writer, request, version, true)
}

func (server *Server) serveVersion(writer http.ResponseWriter, request *http.Request, version catalog.Version, thumbnail bool) {
	reference, contentType, filename := version.BlobRef, version.MIMEType, version.Filename
	if thumbnail {
		if version.ThumbnailRef == "" {
			server.failure(writer, catalog.ErrNotFound)
			return
		}
		reference, contentType, filename = version.ThumbnailRef, "image/jpeg", "thumbnail.jpg"
	}
	reader, err := server.blobs.Open(request.Context(), reference)
	if err != nil {
		server.failure(writer, err)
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
