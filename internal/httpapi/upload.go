package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/axiomdam/axiomdam/internal/catalog"
	"github.com/axiomdam/axiomdam/internal/media"
)

func (server *Server) upload(writer http.ResponseWriter, request *http.Request) {
	select {
	case server.uploads <- struct{}{}:
		defer func() { <-server.uploads }()
	default:
		writer.Header().Set("Retry-After", "5")
		problem(writer, http.StatusTooManyRequests, "upload_busy", "Two uploads are already running. Try again shortly")
		return
	}
	capacity, err := server.capacity()
	if err != nil {
		problem(writer, http.StatusServiceUnavailable, "storage_unavailable", "Storage capacity could not be checked")
		return
	}
	if capacity.State == "critical" {
		problem(writer, http.StatusInsufficientStorage, "storage_full", "Storage reserve is low; free space or run verified offline cleanup before uploading")
		return
	}
	collectionID := request.URL.Query().Get("collection_id")
	if collectionID != "" && !uuidPattern.MatchString(collectionID) {
		problem(writer, http.StatusBadRequest, "invalid_id", "Invalid collection identifier")
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, server.configuration.MaxUploadBytes+(1<<20))
	reader, err := request.MultipartReader()
	if err != nil {
		problem(writer, http.StatusBadRequest, "multipart_required", "Send one file in the multipart file field")
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" {
		problem(writer, http.StatusBadRequest, "file_required", "Send one file in the multipart file field")
		return
	}
	defer part.Close()
	filename, err := safeFilename(part.FileName())
	if err != nil {
		problem(writer, http.StatusBadRequest, "invalid_filename", err.Error())
		return
	}
	file, err := os.CreateTemp(filepath.Join(server.configuration.DataDir, "tmp"), "upload-*")
	if err != nil {
		server.failure(writer, err)
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	size, err := io.Copy(file, io.LimitReader(part, server.configuration.MaxUploadBytes+1))
	var tooLarge *http.MaxBytesError
	if size > server.configuration.MaxUploadBytes || errors.As(err, &tooLarge) {
		problem(writer, http.StatusRequestEntityTooLarge, "file_too_large", "File exceeds the configured upload limit")
		return
	}
	if err != nil {
		problem(writer, http.StatusBadRequest, "incomplete_upload", "Upload was interrupted")
		return
	}
	if size == 0 {
		problem(writer, http.StatusBadRequest, "empty_file", "Empty files cannot be imported")
		return
	}
	if next, err := reader.NextPart(); !errors.Is(err, io.EOF) {
		if next != nil {
			next.Close()
		}
		problem(writer, http.StatusBadRequest, "one_file_required", "Send exactly one file per upload request")
		return
	}
	select {
	case server.images <- struct{}{}:
	case <-request.Context().Done():
		server.failure(writer, request.Context().Err())
		return
	}
	info, thumbnail, err := media.Prepare(request.Context(), file.Name(), filename)
	<-server.images
	if err != nil {
		server.failure(writer, err)
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		server.failure(writer, err)
		return
	}
	original, err := server.blobs.Put(request.Context(), file)
	if err != nil {
		server.failure(writer, err)
		return
	}
	if expected := request.Header.Get("X-Content-SHA256"); expected != "" {
		decoded, err := hex.DecodeString(expected)
		if err != nil || len(decoded) != sha256.Size || !strings.EqualFold(expected, original.Hash) {
			problem(writer, http.StatusBadRequest, "source_changed", "Uploaded content did not match the scanned source checksum")
			return
		}
	}
	thumbnailRef := ""
	if len(thumbnail) > 0 {
		stored, err := server.blobs.Put(request.Context(), bytes.NewReader(thumbnail))
		if err != nil {
			server.failure(writer, err)
			return
		}
		thumbnailRef = stored.Ref
	}
	asset, duplicate, err := server.catalog.Ingest(request.Context(), catalog.IngestInput{
		BlobRef: original.Ref, SHA256: original.Hash, Size: original.Size, Filename: filename,
		MIMEType: info.MIMEType, Kind: info.Kind, Width: info.Width, Height: info.Height, ThumbnailRef: thumbnailRef,
		VersionOf: request.PathValue("id"), CollectionID: collectionID,
	})
	if err != nil {
		server.failure(writer, err)
		return
	}
	status := http.StatusCreated
	if duplicate {
		status = http.StatusOK
	}
	respond(writer, status, map[string]any{"asset": asset, "duplicate": duplicate})
}

func safeFilename(filename string) (string, error) {
	filename = path.Base(strings.ReplaceAll(filename, "\\", "/"))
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
