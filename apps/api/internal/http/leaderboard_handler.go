package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"labkit.local/apps/api/internal/http/middleware"
	boardsvc "labkit.local/apps/api/internal/service/leaderboard"
	submissionsvc "labkit.local/apps/api/internal/service/submissions"
)

type LeaderboardService interface {
	GetBoard(context.Context, submissionsvc.ProblemRef, string, int64) (boardsvc.Board, error)
	Standings(context.Context, string, int64) ([]boardsvc.Standing, error)
}

type LeaderboardHandler struct {
	Service  LeaderboardService
	Personal PersonalService
}

func (h *LeaderboardHandler) GetBoard(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}

	viewerUserID, ok := optionalViewer(w, r, h.Personal)
	if !ok {
		return
	}

	board, err := h.Service.GetBoard(r.Context(), problemRef(r), r.URL.Query().Get("by"), viewerUserID)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, board)
}

func (h *LeaderboardHandler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, boardsvc.ErrLabNotFound):
		middleware.WriteError(w, r, http.StatusNotFound, "lab_not_found", "Lab not found")
	case errors.Is(err, boardsvc.ErrProblemNotFound):
		middleware.WriteError(w, r, http.StatusNotFound, "problem_not_found", "Problem not found")
	case errors.Is(err, boardsvc.ErrLabHidden):
		middleware.WriteError(w, r, http.StatusNotFound, "lab_hidden", "Leaderboard is hidden")
	case errors.Is(err, boardsvc.ErrMetricNotFound):
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_metric", "Invalid metric")
	default:
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
	}
}

// optionalViewer identifies the signed-in user from a browser session or a
// signed CLI request. Anonymous requests yield 0. A CLI request that carries
// a key but fails verification is rejected rather than treated as anonymous.
func optionalViewer(w http.ResponseWriter, r *http.Request, personal PersonalService) (int64, bool) {
	if user, ok := authenticateBrowserSessionRequest(r); ok {
		return user.UserID, true
	}
	if strings.TrimSpace(r.Header.Get("X-LabKit-Key-Fingerprint")) != "" && personal != nil {
		user, ok := authenticatePersonalRequest(w, r, personal, nil)
		if !ok {
			return 0, false
		}
		return user.UserID, true
	}
	return 0, true
}
