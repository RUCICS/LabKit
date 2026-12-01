package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	adminsvc "labkit.local/apps/api/internal/service/admin"
	gradesvc "labkit.local/apps/api/internal/service/grade"
	labsvc "labkit.local/apps/api/internal/service/labs"
	boardsvc "labkit.local/apps/api/internal/service/leaderboard"
	personal "labkit.local/apps/api/internal/service/personal"
	submissionsvc "labkit.local/apps/api/internal/service/submissions"

	"github.com/google/uuid"
)

const routeTestSubmissionID = "55555555-5555-7555-8555-555555555555"

type routeCase struct {
	method string
	path   string
	body   string
	// multipart sends a one-file multipart body instead of body.
	multipart bool
	// signed adds CLI signature headers; the recorder accepts any signature.
	signed bool
	want   []string
}

// TestRouterRoutesReachHandlersWithLabAndProblemIDs sends each route through
// the real mux, without SetPathValue, so a wildcard name that the handler
// does not read shows up as an empty or swapped id.
func TestRouterRoutesReachHandlersWithLabAndProblemIDs(t *testing.T) {
	student := []routeCase{
		{method: http.MethodGet, path: "/api/labs", want: []string{"ListPublicLabs"}},
		{method: http.MethodGet, path: "/api/labs/perflab", want: []string{"GetPublicLab perflab", "Standings perflab viewer=7"}},
		{method: http.MethodGet, path: "/api/labs/perflab/grade", want: []string{"GetGrade perflab student=2026001"}},
		{method: http.MethodGet, path: "/api/grades", want: []string{"ListGrades student=2026001"}},
		{method: http.MethodGet, path: "/api/labs/perflab/problems/p2/board", want: []string{"GetBoard perflab/p2 viewer=7"}},
		{method: http.MethodGet, path: "/api/labs/perflab/problems/p2/submit/precheck", signed: true, want: []string{"GetSubmitPrecheck perflab/p2"}},
		{method: http.MethodPost, path: "/api/labs/perflab/problems/p2/submit", multipart: true, want: []string{"IntakeFromSession perflab/p2"}},
		{method: http.MethodPost, path: "/api/labs/perflab/problems/p2/submit", multipart: true, signed: true, want: []string{"Intake perflab/p2"}},
		{method: http.MethodGet, path: "/api/labs/perflab/problems/p2/history", want: []string{"ListSubmissionHistory perflab/p2"}},
		{method: http.MethodGet, path: "/api/labs/perflab/problems/p2/submissions/" + routeTestSubmissionID, want: []string{"GetSubmissionDetail perflab/p2 " + routeTestSubmissionID}},
		{method: http.MethodPut, path: "/api/labs/perflab/problems/p2/track", body: `{"track":"speedup"}`, want: []string{"UpdateTrack perflab/p2 speedup"}},
	}
	admin := []routeCase{
		{method: http.MethodGet, path: "/api/admin/labs", want: []string{"ListAllLabs"}},
		{method: http.MethodPost, path: "/api/admin/labs", body: "manifest", want: []string{"RegisterLab"}},
		{method: http.MethodGet, path: "/api/admin/labs/perflab", want: []string{"GetLabManifest perflab"}},
		{method: http.MethodPut, path: "/api/admin/labs/perflab", body: "manifest", want: []string{"UpdateLab perflab"}},
		{method: http.MethodGet, path: "/api/admin/labs/perflab/grades/status", want: []string{"GradeStatus perflab"}},
		{method: http.MethodDelete, path: "/api/admin/labs/perflab/grades", want: []string{"DeleteGrades perflab"}},
		{method: http.MethodPost, path: "/api/admin/labs/perflab/grades/import", body: "student_id,total\n", want: []string{"ImportGrades perflab"}},
		{method: http.MethodPost, path: "/api/admin/labs/perflab/grades/publish", want: []string{"PublishGrades perflab"}},
		{method: http.MethodGet, path: "/api/admin/labs/perflab/problems/p2/ranking.csv", want: []string{"ExportRanking perflab/p2"}},
		{method: http.MethodPost, path: "/api/admin/labs/perflab/problems/p2/reeval", want: []string{"Reevaluate perflab/p2"}},
		{method: http.MethodGet, path: "/api/admin/labs/perflab/problems/p2/queue", want: []string{"QueueStatus perflab/p2"}},
		{method: http.MethodPost, path: "/api/admin/labs/perflab/problems/p2/quota/reset", want: []string{"ResetQuota perflab/p2"}},
		{method: http.MethodPost, path: "/api/admin/labs/perflab/problems/p2/quota/bonus", body: `{"delta":1}`, want: []string{"AdjustBonusQuota perflab/p2 delta=1"}},
		{method: http.MethodPost, path: "/api/admin/labs/perflab/problems/p2/quota/bonus/reset", body: `{}`, want: []string{"ResetBonusQuota perflab/p2"}},
	}

	run := func(t *testing.T, tc routeCase, isAdmin bool) {
		recorder := &routeRecorder{}
		sessions := newFakeBrowserSessions()
		router := newRecordingRouter(recorder, sessions)

		var body io.Reader = strings.NewReader(tc.body)
		contentType := ""
		if tc.multipart {
			buf, ct := newMultipartSubmission(t, "query.c", "int main(void){return 0;}")
			body, contentType = buf, ct
		}
		req := httptest.NewRequest(tc.method, tc.path, body)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		switch {
		case isAdmin:
			req.Header.Set("Authorization", "Bearer secret")
		case tc.signed:
			setAnySignature(req)
		default:
			req.AddCookie(&http.Cookie{Name: browserSessionCookieName, Value: sessions.mustIssue(t, webSession(7, "2026001"))})
			req.Header.Set(webClientHeader, "web")
		}
		rr := httptest.NewRecorder()

		router.ServeHTTP(rr, req)

		if rr.Code < 200 || rr.Code > 299 {
			t.Fatalf("status = %d, want 2xx body=%s", rr.Code, rr.Body.String())
		}
		if !slices.Equal(recorder.calls, tc.want) {
			t.Fatalf("calls = %q, want %q", recorder.calls, tc.want)
		}
	}
	for _, tc := range student {
		name := tc.method + " " + tc.path
		if tc.signed {
			name += " (signed)"
		}
		t.Run(name, func(t *testing.T) { run(t, tc, false) })
	}
	for _, tc := range admin {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) { run(t, tc, true) })
	}
}

func TestRouterAdminRoutesRequireToken(t *testing.T) {
	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/admin/labs"},
		{http.MethodPost, "/api/admin/labs"},
		{http.MethodGet, "/api/admin/labs/perflab"},
		{http.MethodPut, "/api/admin/labs/perflab"},
		{http.MethodGet, "/api/admin/labs/perflab/grades/status"},
		{http.MethodDelete, "/api/admin/labs/perflab/grades"},
		{http.MethodPost, "/api/admin/labs/perflab/grades/import"},
		{http.MethodPost, "/api/admin/labs/perflab/grades/publish"},
		{http.MethodGet, "/api/admin/labs/perflab/problems/p1/ranking.csv"},
		{http.MethodPost, "/api/admin/labs/perflab/problems/p1/reeval"},
		{http.MethodGet, "/api/admin/labs/perflab/problems/p1/queue"},
		{http.MethodPost, "/api/admin/labs/perflab/problems/p1/quota/reset"},
		{http.MethodPost, "/api/admin/labs/perflab/problems/p1/quota/bonus"},
		{http.MethodPost, "/api/admin/labs/perflab/problems/p1/quota/bonus/reset"},
	}
	for _, route := range routes {
		for _, auth := range []string{"", "Bearer wrong", "secret", "Basic secret"} {
			t.Run(route.method+" "+route.path+" auth="+auth, func(t *testing.T) {
				recorder := &routeRecorder{}
				router := newRecordingRouter(recorder, newFakeBrowserSessions())
				req := httptest.NewRequest(route.method, route.path, strings.NewReader(`{"delta":1}`))
				if auth != "" {
					req.Header.Set("Authorization", auth)
				}
				rr := httptest.NewRecorder()

				router.ServeHTTP(rr, req)

				assertStructuredErrorResponse(t, rr, http.StatusUnauthorized, "", "unauthorized", "Unauthorized")
				if len(recorder.calls) != 0 {
					t.Fatalf("calls = %q, want none", recorder.calls)
				}
			})
		}
	}
}

func TestRouterRemovedVersionedPrefixesReturnClientOutdated(t *testing.T) {
	recorder := &routeRecorder{}
	router := newRecordingRouter(recorder, newFakeBrowserSessions())

	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/anything"},
		{http.MethodGet, "/api/v1/labs/perflab"},
		{http.MethodPost, "/api/v1/labs/perflab/submit"},
		{http.MethodGet, "/api/v2/labs"},
		{http.MethodGet, "/api/v2/labs/perflab"},
	} {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, httptest.NewRequest(route.method, route.path, nil))

			assertStructuredErrorResponse(t, rr, http.StatusGone, "", "client_outdated", "CLI 版本过旧，请运行 labkit update")
		})
	}
	if len(recorder.calls) != 0 {
		t.Fatalf("calls = %q, want none", recorder.calls)
	}
}

func TestRouterRemovedLabLevelRoutesAreNotFound(t *testing.T) {
	recorder := &routeRecorder{}
	router := newRecordingRouter(recorder, newFakeBrowserSessions())

	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/api/labs/perflab/submissions"},
		{http.MethodPost, "/api/labs/perflab/submit"},
		{http.MethodPut, "/api/labs/perflab/nickname"},
		{http.MethodGet, "/api/labs/perflab/board"},
		{http.MethodGet, "/api/labs/perflab/history"},
	} {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, httptest.NewRequest(route.method, route.path, nil))

			assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", "not_found", "Not Found")
		})
	}
	if len(recorder.calls) != 0 {
		t.Fatalf("calls = %q, want none", recorder.calls)
	}
}

func TestRouterLabDetailAddsViewerOnlyForSignedInUser(t *testing.T) {
	repo := newHTTPFakeLabRepository()
	repo.seed(t, perflabTOML(false, openSchedule))
	board := &standingsRecorder{standings: []boardsvc.Standing{
		{ProblemID: "p1", Rank: 2, Ranked: 5, Score: &boardsvc.BoardScore{MetricID: "throughput", Value: 1.5}},
		{ProblemID: "p2", Ranked: 0},
	}}
	sessions := newFakeBrowserSessions()
	personalRepo := newPersonalTestRepo(t, false)
	router := NewRouter(
		WithLabsService(labsvc.NewService(repo)),
		WithLeaderboardService(board),
		WithPersonalService(personal.NewService(personalRepo)),
		WithBrowserSessions(sessions),
	)

	get := func(t *testing.T, decorate func(*http.Request)) map[string]json.RawMessage {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab", nil)
		decorate(req)
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
		}
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		return payload
	}

	t.Run("anonymous", func(t *testing.T) {
		board.calls = nil
		payload := get(t, func(*http.Request) {})
		if _, ok := payload["viewer"]; ok {
			t.Fatalf("anonymous response has viewer: %s", payload["viewer"])
		}
		if len(board.calls) != 0 {
			t.Fatalf("Standings calls = %q, want none", board.calls)
		}
	})

	assertViewer := func(t *testing.T, payload map[string]json.RawMessage) {
		t.Helper()
		raw, ok := payload["viewer"]
		if !ok {
			t.Fatal("signed-in response has no viewer")
		}
		var viewer struct {
			Problems []boardsvc.Standing `json:"problems"`
		}
		if err := json.Unmarshal(raw, &viewer); err != nil {
			t.Fatalf("unmarshal viewer: %v", err)
		}
		if len(viewer.Problems) != 2 || viewer.Problems[0].ProblemID != "p1" || viewer.Problems[0].Rank != 2 || viewer.Problems[1].ProblemID != "p2" {
			t.Fatalf("viewer.problems = %+v, want p1 rank 2 then p2", viewer.Problems)
		}
		if !slices.Equal(board.calls, []string{"perflab viewer=7"}) {
			t.Fatalf("Standings calls = %q, want one for perflab viewer 7", board.calls)
		}
	}

	t.Run("browser session", func(t *testing.T) {
		board.calls = nil
		token := sessions.mustIssue(t, webSession(7, "2026001"))
		assertViewer(t, get(t, func(req *http.Request) {
			req.AddCookie(&http.Cookie{Name: browserSessionCookieName, Value: token})
		}))
	})

	t.Run("signed CLI request", func(t *testing.T) {
		board.calls = nil
		assertViewer(t, get(t, func(req *http.Request) {
			personalRepo.signRequest(t, req, "/api/labs/perflab", nil, "nonce-lab-viewer", 11)
		}))
	})
}

func TestRouterAdminListsHiddenLabs(t *testing.T) {
	repo := newHTTPFakeLabRepository()
	repo.seed(t, perflabTOML(false, openSchedule))
	repo.seed(t, strings.Replace(perflabTOML(false, hiddenSchedule), `id = "perflab"`, `id = "hiddenlab"`, 1))
	router := NewRouter(WithLabsService(labsvc.NewService(repo)), WithAdminToken("secret"))

	listIDs := func(t *testing.T, req *http.Request) map[string]bool {
		t.Helper()
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want %d body=%s", req.URL.Path, rr.Code, http.StatusOK, rr.Body.String())
		}
		var payload struct {
			Labs []labsvc.Lab `json:"labs"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		ids := map[string]bool{}
		for _, lab := range payload.Labs {
			ids[lab.ID] = lab.Visible
		}
		return ids
	}

	public := listIDs(t, httptest.NewRequest(http.MethodGet, "/api/labs", nil))
	if len(public) != 1 || !public["perflab"] {
		t.Fatalf("public labs = %v, want only visible perflab", public)
	}

	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/labs/hiddenlab", nil))
	assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", "lab_not_found", "Lab not found")

	adminReq := httptest.NewRequest(http.MethodGet, "/api/admin/labs", nil)
	adminReq.Header.Set("Authorization", "Bearer secret")
	all := listIDs(t, adminReq)
	visible, ok := all["hiddenlab"]
	if len(all) != 2 || !all["perflab"] || !ok || visible {
		t.Fatalf("admin labs = %v, want perflab visible and hiddenlab hidden", all)
	}
}

func TestRouterAdminGetsFullLabManifest(t *testing.T) {
	repo := newHTTPFakeLabRepository()
	repo.seed(t, perflabTOML(false, hiddenSchedule))
	router := NewRouter(WithLabsService(labsvc.NewService(repo)), WithAdminToken("secret"))

	rr := serveAdmin(router, http.MethodGet, "/api/admin/labs/perflab", nil)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	var payload labsvc.LabManifest
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if payload.ID != "perflab" || len(payload.Manifest.Problems) != 2 {
		t.Fatalf("manifest = %+v, want perflab with 2 problems", payload)
	}
	if got := payload.Manifest.Problems[0].Eval.Image; got != "labkit-perf-p1:2026" {
		t.Fatalf("p1 eval image = %q, want the admin view to include it", got)
	}
	if upper := regexp.MustCompile(`"[A-Z][A-Za-z]*":`).FindString(rr.Body.String()); upper != "" {
		t.Fatalf("admin manifest has Go-style key %s: %s", upper, rr.Body.String())
	}

	rr = serveAdmin(router, http.MethodGet, "/api/admin/labs/missing", nil)
	assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", "lab_not_found", "Lab not found")
}

func TestRouterUpdateLabRejectsUnsafeChanges(t *testing.T) {
	for _, tc := range []struct {
		name        string
		path        string
		doc         string
		submitted   string
		wantCode    string
		wantMessage string
	}{
		{
			name:        "structural change to a submitted problem",
			path:        "/api/admin/labs/perflab",
			doc:         perflabStructuralTOML(openSchedule),
			submitted:   "p1",
			wantCode:    "structural_update_rejected",
			wantMessage: `structural lab update rejected: problem "p1": submit.max_size changed`,
		},
		{
			name:        "lab id mismatch",
			path:        "/api/admin/labs/other",
			doc:         perflabTOML(false, openSchedule),
			wantCode:    "structural_update_rejected",
			wantMessage: `structural lab update rejected: lab.id "perflab" does not match "other"`,
		},
		{
			name:        "remove problem with submissions",
			path:        "/api/admin/labs/perflab",
			doc:         perflabOnlyP1TOML(openSchedule),
			submitted:   "p2",
			wantCode:    "problem_has_submissions",
			wantMessage: `problem has submissions: "p2"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newHTTPFakeLabRepository()
			repo.seed(t, perflabTOML(false, openSchedule))
			if tc.submitted != "" {
				repo.withSubmissions["perflab/"+tc.submitted] = true
			}
			_, before := storedLab(t, perflabTOML(false, openSchedule))
			router := NewRouter(WithLabsService(labsvc.NewService(repo)), WithAdminToken("secret"))

			rr := serveAdmin(router, http.MethodPut, tc.path, strings.NewReader(tc.doc))

			assertStructuredErrorResponse(t, rr, http.StatusConflict, "", tc.wantCode, tc.wantMessage)
			after := repo.problems["perflab"]
			if len(after) != len(before) {
				t.Fatalf("problems after rejected update = %d, want %d", len(after), len(before))
			}
			for i := range after {
				if !bytes.Equal(after[i].Manifest, before[i].Manifest) {
					t.Fatalf("problem %q changed by a rejected update", after[i].ID)
				}
			}
		})
	}
}

func TestRouterUpdateLabRemovesProblemWithoutSubmissions(t *testing.T) {
	repo := newHTTPFakeLabRepository()
	repo.seed(t, perflabTOML(false, openSchedule))
	router := NewRouter(WithLabsService(labsvc.NewService(repo)), WithAdminToken("secret"))

	rr := serveAdmin(router, http.MethodPut, "/api/admin/labs/perflab", strings.NewReader(perflabOnlyP1TOML(openSchedule)))

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	var lab labsvc.Lab
	if err := json.Unmarshal(rr.Body.Bytes(), &lab); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if len(lab.Problems) != 1 || lab.Problems[0].ID != "p1" {
		t.Fatalf("problems = %+v, want only p1", lab.Problems)
	}
}

func newRecordingRouter(recorder *routeRecorder, sessions *fakeBrowserSessions) *Router {
	return NewRouter(
		WithAdminToken("secret"),
		WithBrowserSessions(sessions),
		WithLabsService(recorder),
		WithLeaderboardService(recorder),
		WithSubmissionsService(recorder),
		WithPersonalService(recorder),
		WithAdminService(recorder),
		WithGradeService(recorder),
	)
}

// setAnySignature adds well-formed CLI signature headers. Only services that
// accept any signature (routeRecorder) authenticate them.
func setAnySignature(req *http.Request) {
	req.Header.Set("X-LabKit-Key-Fingerprint", "SHA256:route-test")
	req.Header.Set("X-LabKit-Timestamp", time.Now().UTC().Format(time.RFC3339Nano))
	req.Header.Set("X-LabKit-Nonce", "nonce-route-test")
	req.Header.Set("X-LabKit-Signature", base64.StdEncoding.EncodeToString([]byte("signature")))
}

// standingsRecorder is a LeaderboardService that serves fixed standings.
type standingsRecorder struct {
	standings []boardsvc.Standing
	calls     []string
}

func (s *standingsRecorder) GetBoard(context.Context, submissionsvc.ProblemRef, string, int64) (boardsvc.Board, error) {
	panic("unexpected GetBoard call")
}

func (s *standingsRecorder) Standings(_ context.Context, labID string, viewerUserID int64) ([]boardsvc.Standing, error) {
	s.calls = append(s.calls, labID+" viewer="+itoa(viewerUserID))
	return s.standings, nil
}

// routeRecorder implements every service the router takes and records the
// ids each call received. Authenticate accepts any signature as user 7.
type routeRecorder struct {
	calls []string
}

func (r *routeRecorder) add(call string) { r.calls = append(r.calls, call) }

func refString(ref submissionsvc.ProblemRef) string { return ref.LabID + "/" + ref.ProblemID }

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

// LabsService.

func (r *routeRecorder) RegisterLab(context.Context, []byte) (labsvc.Lab, error) {
	r.add("RegisterLab")
	return labsvc.Lab{}, nil
}

func (r *routeRecorder) UpdateLab(_ context.Context, id string, _ []byte) (labsvc.Lab, error) {
	r.add("UpdateLab " + id)
	return labsvc.Lab{}, nil
}

func (r *routeRecorder) ListPublicLabs(context.Context) ([]labsvc.Lab, error) {
	r.add("ListPublicLabs")
	return nil, nil
}

func (r *routeRecorder) ListAllLabs(context.Context) ([]labsvc.Lab, error) {
	r.add("ListAllLabs")
	return nil, nil
}

func (r *routeRecorder) GetPublicLab(_ context.Context, id string) (labsvc.Lab, error) {
	r.add("GetPublicLab " + id)
	return labsvc.Lab{ID: id}, nil
}

func (r *routeRecorder) GetLabManifest(_ context.Context, id string) (labsvc.LabManifest, error) {
	r.add("GetLabManifest " + id)
	return labsvc.LabManifest{ID: id}, nil
}

// LeaderboardService.

func (r *routeRecorder) GetBoard(_ context.Context, ref submissionsvc.ProblemRef, _ string, viewerUserID int64) (boardsvc.Board, error) {
	r.add("GetBoard " + refString(ref) + " viewer=" + itoa(viewerUserID))
	return boardsvc.Board{}, nil
}

func (r *routeRecorder) Standings(_ context.Context, labID string, viewerUserID int64) ([]boardsvc.Standing, error) {
	r.add("Standings " + labID + " viewer=" + itoa(viewerUserID))
	return nil, nil
}

// SubmissionsService.

func (r *routeRecorder) Intake(_ context.Context, in submissionsvc.SubmitInput) (submissionsvc.Submission, error) {
	r.add("Intake " + in.LabID + "/" + in.ProblemID)
	return submissionsvc.Submission{}, nil
}

func (r *routeRecorder) IntakeFromSession(_ context.Context, in submissionsvc.SessionSubmitInput) (submissionsvc.Submission, error) {
	r.add("IntakeFromSession " + in.LabID + "/" + in.ProblemID)
	return submissionsvc.Submission{}, nil
}

func (r *routeRecorder) GetSubmitPrecheck(_ context.Context, _ int64, ref submissionsvc.ProblemRef) (submissionsvc.SubmitPrecheck, error) {
	r.add("GetSubmitPrecheck " + refString(ref))
	return submissionsvc.SubmitPrecheck{}, nil
}

// PersonalService.

func (r *routeRecorder) Authenticate(context.Context, personal.AuthInput) (personal.AuthenticatedUser, error) {
	return personal.AuthenticatedUser{UserID: 7, KeyID: 11}, nil
}

func (r *routeRecorder) GetProfile(context.Context, int64) (personal.UserProfile, error) {
	r.add("GetProfile")
	return personal.UserProfile{}, nil
}

func (r *routeRecorder) UpdateUserProfile(context.Context, int64, string) (personal.UserProfile, error) {
	r.add("UpdateUserProfile")
	return personal.UserProfile{}, nil
}

func (r *routeRecorder) ListSubmissionHistory(_ context.Context, _ int64, ref submissionsvc.ProblemRef) (personal.HistoryResponse, error) {
	r.add("ListSubmissionHistory " + refString(ref))
	return personal.HistoryResponse{}, nil
}

func (r *routeRecorder) GetSubmissionDetail(_ context.Context, _ int64, ref submissionsvc.ProblemRef, id uuid.UUID) (personal.SubmissionDetail, error) {
	r.add("GetSubmissionDetail " + refString(ref) + " " + id.String())
	return personal.SubmissionDetail{}, nil
}

func (r *routeRecorder) UpdateTrack(_ context.Context, _ int64, ref submissionsvc.ProblemRef, track string) (personal.TrackChoice, error) {
	r.add("UpdateTrack " + refString(ref) + " " + track)
	return personal.TrackChoice{}, nil
}

func (r *routeRecorder) ListKeys(context.Context, int64) ([]personal.Key, error) {
	r.add("ListKeys")
	return nil, nil
}

func (r *routeRecorder) RevokeKey(context.Context, int64, int64) error {
	r.add("RevokeKey")
	return nil
}

// AdminService.

func (r *routeRecorder) ExportRanking(_ context.Context, ref submissionsvc.ProblemRef) (adminsvc.ExportRankingResult, error) {
	r.add("ExportRanking " + refString(ref))
	return adminsvc.ExportRankingResult{}, nil
}

func (r *routeRecorder) Reevaluate(_ context.Context, ref submissionsvc.ProblemRef) (adminsvc.ReevaluateResult, error) {
	r.add("Reevaluate " + refString(ref))
	return adminsvc.ReevaluateResult{}, nil
}

func (r *routeRecorder) QueueStatus(_ context.Context, ref submissionsvc.ProblemRef) (adminsvc.QueueStatus, error) {
	r.add("QueueStatus " + refString(ref))
	return adminsvc.QueueStatus{}, nil
}

func (r *routeRecorder) ResetQuota(_ context.Context, ref submissionsvc.ProblemRef) (adminsvc.ResetQuotaResult, error) {
	r.add("ResetQuota " + refString(ref))
	return adminsvc.ResetQuotaResult{}, nil
}

func (r *routeRecorder) AdjustBonusQuota(_ context.Context, ref submissionsvc.ProblemRef, delta int, _ bool) (adminsvc.AdjustBonusQuotaResult, error) {
	r.add("AdjustBonusQuota " + refString(ref) + " delta=" + itoa(int64(delta)))
	return adminsvc.AdjustBonusQuotaResult{}, nil
}

func (r *routeRecorder) ResetBonusQuota(_ context.Context, ref submissionsvc.ProblemRef, _ bool) (adminsvc.AdjustBonusQuotaResult, error) {
	r.add("ResetBonusQuota " + refString(ref))
	return adminsvc.AdjustBonusQuotaResult{}, nil
}

// GradeService.

func (r *routeRecorder) GetGrade(_ context.Context, labID, studentID string) (gradesvc.Grade, error) {
	r.add("GetGrade " + labID + " student=" + studentID)
	return gradesvc.Grade{}, nil
}

func (r *routeRecorder) ListGrades(_ context.Context, studentID string) ([]gradesvc.Grade, error) {
	r.add("ListGrades student=" + studentID)
	return nil, nil
}

func (r *routeRecorder) ImportGrades(_ context.Context, labID string, _ io.Reader) (gradesvc.ImportGradesResult, error) {
	r.add("ImportGrades " + labID)
	return gradesvc.ImportGradesResult{}, nil
}

func (r *routeRecorder) PublishGrades(_ context.Context, labID string) (gradesvc.PublishGradesResult, error) {
	r.add("PublishGrades " + labID)
	return gradesvc.PublishGradesResult{}, nil
}

func (r *routeRecorder) DeleteGrades(_ context.Context, labID string) (gradesvc.DeleteGradesResult, error) {
	r.add("DeleteGrades " + labID)
	return gradesvc.DeleteGradesResult{}, nil
}

func (r *routeRecorder) GradeStatus(_ context.Context, labID string) (gradesvc.GradeStatusResult, error) {
	r.add("GradeStatus " + labID)
	return gradesvc.GradeStatusResult{}, nil
}
