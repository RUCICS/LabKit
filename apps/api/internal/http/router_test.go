package httpapi

import (
	"cmp"
	"context"
	cryptorand "crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"labkit.local/apps/api/internal/http/middleware"
	labsvc "labkit.local/apps/api/internal/service/labs"
	boardsvc "labkit.local/apps/api/internal/service/leaderboard"
	personal "labkit.local/apps/api/internal/service/personal"
	submissionsvc "labkit.local/apps/api/internal/service/submissions"
	"labkit.local/packages/go/db/sqlc"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestHealthEndpointReturnsOKJSON(t *testing.T) {
	handler := NewRouter()

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	var payload map[string]string
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got := payload["status"]; got != "ok" {
		t.Fatalf("status = %q, want %q", got, "ok")
	}
}

func TestRequestIDMiddlewareSetsHeaderAndContext(t *testing.T) {
	const requestID = "request-123"

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := middleware.RequestIDFromContext(r.Context()); got != requestID {
			t.Fatalf("request id in context = %q, want %q", got, requestID)
		}
		if got := w.Header().Get("X-Request-Id"); got != requestID {
			t.Fatalf("request id header in handler = %q, want %q", got, requestID)
		}
		_, _ = w.Write([]byte("ok"))
	})

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Request-Id", requestID)

	middleware.RequestIDMiddleware(next).ServeHTTP(rr, req)

	if got := rr.Header().Get("X-Request-Id"); got != requestID {
		t.Fatalf("request id response header = %q, want %q", got, requestID)
	}
}

func TestRequestIDMiddlewarePanicsOnNilHandler(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatalf("RequestIDMiddleware(nil) did not panic")
		}
	}()

	_ = middleware.RequestIDMiddleware(nil)
}

func TestRequestIDMiddlewareGeneratesDistinctFallbackIDsWhenRandFails(t *testing.T) {
	originalReader := cryptorand.Reader
	cryptorand.Reader = failingReader{}
	defer func() {
		cryptorand.Reader = originalReader
	}()

	var seen []string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, middleware.RequestIDFromContext(r.Context()))
		w.WriteHeader(http.StatusNoContent)
	})

	handler := middleware.RequestIDMiddleware(next)

	for range 2 {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		handler.ServeHTTP(rr, req)
	}

	if len(seen) != 2 {
		t.Fatalf("captured %d request ids, want 2", len(seen))
	}
	for i, requestID := range seen {
		if requestID == "" {
			t.Fatalf("request id %d was empty", i)
		}
		if requestID == "unknown" {
			t.Fatalf("request id %d = %q, want generated fallback id", i, requestID)
		}
	}
	if seen[0] == seen[1] {
		t.Fatalf("request ids = %q and %q, want distinct fallback ids", seen[0], seen[1])
	}
}

func TestWriteErrorSerializesStructuredJSON(t *testing.T) {
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req = req.WithContext(middleware.ContextWithRequestID(req.Context(), "request-abc"))

	middleware.WriteError(rr, req, http.StatusBadRequest, "invalid_request", "bad thing")

	if got := rr.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("content type = %q, want %q", got, "application/json")
	}
	if got := rr.Header().Get("X-Request-Id"); got != "request-abc" {
		t.Fatalf("request id header = %q, want %q", got, "request-abc")
	}
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusBadRequest)
	}

	var payload struct {
		Error struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got := payload.Error.Code; got != "invalid_request" {
		t.Fatalf("error code = %q, want %q", got, "invalid_request")
	}
	if got := payload.Error.Message; got != "bad thing" {
		t.Fatalf("error message = %q, want %q", got, "bad thing")
	}
	if got := payload.Error.RequestID; got != "request-abc" {
		t.Fatalf("error request_id = %q, want %q", got, "request-abc")
	}
}

func TestRouterGeneratesRequestIDForMatchedRoutes(t *testing.T) {
	handler := NewRouter()

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)

	handler.ServeHTTP(rr, req)

	requestID := rr.Header().Get("X-Request-Id")
	if requestID == "" {
		t.Fatalf("request id header was empty")
	}
	if requestID == "unknown" {
		t.Fatalf("request id header = %q, want generated request id", requestID)
	}
}

func TestRouterWiresLeaderboardRoute(t *testing.T) {
	handler := NewRouter(WithLeaderboardService(failingLeaderboardService{}))

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab/problems/p2/board?by=speedup", nil)

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	var board boardsvc.Board
	if err := json.Unmarshal(rr.Body.Bytes(), &board); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if board.LabID != "perflab" || board.ProblemID != "p2" || board.SelectedMetric != "speedup" {
		t.Fatalf("board = %+v, want perflab/p2 by speedup", board)
	}
}

func TestRouterReturnsStructuredJSONForNotFound(t *testing.T) {
	handler := NewRouter()

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/missing", nil)

	handler.ServeHTTP(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", "not_found", "Not Found")
}

func TestRouterReturnsStructuredJSONForMethodNotAllowed(t *testing.T) {
	handler := NewRouter()

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/healthz", nil)

	handler.ServeHTTP(rr, req)

	if got := rr.Header().Get("Allow"); got != "GET, HEAD" {
		t.Fatalf("allow header = %q, want %q", got, "GET, HEAD")
	}

	assertStructuredErrorResponse(t, rr, http.StatusMethodNotAllowed, "", "method_not_allowed", "Method Not Allowed")
}

func TestRouterPreservesCanonicalPathRedirects(t *testing.T) {
	handler := NewRouter()

	testCases := []struct {
		name string
		path string
	}{
		{name: "double slash", path: "//healthz"},
		{name: "dot dot segment", path: "/../healthz"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)

			handler.ServeHTTP(rr, req)

			if rr.Code != http.StatusTemporaryRedirect {
				t.Fatalf("status = %d, want %d", rr.Code, http.StatusTemporaryRedirect)
			}
			if got := rr.Header().Get("Location"); got != "/healthz" {
				t.Fatalf("location = %q, want %q", got, "/healthz")
			}
			if got := rr.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
				t.Fatalf("content type = %q, want %q", got, "text/html; charset=utf-8")
			}
		})
	}
}

func TestRouterLabsEndpointsAreReachableWithProvidedService(t *testing.T) {
	repo := newHTTPFakeLabRepository()
	service := labsvc.NewService(repo)
	router := NewRouter(WithLabsService(service), WithAdminToken("secret-token"))

	registerResponse := httptest.NewRecorder()
	registerRequest := httptest.NewRequest(http.MethodPost, "/api/admin/labs", strings.NewReader(perflabTOML(false, openSchedule)))
	registerRequest.Header.Set("Authorization", "Bearer secret-token")
	router.ServeHTTP(registerResponse, registerRequest)

	if registerResponse.Code != http.StatusCreated {
		t.Fatalf("POST /api/admin/labs status = %d, want %d body=%s", registerResponse.Code, http.StatusCreated, registerResponse.Body.String())
	}

	secondRegisterResponse := httptest.NewRecorder()
	secondRegisterRequest := httptest.NewRequest(http.MethodPost, "/api/admin/labs", strings.NewReader(perflabNonStructuralTOML(openSchedule)))
	secondRegisterRequest.Header.Set("Authorization", "Bearer secret-token")
	router.ServeHTTP(secondRegisterResponse, secondRegisterRequest)

	assertStructuredErrorResponse(t, secondRegisterResponse, http.StatusConflict, "", "lab_already_exists", "Lab already exists")

	listResponse := httptest.NewRecorder()
	listRequest := httptest.NewRequest(http.MethodGet, "/api/labs", nil)
	router.ServeHTTP(listResponse, listRequest)

	if listResponse.Code != http.StatusOK {
		t.Fatalf("GET /api/labs status = %d, want %d body=%s", listResponse.Code, http.StatusOK, listResponse.Body.String())
	}

	var listPayload struct {
		Labs []labsvc.Lab `json:"labs"`
	}
	if err := json.Unmarshal(listResponse.Body.Bytes(), &listPayload); err != nil {
		t.Fatalf("unmarshal GET /api/labs response: %v", err)
	}
	if len(listPayload.Labs) != 1 {
		t.Fatalf("len(labs) = %d, want 1", len(listPayload.Labs))
	}
	lab := listPayload.Labs[0]
	if lab.ID != "perflab" || len(lab.Problems) != 2 || lab.Problems[0].ID != "p1" || lab.Problems[1].ID != "p2" {
		t.Fatalf("lab = %s with problems %+v, want perflab with p1, p2", lab.ID, lab.Problems)
	}
	assertNoEvaluatorImage(t, listResponse.Body.String())

	detailResponse := httptest.NewRecorder()
	detailRequest := httptest.NewRequest(http.MethodGet, "/api/labs/perflab", nil)
	router.ServeHTTP(detailResponse, detailRequest)

	if detailResponse.Code != http.StatusOK {
		t.Fatalf("GET /api/labs/perflab status = %d, want %d body=%s", detailResponse.Code, http.StatusOK, detailResponse.Body.String())
	}
	assertNoEvaluatorImage(t, detailResponse.Body.String())
	if upper := regexp.MustCompile(`"[A-Z][A-Za-z]*":`).FindString(detailResponse.Body.String()); upper != "" {
		t.Fatalf("GET /api/labs/perflab has Go-style key %s: %s", upper, detailResponse.Body.String())
	}

	updateResponse := httptest.NewRecorder()
	updateRequest := httptest.NewRequest(http.MethodPut, "/api/admin/labs/perflab", strings.NewReader(perflabNonStructuralTOML(openSchedule)))
	updateRequest.Header.Set("Authorization", "Bearer secret-token")
	router.ServeHTTP(updateResponse, updateRequest)

	if updateResponse.Code != http.StatusOK {
		t.Fatalf("PUT /api/admin/labs/perflab status = %d, want %d body=%s", updateResponse.Code, http.StatusOK, updateResponse.Body.String())
	}
	var updated labsvc.Lab
	if err := json.Unmarshal(updateResponse.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal PUT response: %v", err)
	}
	if updated.Name != "Perf Lab Renamed" || updated.Problems[0].Quota.Daily != 10 {
		t.Fatalf("updated lab = %+v, want renamed with p1 daily 10", updated)
	}
}

func assertNoEvaluatorImage(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, "labkit-perf-") || strings.Contains(body, `"image"`) {
		t.Fatalf("public response exposes evaluator image: %s", body)
	}
}

func TestRouterAdminLabEndpointsRequireBearerToken(t *testing.T) {
	repo := newHTTPFakeLabRepository()
	service := labsvc.NewService(repo)
	router := NewRouter(WithLabsService(service), WithAdminToken("secret-token"))

	for _, tc := range []struct {
		name   string
		method string
		path   string
		token  string
	}{
		{name: "post missing token", method: http.MethodPost, path: "/api/admin/labs"},
		{name: "post wrong token", method: http.MethodPost, path: "/api/admin/labs", token: "Bearer wrong-token"},
		{name: "put missing token", method: http.MethodPut, path: "/api/admin/labs/perflab"},
		{name: "put wrong token", method: http.MethodPut, path: "/api/admin/labs/perflab", token: "Bearer wrong-token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(perflabTOML(false, openSchedule)))
			if tc.token != "" {
				req.Header.Set("Authorization", tc.token)
			}

			router.ServeHTTP(rr, req)

			assertStructuredErrorResponse(t, rr, http.StatusUnauthorized, "", "unauthorized", "Unauthorized")
		})
	}
}

func TestRouterAdminLabEndpointsAcceptCaseInsensitiveBearerScheme(t *testing.T) {
	repo := newHTTPFakeLabRepository()
	service := labsvc.NewService(repo)
	router := NewRouter(WithLabsService(service), WithAdminToken("secret-token"))

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/labs", strings.NewReader(perflabTOML(false, openSchedule)))
	req.Header.Set("Authorization", "bearer secret-token")

	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("POST /api/admin/labs status = %d, want %d body=%s", rr.Code, http.StatusCreated, rr.Body.String())
	}
}

func TestRouterWithoutLabsServiceReturnsStructuredErrorsForLabEndpoints(t *testing.T) {
	router := NewRouter()

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs", nil)
	router.ServeHTTP(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusInternalServerError, "", "internal_server_error", "Internal Server Error")
}

func TestRouterReturnsStructuredInternalServerErrorForLabServiceFailures(t *testing.T) {
	router := NewRouter(WithLabsService(failingLabsService{err: errors.New("db offline")}))

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs", nil)
	router.ServeHTTP(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusInternalServerError, "", "internal_server_error", "Internal Server Error")
}

func TestRouterReturnsBadRequestForInvalidManifest(t *testing.T) {
	repo := newHTTPFakeLabRepository()
	service := labsvc.NewService(repo)
	router := NewRouter(WithLabsService(service), WithAdminToken("secret-token"))

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/labs", strings.NewReader("not toml"))
	req.Header.Set("Authorization", "Bearer secret-token")
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusBadRequest, rr.Body.String())
	}

	var payload struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal invalid manifest response: %v", err)
	}
	if payload.Error.Code != "invalid_manifest" {
		t.Fatalf("error code = %q, want %q", payload.Error.Code, "invalid_manifest")
	}
	if !strings.Contains(payload.Error.Message, "invalid manifest: parse lab manifest:") {
		t.Fatalf("error message = %q, want parse prefix", payload.Error.Message)
	}
}

func assertStructuredErrorResponse(t *testing.T, rr *httptest.ResponseRecorder, wantStatus int, wantRequestID, wantCode, wantMessage string) {
	t.Helper()

	if rr.Code != wantStatus {
		t.Fatalf("status = %d, want %d", rr.Code, wantStatus)
	}
	if got := rr.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("content type = %q, want %q", got, "application/json")
	}

	headerRequestID := rr.Header().Get("X-Request-Id")
	if wantRequestID == "" {
		if headerRequestID == "" {
			t.Fatalf("request id header was empty")
		}
		if headerRequestID == "unknown" {
			t.Fatalf("request id header = %q, want generated request id", headerRequestID)
		}
	} else if headerRequestID != wantRequestID {
		t.Fatalf("request id header = %q, want %q", headerRequestID, wantRequestID)
	}

	var payload struct {
		Error struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got := payload.Error.Code; got != wantCode {
		t.Fatalf("error code = %q, want %q", got, wantCode)
	}
	if got := payload.Error.Message; got != wantMessage {
		t.Fatalf("error message = %q, want %q", got, wantMessage)
	}
	if got := payload.Error.RequestID; got != headerRequestID {
		t.Fatalf("error request_id = %q, want %q", got, headerRequestID)
	}
}

func TestRouterRegistersProfileRoutes(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := personal.NewService(repo)
	handler := NewRouter(WithPersonalService(svc))

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/profile", nil)
	repo.signRequest(t, req, "/api/profile", nil, "nonce-router-profile", 11)

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
}

type failingReader struct{}

func (failingReader) Read(_ []byte) (int, error) {
	return 0, errors.New("boom")
}

var _ io.Reader = failingReader{}

type failingLabsService struct {
	err error
}

func (s failingLabsService) RegisterLab(context.Context, []byte) (labsvc.Lab, error) {
	return labsvc.Lab{}, s.err
}

func (s failingLabsService) UpdateLab(context.Context, string, []byte) (labsvc.Lab, error) {
	return labsvc.Lab{}, s.err
}

func (s failingLabsService) ListPublicLabs(context.Context) ([]labsvc.Lab, error) {
	return nil, s.err
}

func (s failingLabsService) ListAllLabs(context.Context) ([]labsvc.Lab, error) {
	return nil, s.err
}

func (s failingLabsService) GetPublicLab(context.Context, string) (labsvc.Lab, error) {
	return labsvc.Lab{}, s.err
}

func (s failingLabsService) GetLabManifest(context.Context, string) (labsvc.LabManifest, error) {
	return labsvc.LabManifest{}, s.err
}

type failingLeaderboardService struct{}

func (failingLeaderboardService) GetBoard(_ context.Context, ref submissionsvc.ProblemRef, by string, _ int64) (boardsvc.Board, error) {
	return boardsvc.Board{
		LabID:          ref.LabID,
		ProblemID:      ref.ProblemID,
		SelectedMetric: by,
	}, nil
}

func (failingLeaderboardService) Standings(context.Context, string, int64) ([]boardsvc.Standing, error) {
	return nil, nil
}

// httpFakeLabRepository is an in-memory labs.Repository. A transaction
// works on a copy that replaces the repository only when fn succeeds.
type httpFakeLabRepository struct {
	labs     map[string]sqlc.Labs
	problems map[string][]sqlc.Problems
	// withSubmissions marks "lab/problem" pairs that have submissions.
	withSubmissions map[string]bool
}

func newHTTPFakeLabRepository() *httpFakeLabRepository {
	return &httpFakeLabRepository{
		labs:            map[string]sqlc.Labs{},
		problems:        map[string][]sqlc.Problems{},
		withSubmissions: map[string]bool{},
	}
}

// seed stores a lab as the labs service would have registered it.
func (r *httpFakeLabRepository) seed(t *testing.T, doc string) {
	t.Helper()
	lab, problems := storedLab(t, doc)
	r.labs[lab.ID] = lab
	r.problems[lab.ID] = problems
}

func (r *httpFakeLabRepository) WithTx(_ context.Context, fn func(labsvc.TxRepository) error) error {
	tx := &httpFakeLabRepository{
		labs:            maps.Clone(r.labs),
		problems:        map[string][]sqlc.Problems{},
		withSubmissions: r.withSubmissions,
	}
	for id, rows := range r.problems {
		tx.problems[id] = slices.Clone(rows)
	}
	if err := fn(tx); err != nil {
		return err
	}
	r.labs, r.problems = tx.labs, tx.problems
	return nil
}

func (r *httpFakeLabRepository) GetLab(_ context.Context, id string) (sqlc.Labs, error) {
	row, ok := r.labs[id]
	if !ok {
		return sqlc.Labs{}, pgx.ErrNoRows
	}
	return row, nil
}

func (r *httpFakeLabRepository) ListProblemsByLab(_ context.Context, labID string) ([]sqlc.Problems, error) {
	rows := slices.Clone(r.problems[labID])
	slices.SortFunc(rows, func(a, b sqlc.Problems) int { return cmp.Compare(a.Position, b.Position) })
	return rows, nil
}

func (r *httpFakeLabRepository) ListLabs(_ context.Context) ([]sqlc.Labs, error) {
	items := slices.Collect(maps.Values(r.labs))
	slices.SortFunc(items, func(a, b sqlc.Labs) int { return cmp.Compare(a.ID, b.ID) })
	return items, nil
}

func (r *httpFakeLabRepository) ListProblems(ctx context.Context) ([]sqlc.Problems, error) {
	labs, err := r.ListLabs(ctx)
	if err != nil {
		return nil, err
	}
	var items []sqlc.Problems
	for _, lab := range labs {
		rows, err := r.ListProblemsByLab(ctx, lab.ID)
		if err != nil {
			return nil, err
		}
		items = append(items, rows...)
	}
	return items, nil
}

func (r *httpFakeLabRepository) CreateLab(_ context.Context, arg sqlc.CreateLabParams) (sqlc.Labs, error) {
	row := sqlc.Labs{
		ID:                arg.ID,
		Name:              arg.Name,
		Manifest:          append([]byte(nil), arg.Manifest...),
		ManifestUpdatedAt: pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC), Valid: true},
	}
	r.labs[arg.ID] = row
	return row, nil
}

func (r *httpFakeLabRepository) UpdateLab(_ context.Context, arg sqlc.UpdateLabParams) error {
	row, ok := r.labs[arg.ID]
	if !ok {
		return pgx.ErrNoRows
	}
	row.Name = arg.Name
	row.Manifest = append([]byte(nil), arg.Manifest...)
	row.ManifestUpdatedAt = pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC), Valid: true}
	r.labs[arg.ID] = row
	return nil
}

func (r *httpFakeLabRepository) CreateProblem(_ context.Context, arg sqlc.CreateProblemParams) (sqlc.Problems, error) {
	row := sqlc.Problems{
		LabID:    arg.LabID,
		ID:       arg.ID,
		Name:     arg.Name,
		Manifest: append([]byte(nil), arg.Manifest...),
		Position: arg.Position,
	}
	r.problems[arg.LabID] = append(r.problems[arg.LabID], row)
	return row, nil
}

func (r *httpFakeLabRepository) UpdateProblem(_ context.Context, arg sqlc.UpdateProblemParams) error {
	rows := r.problems[arg.LabID]
	for i := range rows {
		if rows[i].ID == arg.ID {
			rows[i].Name = arg.Name
			rows[i].Manifest = append([]byte(nil), arg.Manifest...)
			rows[i].Position = arg.Position
			return nil
		}
	}
	return pgx.ErrNoRows
}

func (r *httpFakeLabRepository) ProblemHasSubmissions(_ context.Context, arg sqlc.ProblemHasSubmissionsParams) (bool, error) {
	return r.withSubmissions[arg.LabID+"/"+arg.ProblemID], nil
}

func (r *httpFakeLabRepository) DeleteProblemProfiles(context.Context, sqlc.DeleteProblemProfilesParams) error {
	return nil
}

func (r *httpFakeLabRepository) DeleteProblemBonusQuota(context.Context, sqlc.DeleteProblemBonusQuotaParams) error {
	return nil
}

func (r *httpFakeLabRepository) DeleteProblem(_ context.Context, arg sqlc.DeleteProblemParams) error {
	r.problems[arg.LabID] = slices.DeleteFunc(r.problems[arg.LabID], func(p sqlc.Problems) bool { return p.ID == arg.ID })
	return nil
}

var _ labsvc.Repository = (*httpFakeLabRepository)(nil)
var _ labsvc.TxRepository = (*httpFakeLabRepository)(nil)
