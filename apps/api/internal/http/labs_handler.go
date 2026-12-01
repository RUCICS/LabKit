package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"labkit.local/apps/api/internal/http/middleware"
	labsvc "labkit.local/apps/api/internal/service/labs"
	boardsvc "labkit.local/apps/api/internal/service/leaderboard"
)

type LabsService interface {
	RegisterLab(context.Context, []byte) (labsvc.Lab, error)
	UpdateLab(context.Context, string, []byte) (labsvc.Lab, error)
	ListPublicLabs(context.Context) ([]labsvc.Lab, error)
	ListAllLabs(context.Context) ([]labsvc.Lab, error)
	GetPublicLab(context.Context, string) (labsvc.Lab, error)
	GetLabManifest(context.Context, string) (labsvc.LabManifest, error)
}

type LabsHandler struct {
	Service  LabsService
	Board    LeaderboardService
	Personal PersonalService
}

// labDetailResponse is a lab with, for a signed-in viewer, their standing on
// each problem so the lab overview needs a single request.
type labDetailResponse struct {
	labsvc.Lab
	Viewer *labViewer `json:"viewer,omitempty"`
}

type labViewer struct {
	Problems []boardsvc.Standing `json:"problems"`
}

func (h *LabsHandler) RegisterLab(w http.ResponseWriter, r *http.Request) {
	rawManifest, ok := h.readManifest(w, r)
	if !ok {
		return
	}
	lab, err := h.Service.RegisterLab(r.Context(), rawManifest)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, lab)
}

func (h *LabsHandler) UpdateLab(w http.ResponseWriter, r *http.Request) {
	rawManifest, ok := h.readManifest(w, r)
	if !ok {
		return
	}

	lab, err := h.Service.UpdateLab(r.Context(), r.PathValue("labID"), rawManifest)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, lab)
}

func (h *LabsHandler) ListLabs(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}

	labs, err := h.Service.ListPublicLabs(r.Context())
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"labs": labs})
}

// ListAllLabs lists every lab, including those not yet visible, for admins.
func (h *LabsHandler) ListAllLabs(w http.ResponseWriter, r *http.Request) {
	labs, err := h.Service.ListAllLabs(r.Context())
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"labs": labs})
}

// GetLabManifest returns a lab's complete manifest, for admins.
func (h *LabsHandler) GetLabManifest(w http.ResponseWriter, r *http.Request) {
	lab, err := h.Service.GetLabManifest(r.Context(), r.PathValue("labID"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, lab)
}

func (h *LabsHandler) GetLab(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}

	viewerUserID, ok := optionalViewer(w, r, h.Personal)
	if !ok {
		return
	}
	lab, err := h.Service.GetPublicLab(r.Context(), r.PathValue("labID"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	resp := labDetailResponse{Lab: lab}
	if viewerUserID != 0 {
		standings, err := h.Board.Standings(r.Context(), lab.ID, viewerUserID)
		if err != nil {
			middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
			return
		}
		resp.Viewer = &labViewer{Problems: standings}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *LabsHandler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, labsvc.ErrLabNotFound):
		middleware.WriteError(w, r, http.StatusNotFound, "lab_not_found", "Lab not found")
	case errors.Is(err, labsvc.ErrLabAlreadyExists):
		middleware.WriteError(w, r, http.StatusConflict, "lab_already_exists", "Lab already exists")
	case errors.Is(err, labsvc.ErrInvalidManifest):
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_manifest", err.Error())
	case errors.Is(err, labsvc.ErrStructuralUpdate):
		middleware.WriteError(w, r, http.StatusConflict, "structural_update_rejected", err.Error())
	case errors.Is(err, labsvc.ErrProblemHasSubmissions):
		middleware.WriteError(w, r, http.StatusConflict, "problem_has_submissions", err.Error())
	default:
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
	}
}

func (h *LabsHandler) readManifest(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return nil, false
	}

	rawManifest, err := io.ReadAll(r.Body)
	if err != nil {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_manifest", "invalid manifest")
		return nil, false
	}
	return rawManifest, true
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
