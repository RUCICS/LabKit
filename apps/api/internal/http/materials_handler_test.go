package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	labsvc "labkit.local/apps/api/internal/service/labs"
	"labkit.local/apps/api/internal/storage"
)

// materialLabs serves one lab, or reports every lab missing when hidden.
type materialLabs struct {
	LabsService
	lab    labsvc.Lab
	hidden bool
}

func (m *materialLabs) GetPublicLab(_ context.Context, id string) (labsvc.Lab, error) {
	if m.hidden || id != m.lab.ID {
		return labsvc.Lab{}, labsvc.ErrLabNotFound
	}
	return m.lab, nil
}

const fileTestToken = "admin-secret"

func newMaterialTestRouter(t *testing.T, labs *materialLabs) (*Router, *storage.FileStore) {
	t.Helper()
	materials := storage.NewFileStore(t.TempDir())
	router := NewRouter(
		WithLabsService(labs),
		WithAdminToken(fileTestToken),
		WithMaterialStore(materials),
	)
	return router, materials
}

func perflabWithMaterials() *materialLabs {
	return &materialLabs{lab: labsvc.Lab{
		ID:        "perflab",
		Materials: []string{"perflab.zip"},
		Problems:  []labsvc.Problem{{ID: "w1", Materials: []string{"w1.zip"}}},
	}}
}

func do(router http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	return rr
}

func TestMaterialDownloadServesDeclaredFilesOfVisibleLabs(t *testing.T) {
	labs := perflabWithMaterials()
	router, materials := newMaterialTestRouter(t, labs)
	for _, name := range []string{"perflab.zip", "w1.zip", "stale.zip"} {
		if _, err := materials.Put("perflab", name, strings.NewReader("zip:"+name), 1<<20); err != nil {
			t.Fatal(err)
		}
	}

	for _, name := range []string{"perflab.zip", "w1.zip"} {
		rr := do(router, http.MethodGet, "/api/labs/perflab/materials/"+name, "", nil)
		if rr.Code != http.StatusOK || rr.Body.String() != "zip:"+name {
			t.Fatalf("GET %s = %d %q", name, rr.Code, rr.Body.String())
		}
		if got := rr.Header().Get("Content-Disposition"); got != `attachment; filename="`+name+`"` {
			t.Fatalf("Content-Disposition = %q", got)
		}
	}
	if rr := do(router, http.MethodGet, "/api/labs/perflab/materials/stale.zip", "", nil); rr.Code != http.StatusNotFound {
		t.Fatalf("an uploaded but undeclared file must stay private, got %d", rr.Code)
	}
	labs.hidden = true
	if rr := do(router, http.MethodGet, "/api/labs/perflab/materials/w1.zip", "", nil); rr.Code != http.StatusNotFound {
		t.Fatalf("a hidden lab's materials must not be served, got %d", rr.Code)
	}
}

func TestMaterialDeclaredButNotUploadedIsNotFound(t *testing.T) {
	router, _ := newMaterialTestRouter(t, perflabWithMaterials())
	if rr := do(router, http.MethodGet, "/api/labs/perflab/materials/w1.zip", "", nil); rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
}

func TestMaterialUploadStoresFileForAdmins(t *testing.T) {
	router, materials := newMaterialTestRouter(t, perflabWithMaterials())
	auth := map[string]string{"Authorization": "Bearer " + fileTestToken}

	if rr := do(router, http.MethodPut, "/api/admin/labs/perflab/materials/w1.zip", "zip", nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("upload without token = %d, want 401", rr.Code)
	}
	rr := do(router, http.MethodPut, "/api/admin/labs/perflab/materials/w1.zip", "zip", auth)
	if rr.Code != http.StatusCreated || !strings.Contains(rr.Body.String(), `"size":3`) {
		t.Fatalf("upload = %d %s", rr.Code, rr.Body.String())
	}
	if missing, _ := materials.Missing("perflab", []string{"w1.zip"}); len(missing) != 0 {
		t.Fatal("upload did not store the file")
	}
	if rr := do(router, http.MethodPut, "/api/admin/labs/perflab/materials/.hidden", "x", auth); rr.Code != http.StatusBadRequest {
		t.Fatalf("hidden file name = %d, want 400", rr.Code)
	}
}
