package httpapi

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	"labkit.local/apps/api/internal/http/middleware"
	"labkit.local/apps/api/internal/storage"
	"labkit.local/packages/go/manifest"
)

// cliVersion names a CLI release directory; "latest" is kept apart from it.
var cliVersion = regexp.MustCompile(`^v[0-9][0-9A-Za-z.+-]*$`)

//go:embed install/install.sh install/install.ps1
var installScripts embed.FS

// baseURLPlaceholder in an install script is replaced with the address the
// script was requested from, so `curl .../install.sh | sh` downloads from the
// same deployment.
const baseURLPlaceholder = "__LABKIT_BASE_URL__"

// CLIHandler serves the CLI installers and the builds they download. Builds
// live in Store as <version>/<file>; the current version is latest/version.
type CLIHandler struct {
	Store *storage.FileStore
}

// InstallScript serves install.sh or install.ps1 with this deployment's
// address filled in.
func (h *CLIHandler) InstallScript(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/cli/")
	script, err := installScripts.ReadFile("install/" + name)
	if err != nil {
		middleware.WriteError(w, r, http.StatusNotFound, "not_found", http.StatusText(http.StatusNotFound))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(bytes.ReplaceAll(script, []byte(baseURLPlaceholder), []byte(requestBaseURL(r))))
}

// Latest reports the version installers should fetch.
func (h *CLIHandler) Latest(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		middleware.WriteError(w, r, http.StatusNotFound, "cli_not_published", "No CLI build has been published on this server")
		return
	}
	f, _, err := h.Store.Open("latest", "version")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			middleware.WriteError(w, r, http.StatusNotFound, "cli_not_published", "No CLI build has been published on this server")
			return
		}
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	defer f.Close()
	version, err := io.ReadAll(f)
	if err != nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = fmt.Fprintln(w, strings.TrimSpace(string(version)))
}

// Dist serves one file of a published CLI build.
func (h *CLIHandler) Dist(w http.ResponseWriter, r *http.Request) {
	version, name := r.PathValue("version"), r.PathValue("name")
	if h.Store == nil || !cliVersion.MatchString(version) {
		middleware.WriteError(w, r, http.StatusNotFound, "not_found", http.StatusText(http.StatusNotFound))
		return
	}
	serveStoredFile(w, r, h.Store, version, name)
}

// UploadDist stores one file of a CLI build, for staff.
func (h *CLIHandler) UploadDist(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		middleware.WriteError(w, r, http.StatusServiceUnavailable, "cli_unconfigured", "CLI storage is not configured (LABKIT_CLI_ROOT)")
		return
	}
	version, name := r.PathValue("version"), r.PathValue("name")
	if !cliVersion.MatchString(version) || !manifest.ValidMaterialName(name) {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_cli_file", "Expected a version like v1.2.3 and a plain file name")
		return
	}
	putStoredFile(w, r, h.Store, version, name)
}

// SetLatest points installers at an uploaded version. The version must have
// its checksums, which installers verify every download against.
func (h *CLIHandler) SetLatest(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		middleware.WriteError(w, r, http.StatusServiceUnavailable, "cli_unconfigured", "CLI storage is not configured (LABKIT_CLI_ROOT)")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 128))
	if err != nil {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_cli_version", "Could not read the version")
		return
	}
	version := strings.TrimSpace(string(body))
	if !cliVersion.MatchString(version) {
		middleware.WriteError(w, r, http.StatusBadRequest, "invalid_cli_version", "Expected a version like v1.2.3")
		return
	}
	missing, err := h.Store.Missing(version, []string{"checksums.txt"})
	if err != nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	if len(missing) > 0 {
		middleware.WriteError(w, r, http.StatusConflict, "cli_version_incomplete", version+" has no checksums.txt; upload the build first")
		return
	}
	if _, err := h.Store.Put("latest", "version", strings.NewReader(version+"\n"), 128); err != nil {
		middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": version})
}

// requestBaseURL is the scheme and host the client used. Behind Caddy or
// nginx the scheme comes from X-Forwarded-Proto; Host is passed through.
func requestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); proto == "http" || proto == "https" {
		scheme = proto
	}
	host := r.Host
	if fwd := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); fwd != "" {
		host = fwd
	}
	return scheme + "://" + host
}
