package httpapi

import "net/http"

// handleGetEvent returns one event by id.
func (s *Server) handleGetEvent(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt64(r, "id")
	if err != nil {
		writeErr(w, errBadRequest("invalid event id"))
		return
	}
	ev, err := s.d.Store.GetEvent(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	// The detail modal shows who was recognised; the list handler already does
	// the same batched lookup.
	if fm, err := s.d.Store.EventFacesFor(r.Context(), []int64{id}); err == nil {
		ev.Faces = fm[id]
	}
	writeJSON(w, http.StatusOK, ev)
}
