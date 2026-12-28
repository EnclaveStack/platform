package httpapi

import "net/http"

// listConnections answers with the outside providers in use (L3-002 §21.3).
func (s *Server) listConnections(w http.ResponseWriter, r *http.Request) {
	out, err := s.resources.Connections(r.Context(), principal(r.Context()), r.URL.Query().Get("project"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
