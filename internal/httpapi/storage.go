package httpapi

import (
	"net/http"

	"github.com/axiomdam/axiomdam/internal/blobstore"
)

func (server *Server) capacity() (blobstore.Capacity, error) {
	capacity, err := server.blobs.Capacity()
	return capacity.Classify(server.configuration.MinFreeBytes, uint64(server.configuration.MaxUploadBytes), server.configuration.StorageWarnPercent), err
}

func (server *Server) storageInfo(writer http.ResponseWriter, request *http.Request) {
	capacity, err := server.capacity()
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, capacity)
}
