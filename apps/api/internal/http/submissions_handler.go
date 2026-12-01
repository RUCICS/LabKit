package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"labkit.local/apps/api/internal/http/middleware"
	submissionsvc "labkit.local/apps/api/internal/service/submissions"
	"labkit.local/packages/go/auth"
)

type SubmissionsService interface {
	Intake(context.Context, submissionsvc.SubmitInput) (submissionsvc.Submission, error)
	IntakeFromSession(context.Context, submissionsvc.SessionSubmitInput) (submissionsvc.Submission, error)
	GetSubmitPrecheck(context.Context, int64, submissionsvc.ProblemRef) (submissionsvc.SubmitPrecheck, error)
}

type SubmissionsHandler struct {
	Service  SubmissionsService
	Personal PersonalService
}

func (h *SubmissionsHandler) CreateSubmission(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_submission", "invalid multipart request")
		return
	}
	files, ok := readUploadedFiles(w, r)
	if !ok {
		return
	}

	if session, ok := browserSessionFromRequest(r); ok {
		if !requireWebClientHeader(w, r) {
			return
		}
		submission, err := h.Service.IntakeFromSession(r.Context(), submissionsvc.SessionSubmitInput{
			LabID:     r.PathValue("labID"),
			ProblemID: r.PathValue("problemID"),
			UserID:    session.UserID,
			Files:     files,
		})
		if err != nil {
			h.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, submission)
		return
	}

	keyFingerprint := strings.TrimSpace(r.Header.Get("X-LabKit-Key-Fingerprint"))
	if keyFingerprint == "" {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_submission", "invalid key fingerprint")
		return
	}
	timestamp, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(r.Header.Get("X-LabKit-Timestamp")))
	if err != nil {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_submission", "invalid timestamp")
		return
	}
	signature, err := base64.StdEncoding.DecodeString(strings.TrimSpace(r.Header.Get("X-LabKit-Signature")))
	if err != nil {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_submission", "invalid signature encoding")
		return
	}

	submission, err := h.Service.Intake(r.Context(), submissionsvc.SubmitInput{
		LabID:          r.PathValue("labID"),
		ProblemID:      r.PathValue("problemID"),
		KeyFingerprint: keyFingerprint,
		Timestamp:      timestamp,
		Nonce:          strings.TrimSpace(r.Header.Get("X-LabKit-Nonce")),
		Signature:      signature,
		Files:          files,
	})
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, submission)
}

func readUploadedFiles(w http.ResponseWriter, r *http.Request) ([]submissionsvc.UploadFile, bool) {
	files := make([]submissionsvc.UploadFile, 0, len(r.MultipartForm.File))
	for _, entries := range r.MultipartForm.File {
		for _, entry := range entries {
			handle, err := entry.Open()
			if err != nil {
				middleware.WriteError(w, r, http.StatusBadRequest, "invalid_submission", "invalid uploaded file")
				return nil, false
			}
			content, readErr := io.ReadAll(handle)
			_ = handle.Close()
			if readErr != nil {
				middleware.WriteError(w, r, http.StatusBadRequest, "invalid_submission", "invalid uploaded file")
				return nil, false
			}
			files = append(files, submissionsvc.UploadFile{
				Name:    entry.Filename,
				Content: content,
			})
		}
	}
	return files, true
}

func (h *SubmissionsHandler) GetSubmitPrecheck(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil || h.Personal == nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	user, ok := authenticatePersonalRequest(w, r, h.Personal, nil)
	if !ok {
		return
	}
	precheck, err := h.Service.GetSubmitPrecheck(r.Context(), user.UserID, problemRef(r))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, precheck)
}

func (h *SubmissionsHandler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, submissionsvc.ErrLabNotFound):
		middleware.WriteError(w, r, http.StatusNotFound, "lab_not_found", "Lab not found")
	case errors.Is(err, submissionsvc.ErrProblemNotFound):
		middleware.WriteError(w, r, http.StatusNotFound, "problem_not_found", "Problem not found")
	case errors.Is(err, submissionsvc.ErrMissingFiles), errors.Is(err, submissionsvc.ErrInvalidSubmission), errors.Is(err, submissionsvc.ErrSubmissionTooLarge):
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_submission", err.Error())
	case errors.Is(err, submissionsvc.ErrInvalidSignature), errors.Is(err, submissionsvc.ErrSubmissionKey), errors.Is(err, auth.ErrNonceReplayed):
		middleware.WriteError(w, r, http.StatusUnauthorized, "invalid_signature", "Invalid signature")
	case errors.Is(err, submissionsvc.ErrProblemClosed):
		middleware.WriteError(w, r, http.StatusConflict, "problem_closed", "Problem is not open for submissions")
	case errors.Is(err, submissionsvc.ErrDailyQuotaExceeded):
		middleware.WriteError(w, r, http.StatusTooManyRequests, "daily_quota_exceeded", err.Error())
	default:
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
	}
}

// problemRef reads the lab and problem ids from the request path.
func problemRef(r *http.Request) submissionsvc.ProblemRef {
	return submissionsvc.ProblemRef{LabID: r.PathValue("labID"), ProblemID: r.PathValue("problemID")}
}
