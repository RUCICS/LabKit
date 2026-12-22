package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	adminsvc "labkit.local/apps/api/internal/service/admin"
	submissionsvc "labkit.local/apps/api/internal/service/submissions"
)

func serveAdmin(router *Router, method, target string, body io.Reader) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(method, target, body)
	req.Header.Set("Authorization", "Bearer secret")
	router.ServeHTTP(rr, req)
	return rr
}

func TestAdminRoutesExportRankingAsCSV(t *testing.T) {
	svc := &fakeAdminService{
		export: adminsvc.ExportRankingResult{
			LabID:     "perflab",
			ProblemID: "p1",
			Filename:  "perflab-p1-ranking.csv",
			Columns:   []string{"student_id", "rank", "nickname", "track", "late", "submitted_at", "throughput", "latency"},
			Rows: []adminsvc.ExportRankingRow{
				{StudentID: "20260001", Rank: 1, Nickname: "Ada", Track: "throughput", SubmittedAt: time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC), Scores: []string{"120", "31"}},
				{StudentID: "20260002", Nickname: "Bob", Track: "latency", Late: true, SubmittedAt: time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC), Scores: []string{"90", "44"}},
			},
		},
	}
	router := NewRouter(WithAdminToken("secret"), WithAdminService(svc))

	rr := serveAdmin(router, http.MethodGet, "/api/admin/labs/perflab/problems/p1/ranking.csv", nil)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	if got := rr.Header().Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Fatalf("content type = %q, want %q", got, "text/csv; charset=utf-8")
	}
	if got := rr.Header().Get("Content-Disposition"); !strings.Contains(got, `attachment; filename="perflab-p1-ranking.csv"`) {
		t.Fatalf("content disposition = %q, want attachment filename", got)
	}
	want := "student_id,rank,nickname,track,late,submitted_at,throughput,latency\n20260001,1,Ada,throughput,false,2026-12-20T08:00:00Z,120,31\n20260002,,Bob,latency,true,2026-12-24T08:00:00Z,90,44\n"
	if got := rr.Body.String(); got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
	svc.assertCalled(t, "ExportRanking", "perflab", "p1")
}

func TestAdminRoutesReevaluateAndQueueStatus(t *testing.T) {
	svc := &fakeAdminService{
		reeval: adminsvc.ReevaluateResult{LabID: "perflab", ProblemID: "p2", JobsCreated: 2},
		queue: adminsvc.QueueStatus{
			LabID:     "perflab",
			ProblemID: "p2",
			Jobs: []adminsvc.QueueJob{
				{ID: "job-1", SubmissionID: "sub-1", UserID: 7, Status: "running", Attempts: 1, CreatedAt: time.Now().UTC()},
				{ID: "job-2", SubmissionID: "sub-2", UserID: 8, Status: "queued", Attempts: 0, CreatedAt: time.Now().UTC()},
			},
		},
	}
	router := NewRouter(WithAdminToken("secret"), WithAdminService(svc))

	reevalRR := serveAdmin(router, http.MethodPost, "/api/admin/labs/perflab/problems/p2/reeval", nil)

	if reevalRR.Code != http.StatusAccepted {
		t.Fatalf("reeval status = %d, want %d body=%s", reevalRR.Code, http.StatusAccepted, reevalRR.Body.String())
	}
	var reevalPayload adminsvc.ReevaluateResult
	if err := json.Unmarshal(reevalRR.Body.Bytes(), &reevalPayload); err != nil {
		t.Fatalf("unmarshal reeval response: %v", err)
	}
	if reevalPayload.JobsCreated != 2 {
		t.Fatalf("jobs_created = %d, want 2", reevalPayload.JobsCreated)
	}
	svc.assertCalled(t, "Reevaluate", "perflab", "p2")

	queueRR := serveAdmin(router, http.MethodGet, "/api/admin/labs/perflab/problems/p2/queue", nil)

	if queueRR.Code != http.StatusOK {
		t.Fatalf("queue status = %d, want %d body=%s", queueRR.Code, http.StatusOK, queueRR.Body.String())
	}
	var queuePayload adminsvc.QueueStatus
	if err := json.Unmarshal(queueRR.Body.Bytes(), &queuePayload); err != nil {
		t.Fatalf("unmarshal queue response: %v", err)
	}
	if len(queuePayload.Jobs) != 2 {
		t.Fatalf("len(jobs) = %d, want 2", len(queuePayload.Jobs))
	}
	svc.assertCalled(t, "QueueStatus", "perflab", "p2")
}

func TestAdminRoutesRejectMissingAuth(t *testing.T) {
	svc := &fakeAdminService{}
	router := NewRouter(WithAdminToken("secret"), WithAdminService(svc))

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/labs/perflab/problems/p1/ranking.csv", nil)

	router.ServeHTTP(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusUnauthorized, "", "unauthorized", "Unauthorized")
	if len(svc.calls) != 0 {
		t.Fatalf("service calls = %v, want none", svc.calls)
	}
}

func TestAdminHandlerResetQuota(t *testing.T) {
	svc := &fakeAdminService{resetQuota: adminsvc.ResetQuotaResult{RowsAffected: 3}}
	router := NewRouter(WithAdminToken("secret"), WithAdminService(svc))

	rr := serveAdmin(router, http.MethodPost, "/api/admin/labs/perflab/problems/p1/quota/reset", nil)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	var payload adminsvc.ResetQuotaResult
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if payload.RowsAffected != 3 {
		t.Fatalf("rows_affected = %d, want 3", payload.RowsAffected)
	}
	svc.assertCalled(t, "ResetQuota", "perflab", "p1")
}

func TestAdminHandlerAdjustsAndResetsBonusQuota(t *testing.T) {
	svc := &fakeAdminService{bonusResult: adminsvc.AdjustBonusQuotaResult{LabID: "perflab", ProblemID: "p2", UsersAffected: 4}}
	router := NewRouter(WithAdminToken("secret"), WithAdminService(svc))

	rr := serveAdmin(router, http.MethodPost, "/api/admin/labs/perflab/problems/p2/quota/bonus", strings.NewReader(`{"delta":2,"dry_run":true}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("adjust status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	svc.assertCalled(t, "AdjustBonusQuota", "perflab", "p2")
	if svc.bonusDelta != 2 || !svc.bonusDryRun {
		t.Fatalf("delta = %d dry_run = %v, want 2 true", svc.bonusDelta, svc.bonusDryRun)
	}

	rr = serveAdmin(router, http.MethodPost, "/api/admin/labs/perflab/problems/p2/quota/bonus", strings.NewReader(`{"delta":0}`))
	assertStructuredErrorResponse(t, rr, http.StatusBadRequest, "", "invalid_delta", "delta must be non-zero")

	rr = serveAdmin(router, http.MethodPost, "/api/admin/labs/perflab/problems/p2/quota/bonus/reset", strings.NewReader(`{}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("reset status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	svc.assertCalled(t, "ResetBonusQuota", "perflab", "p2")
}

func TestAdminHandlerMapsLabAndProblemNotFound(t *testing.T) {
	for _, tc := range []struct {
		err         error
		wantCode    string
		wantMessage string
	}{
		{err: adminsvc.ErrLabNotFound, wantCode: "lab_not_found", wantMessage: "Lab not found"},
		{err: adminsvc.ErrProblemNotFound, wantCode: "problem_not_found", wantMessage: "Problem not found"},
	} {
		t.Run(tc.wantCode, func(t *testing.T) {
			router := NewRouter(WithAdminToken("secret"), WithAdminService(&fakeAdminService{err: tc.err}))

			rr := serveAdmin(router, http.MethodGet, "/api/admin/labs/perflab/problems/p9/queue", nil)

			assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", tc.wantCode, tc.wantMessage)
		})
	}
}

// fakeAdminService records each call as "Method lab/problem".
type fakeAdminService struct {
	export      adminsvc.ExportRankingResult
	reeval      adminsvc.ReevaluateResult
	queue       adminsvc.QueueStatus
	resetQuota  adminsvc.ResetQuotaResult
	bonusResult adminsvc.AdjustBonusQuotaResult
	err         error

	calls       []string
	bonusDelta  int
	bonusDryRun bool
}

func (f *fakeAdminService) record(method string, ref submissionsvc.ProblemRef) {
	f.calls = append(f.calls, method+" "+ref.LabID+"/"+ref.ProblemID)
}

func (f *fakeAdminService) assertCalled(t *testing.T, method, lab, problem string) {
	t.Helper()
	want := method + " " + lab + "/" + problem
	if len(f.calls) == 0 || f.calls[len(f.calls)-1] != want {
		t.Fatalf("calls = %v, want last %q", f.calls, want)
	}
}

func (f *fakeAdminService) ExportRanking(_ context.Context, ref submissionsvc.ProblemRef) (adminsvc.ExportRankingResult, error) {
	f.record("ExportRanking", ref)
	return f.export, f.err
}

func (f *fakeAdminService) Reevaluate(_ context.Context, ref submissionsvc.ProblemRef) (adminsvc.ReevaluateResult, error) {
	f.record("Reevaluate", ref)
	return f.reeval, f.err
}

func (f *fakeAdminService) QueueStatus(_ context.Context, ref submissionsvc.ProblemRef) (adminsvc.QueueStatus, error) {
	f.record("QueueStatus", ref)
	return f.queue, f.err
}

func (f *fakeAdminService) ResetQuota(_ context.Context, ref submissionsvc.ProblemRef) (adminsvc.ResetQuotaResult, error) {
	f.record("ResetQuota", ref)
	return f.resetQuota, f.err
}

func (f *fakeAdminService) AdjustBonusQuota(_ context.Context, ref submissionsvc.ProblemRef, delta int, dryRun bool) (adminsvc.AdjustBonusQuotaResult, error) {
	f.record("AdjustBonusQuota", ref)
	f.bonusDelta = delta
	f.bonusDryRun = dryRun
	return f.bonusResult, f.err
}

func (f *fakeAdminService) ResetBonusQuota(_ context.Context, ref submissionsvc.ProblemRef, _ bool) (adminsvc.AdjustBonusQuotaResult, error) {
	f.record("ResetBonusQuota", ref)
	return f.bonusResult, f.err
}

func TestAdminHandlerResetBonusQuotaRejectsMalformedBody(t *testing.T) {
	svc := &recordingResetBonusService{}
	handler := &AdminHandler{Service: svc}
	req := httptest.NewRequest(http.MethodPost, "/api/admin/labs/perflab/problems/p1/quota/bonus/reset", strings.NewReader(`{"dry_run": tru`))
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	rr := httptest.NewRecorder()

	handler.ResetBonusQuota(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rr.Code)
	}
	if svc.calls != 0 {
		t.Fatalf("service called %d times for a malformed body", svc.calls)
	}
}

func TestAdminHandlerResetBonusQuotaAcceptsEmptyBody(t *testing.T) {
	svc := &recordingResetBonusService{}
	handler := &AdminHandler{Service: svc}
	req := httptest.NewRequest(http.MethodPost, "/api/admin/labs/perflab/problems/p1/quota/bonus/reset", http.NoBody)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	rr := httptest.NewRecorder()

	handler.ResetBonusQuota(rr, req)

	if rr.Code != http.StatusOK || svc.calls != 1 || svc.dryRun {
		t.Fatalf("status = %d, calls = %d, dryRun = %v; want 200, 1, false", rr.Code, svc.calls, svc.dryRun)
	}
}

type recordingResetBonusService struct {
	AdminService
	calls  int
	dryRun bool
}

func (s *recordingResetBonusService) ResetBonusQuota(_ context.Context, _ submissionsvc.ProblemRef, dryRun bool) (adminsvc.AdjustBonusQuotaResult, error) {
	s.calls++
	s.dryRun = dryRun
	return adminsvc.AdjustBonusQuotaResult{Reset: true, DryRun: dryRun}, nil
}
