package httpapi

import (
	"mime"
	"net/http"

	"github.com/enclavestack/platform/pkg/api"
)

// Copies of data between environments (L3-002 §19.7).

// lazyStream sends the headers of a stream with its first byte, so an error before that is a proper answer.
type lazyStream struct {
	w       http.ResponseWriter
	started bool
}

func (l *lazyStream) Write(b []byte) (int, error) {
	if !l.started {
		l.started = true
		l.w.Header().Set("Content-Type", api.CopyMediaType)
		l.w.Header().Set("Cache-Control", "no-store")
		l.w.WriteHeader(http.StatusOK)
	}
	return l.w.Write(b)
}

func (s *Server) exportData(w http.ResponseWriter, r *http.Request) {
	noDeadlines(w)
	var rules api.CopyRules
	if hasBody(r) {
		if _, err := decode(r, &rules); err != nil {
			s.writeError(w, r, err)
			return
		}
	}
	out := &lazyStream{w: w}
	err := s.resources.Export(r.Context(), principal(r.Context()), r.PathValue("id"), rules, out)
	if err != nil && !out.started {
		s.writeError(w, r, err)
	} else if err != nil && r.Context().Err() == nil {
		s.log.Warn("export cut short", "resource_id", r.PathValue("id"), "error", err)
	}
}

func (s *Server) importData(w http.ResponseWriter, r *http.Request) {
	noDeadlines(w)
	if t, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); t != api.CopyMediaType {
		s.writeError(w, r, api.NewError(api.CodeUnsupportedMediaType, "Send what an export answered, as "+api.CopyMediaType+"."))
		return
	}
	q := r.URL.Query()
	out, err := s.resources.Import(r.Context(), principal(r.Context()), r.PathValue("id"), q.Get("confirm"), q.Get("from"), r.Body)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, out)
}

func (s *Server) undoCopy(w http.ResponseWriter, r *http.Request) {
	out, err := s.resources.UndoCopy(r.Context(), principal(r.Context()), r.PathValue("id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, out)
}
