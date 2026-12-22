package httpapi

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"labkit.local/apps/api/internal/http/middleware"
	adminsvc "labkit.local/apps/api/internal/service/admin"
	submissionsvc "labkit.local/apps/api/internal/service/submissions"
)

type AdminService interface {
	ExportRanking(context.Context, submissionsvc.ProblemRef) (adminsvc.ExportRankingResult, error)
	Reevaluate(context.Context, submissionsvc.ProblemRef) (adminsvc.ReevaluateResult, error)
	QueueStatus(context.Context, submissionsvc.ProblemRef) (adminsvc.QueueStatus, error)
	ResetQuota(context.Context, submissionsvc.ProblemRef) (adminsvc.ResetQuotaResult, error)
	AdjustBonusQuota(context.Context, submissionsvc.ProblemRef, int, bool) (adminsvc.AdjustBonusQuotaResult, error)
	ResetBonusQuota(context.Context, submissionsvc.ProblemRef, bool) (adminsvc.AdjustBonusQuotaResult, error)
}

type AdminHandler struct {
	Service AdminService
}

func (h *AdminHandler) ExportRanking(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}

	result, err := h.Service.ExportRanking(r.Context(), problemRef(r))
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	h.writeCSVHeader(w, result.Filename)
	w.WriteHeader(http.StatusOK)

	writer := csv.NewWriter(w)
	_ = writer.Write(result.Columns)
	for _, row := range result.Rows {
		rank := ""
		if !row.Late {
			rank = strconv.Itoa(row.Rank)
		}
		record := []string{
			row.StudentID,
			rank,
			row.Nickname,
			row.Track,
			strconv.FormatBool(row.Late),
			row.SubmittedAt.Format(time.RFC3339),
		}
		record = append(record, row.Scores...)
		_ = writer.Write(record)
	}
	writer.Flush()
}

func (h *AdminHandler) Reevaluate(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}

	result, err := h.Service.Reevaluate(r.Context(), problemRef(r))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (h *AdminHandler) GetQueueStatus(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}

	result, err := h.Service.QueueStatus(r.Context(), problemRef(r))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *AdminHandler) ResetQuota(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	result, err := h.Service.ResetQuota(r.Context(), problemRef(r))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *AdminHandler) AdjustBonusQuota(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	var body struct {
		Delta  int  `json:"delta"`
		DryRun bool `json:"dry_run"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_request_body", "Request body must include integer delta")
		return
	}
	if body.Delta == 0 {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_delta", "delta must be non-zero")
		return
	}
	result, err := h.Service.AdjustBonusQuota(r.Context(), problemRef(r), body.Delta, body.DryRun)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *AdminHandler) ResetBonusQuota(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	var body struct {
		DryRun bool `json:"dry_run"`
	}
	// The body is optional (an apply call sends none), but a body that is
	// present must parse: a mangled dry run must not turn into a real reset.
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_request_body", "Request body must be JSON")
		return
	}
	result, err := h.Service.ResetBonusQuota(r.Context(), problemRef(r), body.DryRun)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *AdminHandler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, adminsvc.ErrLabNotFound):
		middleware.WriteError(w, r, http.StatusNotFound, "lab_not_found", "Lab not found")
	case errors.Is(err, adminsvc.ErrProblemNotFound):
		middleware.WriteError(w, r, http.StatusNotFound, "problem_not_found", "Problem not found")
	default:
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
	}
}

func (h *AdminHandler) writeCSVHeader(w http.ResponseWriter, filename string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+strings.TrimSpace(filename)+`"`)
}
