package httpapi

import (
	"net/http"

	"labkit.local/apps/api/internal/http/middleware"
	queuesvc "labkit.local/apps/api/internal/service/queue"
)

// QueueHandler reports the evaluation queue as a whole, so a student can
// see the wait before submitting. Queue length is not personal: it needs
// no sign-in.
type QueueHandler struct {
	Service *queuesvc.Service
}

func (h *QueueHandler) GetQueue(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	snapshot, err := h.Service.Snapshot(r.Context())
	if err != nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	writeJSON(w, http.StatusOK, snapshot.Summary())
}
