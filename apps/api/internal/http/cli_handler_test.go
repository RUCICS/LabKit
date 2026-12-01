package httpapi

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"labkit.local/apps/api/internal/storage"
)

func newCLITestRouter(t *testing.T) *Router {
	t.Helper()
	return NewRouter(WithAdminToken(fileTestToken), WithCLIStore(storage.NewFileStore(t.TempDir())))
}

func TestInstallScriptsPointAtTheRequestingServer(t *testing.T) {
	router := newCLITestRouter(t)
	for _, name := range []string{"install.sh", "install.ps1"} {
		rr := do(router, http.MethodGet, "/api/cli/"+name, "", map[string]string{"X-Forwarded-Proto": "https"})
		body := rr.Body.String()
		if rr.Code != http.StatusOK || strings.Contains(body, baseURLPlaceholder) {
			t.Fatalf("GET %s = %d, placeholder left: %v", name, rr.Code, strings.Contains(body, baseURLPlaceholder))
		}
		if !strings.Contains(body, "https://example.com/api/cli/") {
			t.Fatalf("%s does not name this server:\n%s", name, body[:200])
		}
	}
}

func TestCLIPublishFlow(t *testing.T) {
	router := newCLITestRouter(t)
	auth := map[string]string{"Authorization": "Bearer " + fileTestToken}

	if rr := do(router, http.MethodGet, "/api/cli/latest", "", nil); rr.Code != http.StatusNotFound {
		t.Fatalf("latest before publishing = %d, want 404", rr.Code)
	}
	if rr := do(router, http.MethodPut, "/api/admin/cli/latest", "v1.0.0", auth); rr.Code != http.StatusConflict {
		t.Fatalf("pointing latest at an empty version = %d, want 409", rr.Code)
	}
	for _, name := range []string{"labkit_v1.0.0_linux_amd64.tar.gz", "checksums.txt"} {
		if rr := do(router, http.MethodPut, "/api/admin/cli/dist/v1.0.0/"+name, "data:"+name, auth); rr.Code != http.StatusCreated {
			t.Fatalf("upload %s = %d %s", name, rr.Code, rr.Body.String())
		}
	}
	if rr := do(router, http.MethodPut, "/api/admin/cli/latest", "v1.0.0\n", auth); rr.Code != http.StatusOK {
		t.Fatalf("set latest = %d %s", rr.Code, rr.Body.String())
	}
	if rr := do(router, http.MethodGet, "/api/cli/latest", "", nil); rr.Code != http.StatusOK || rr.Body.String() != "v1.0.0\n" {
		t.Fatalf("latest = %d %q", rr.Code, rr.Body.String())
	}
	rr := do(router, http.MethodGet, "/api/cli/dist/v1.0.0/labkit_v1.0.0_linux_amd64.tar.gz", "", nil)
	body, _ := io.ReadAll(rr.Body)
	if rr.Code != http.StatusOK || string(body) != "data:labkit_v1.0.0_linux_amd64.tar.gz" {
		t.Fatalf("dist = %d %q", rr.Code, body)
	}
	if rr := do(router, http.MethodGet, "/api/cli/dist/latest/version", "", nil); rr.Code != http.StatusNotFound {
		t.Fatalf("the latest pointer must not be served as a version, got %d", rr.Code)
	}
	for _, path := range []string{"/api/admin/cli/dist/v1.0.0/x", "/api/admin/cli/latest"} {
		if rr := do(router, http.MethodPut, path, "v1.0.0", nil); rr.Code != http.StatusUnauthorized {
			t.Fatalf("PUT %s without token = %d, want 401", path, rr.Code)
		}
	}
}
