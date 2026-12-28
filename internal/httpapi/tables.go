package httpapi

import (
	"net/http"

	"github.com/enclavestack/platform/pkg/api"
)

// A database's tables (L2-019, L3-002 §21.2).

func (s *Server) listTables(w http.ResponseWriter, r *http.Request) {
	out, err := s.resources.ListTables(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) readRows(w http.ResponseWriter, r *http.Request) {
	var q api.RowQuery
	if _, err := decode(r, &q); err != nil {
		s.writeError(w, r, err)
		return
	}
	out, err := s.resources.ReadRows(r.Context(), principal(r.Context()), r.PathValue("id"), q)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}
