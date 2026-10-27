package httpapi

import (
	"errors"
	"net/http"

	"github.com/axiomdam/axiomdam/internal/catalog"
)

func (server *Server) relations(writer http.ResponseWriter, request *http.Request) {
	relations, err := server.catalog.Relations(request.Context(), request.PathValue("id"))
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusOK, relations)
}

func (server *Server) createRelation(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		TargetID string `json:"target_id"`
		Kind     string `json:"kind"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	if !uuidPattern.MatchString(body.TargetID) {
		problem(writer, http.StatusBadRequest, "invalid_id", "Invalid target asset identifier")
		return
	}
	relation, err := server.catalog.CreateRelation(request.Context(), request.PathValue("id"), body.TargetID, body.Kind)
	if errors.Is(err, catalog.ErrConflict) {
		problem(writer, http.StatusConflict, "relation_exists", "This relationship already exists")
		return
	}
	if err != nil {
		server.failure(writer, err)
		return
	}
	respond(writer, http.StatusCreated, relation)
}

func (server *Server) removeRelation(writer http.ResponseWriter, request *http.Request) {
	if err := server.catalog.RemoveRelation(request.Context(), request.PathValue("id"), request.PathValue("relation")); err != nil {
		server.failure(writer, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}
