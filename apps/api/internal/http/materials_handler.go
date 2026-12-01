package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"labkit.local/apps/api/internal/http/middleware"
	labsvc "labkit.local/apps/api/internal/service/labs"
	"labkit.local/apps/api/internal/storage"
	"labkit.local/packages/go/manifest"
)

const (
	// maxUploadBytes bounds a single uploaded file.
	maxUploadBytes = 64 << 20
	// transferDeadline replaces the server's short read/write timeouts for
	// uploads and downloads, which take longer than an API call on a slow
	// network.
	transferDeadline = 10 * time.Minute
)

// MaterialsHandler serves lab materials to students and takes uploads from
// staff. Store is nil when the deployment has no materials storage.
type MaterialsHandler struct {
	Labs  LabsService
	Store *storage.FileStore
}

// Download serves a material of a visible lab. Only files the manifest
// declares are served, so stale uploads stay private.
func (h *MaterialsHandler) Download(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		middleware.WriteError(w, r, http.StatusNotFound, "material_not_found", "Material not found")
		return
	}
	lab, err := h.Labs.GetPublicLab(r.Context(), r.PathValue("labID"))
	if err != nil {
		if errors.Is(err, labsvc.ErrLabNotFound) {
			middleware.WriteError(w, r, http.StatusNotFound, "lab_not_found", "Lab not found")
			return
		}
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	name := r.PathValue("name")
	if !labDeclaresMaterial(lab, name) {
		middleware.WriteError(w, r, http.StatusNotFound, "material_not_found", "Material not found")
		return
	}
	serveStoredFile(w, r, h.Store, lab.ID, name)
}

// Upload stores a material for a lab. The lab need not be registered yet:
// registration requires its declared materials to be uploaded first.
func (h *MaterialsHandler) Upload(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		middleware.WriteError(w, r, http.StatusServiceUnavailable, "materials_unconfigured", "Materials storage is not configured (LABKIT_MATERIALS_ROOT)")
		return
	}
	labID, name := r.PathValue("labID"), r.PathValue("name")
	if !manifest.ValidMaterialName(labID) || !manifest.ValidMaterialName(name) {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_material_name", "Material names are plain file names")
		return
	}
	putStoredFile(w, r, h.Store, labID, name)
}

func labDeclaresMaterial(lab labsvc.Lab, name string) bool {
	for _, m := range lab.Materials {
		if m == name {
			return true
		}
	}
	for _, p := range lab.Problems {
		for _, m := range p.Materials {
			if m == name {
				return true
			}
		}
	}
	return false
}

func serveStoredFile(w http.ResponseWriter, r *http.Request, store *storage.FileStore, dir, name string) {
	f, info, err := store.Open(dir, name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, storage.ErrBadPath) {
			middleware.WriteError(w, r, http.StatusNotFound, "not_found", http.StatusText(http.StatusNotFound))
			return
		}
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	defer f.Close()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(transferDeadline))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func putStoredFile(w http.ResponseWriter, r *http.Request, store *storage.FileStore, dir, name string) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(transferDeadline))
	res, err := store.Put(dir, name, r.Body, maxUploadBytes)
	switch {
	case errors.Is(err, storage.ErrFileTooLarge):
		middleware.WriteError(w, r, http.StatusRequestEntityTooLarge, "file_too_large", fmt.Sprintf("Uploads are limited to %d MiB", maxUploadBytes>>20))
	case errors.Is(err, storage.ErrBadPath):
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_material_name", err.Error())
	case err != nil:
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
	default:
		writeJSON(w, http.StatusCreated, res)
	}
}
