package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	personal "labkit.local/apps/api/internal/service/personal"
	submissionsvc "labkit.local/apps/api/internal/service/submissions"

	"github.com/google/uuid"
)

func TestSubmissionsHandlerCreateSubmissionParsesMultipartRequest(t *testing.T) {
	service := &capturingSubmissionsService{
		response: submissionsvc.Submission{
			ID:          uuid.MustParse("11111111-1111-7111-8111-111111111111"),
			Status:      "queued",
			ArtifactKey: "perflab/p1/7/test.tar.gz",
			ContentHash: "hash",
		},
	}
	handler := &SubmissionsHandler{Service: service}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("files", "main.c")
	if err != nil {
		t.Fatalf("CreateFormFile(main.c): %v", err)
	}
	if _, err := part.Write([]byte("int main(void) { return 0; }\n")); err != nil {
		t.Fatalf("Write(main.c): %v", err)
	}
	part, err = writer.CreateFormFile("files", "README.md")
	if err != nil {
		t.Fatalf("CreateFormFile(README.md): %v", err)
	}
	if _, err := part.Write([]byte("# sorting\n")); err != nil {
		t.Fatalf("Write(README.md): %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(): %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/labs/perflab/problems/p1/submit", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-LabKit-Timestamp", "2026-03-31T12:00:00Z")
	req.Header.Set("X-LabKit-Nonce", "nonce-http")
	req.Header.Set("X-LabKit-Signature", base64.StdEncoding.EncodeToString([]byte("signature")))
	req.Header.Set("X-LabKit-Key-Fingerprint", "SHA256:test-fingerprint")
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")

	rr := httptest.NewRecorder()
	handler.CreateSubmission(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusCreated, rr.Body.String())
	}
	if service.input.LabID != "perflab" || service.input.ProblemID != "p1" {
		t.Fatalf("input = %s/%s, want perflab/p1", service.input.LabID, service.input.ProblemID)
	}
	if service.input.KeyFingerprint != "SHA256:test-fingerprint" {
		t.Fatalf("KeyFingerprint = %q, want test fingerprint", service.input.KeyFingerprint)
	}
	if service.input.Nonce != "nonce-http" {
		t.Fatalf("Nonce = %q, want nonce-http", service.input.Nonce)
	}
	if len(service.input.Files) != 2 {
		t.Fatalf("len(Files) = %d, want 2", len(service.input.Files))
	}
	if service.input.Files[0].Name != "main.c" {
		t.Fatalf("first file name = %q, want main.c", service.input.Files[0].Name)
	}
	if string(service.input.Files[1].Content) != "# sorting\n" {
		t.Fatalf("second file content = %q, want %q", string(service.input.Files[1].Content), "# sorting\n")
	}
}

func TestSubmissionsHandlerMapsOversizeSubmissionToBadRequest(t *testing.T) {
	handler := &SubmissionsHandler{}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/labs/perflab/problems/p1/submit", nil)

	handler.writeError(rr, req, submissionsvc.ErrSubmissionTooLarge)

	assertStructuredErrorResponse(t, rr, http.StatusBadRequest, "", "invalid_submission", submissionsvc.ErrSubmissionTooLarge.Error())
}

type capturingSubmissionsService struct {
	input        submissionsvc.SubmitInput
	intakeCalls  int
	sessionInput submissionsvc.SessionSubmitInput
	sessionCalls int
	precheckRef  submissionsvc.ProblemRef
	response     submissionsvc.Submission
	precheck     submissionsvc.SubmitPrecheck
	err          error
}

func (s *capturingSubmissionsService) Intake(_ context.Context, input submissionsvc.SubmitInput) (submissionsvc.Submission, error) {
	s.input = input
	s.intakeCalls++
	return s.response, s.err
}

func (s *capturingSubmissionsService) IntakeFromSession(_ context.Context, input submissionsvc.SessionSubmitInput) (submissionsvc.Submission, error) {
	s.sessionInput = input
	s.sessionCalls++
	return s.response, s.err
}

func (s *capturingSubmissionsService) GetSubmitPrecheck(_ context.Context, _ int64, ref submissionsvc.ProblemRef) (submissionsvc.SubmitPrecheck, error) {
	s.precheckRef = ref
	return s.precheck, s.err
}

func TestSubmissionsHandlerCreateSubmissionMapsServiceErrors(t *testing.T) {
	service := &capturingSubmissionsService{err: submissionsvc.ErrSubmissionTooLarge}
	handler := &SubmissionsHandler{Service: service}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("files", "main.c")
	if err != nil {
		t.Fatalf("CreateFormFile(main.c): %v", err)
	}
	if _, err := part.Write([]byte("int main(void) { return 0; }\n")); err != nil {
		t.Fatalf("Write(main.c): %v", err)
	}
	part, err = writer.CreateFormFile("files", "README.md")
	if err != nil {
		t.Fatalf("CreateFormFile(README.md): %v", err)
	}
	if _, err := part.Write([]byte("# sorting\n")); err != nil {
		t.Fatalf("Write(README.md): %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(): %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/labs/perflab/problems/p1/submit", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-LabKit-Timestamp", time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC).Format(time.RFC3339Nano))
	req.Header.Set("X-LabKit-Nonce", "nonce-http-error")
	req.Header.Set("X-LabKit-Signature", base64.StdEncoding.EncodeToString([]byte("signature")))
	req.Header.Set("X-LabKit-Key-Fingerprint", "SHA256:test-fingerprint")
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")

	rr := httptest.NewRecorder()
	handler.CreateSubmission(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusBadRequest, "", "invalid_submission", submissionsvc.ErrSubmissionTooLarge.Error())
}

func TestSubmissionsHandlerCreateSubmissionMapsDailyQuotaExceeded(t *testing.T) {
	service := &capturingSubmissionsService{
		err: submissionsvc.NewDailyQuotaExceededError(3, 3, mustLoadHTTPTestLocation(t, "Asia/Shanghai")),
	}
	handler := &SubmissionsHandler{Service: service}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("files", "main.c")
	if err != nil {
		t.Fatalf("CreateFormFile(main.c): %v", err)
	}
	if _, err := part.Write([]byte("int main(void) { return 0; }\n")); err != nil {
		t.Fatalf("Write(main.c): %v", err)
	}
	part, err = writer.CreateFormFile("files", "README.md")
	if err != nil {
		t.Fatalf("CreateFormFile(README.md): %v", err)
	}
	if _, err := part.Write([]byte("# sorting\n")); err != nil {
		t.Fatalf("Write(README.md): %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close(): %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/labs/perflab/problems/p1/submit", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-LabKit-Timestamp", time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC).Format(time.RFC3339Nano))
	req.Header.Set("X-LabKit-Nonce", "nonce-http-quota")
	req.Header.Set("X-LabKit-Signature", base64.StdEncoding.EncodeToString([]byte("signature")))
	req.Header.Set("X-LabKit-Key-Fingerprint", "SHA256:test-fingerprint")
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")

	rr := httptest.NewRecorder()
	handler.CreateSubmission(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusTooManyRequests, "", "daily_quota_exceeded", "Daily submission limit reached (3/3). Quota resets at 00:00 Asia/Shanghai.")
}

func TestSubmissionsHandlerReturnsSubmitPrecheck(t *testing.T) {
	service := &capturingSubmissionsService{
		precheck: submissionsvc.SubmitPrecheck{
			Quota: &submissionsvc.QuotaSummary{Daily: 3, Used: 1, Left: 2, ResetHint: "00:00 Asia/Shanghai"},
			LatestSubmission: &submissionsvc.LatestSubmissionHint{
				ContentHash: "hash-latest",
				CreatedAt:   time.Date(2026, 3, 31, 11, 0, 0, 0, time.UTC),
			},
		},
	}
	handler := &SubmissionsHandler{
		Service:  service,
		Personal: submitPrecheckPersonalService{},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab/problems/p1/submit/precheck", nil)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	req.Header.Set("X-LabKit-Key-Fingerprint", "SHA256:test-fingerprint")
	req.Header.Set("X-LabKit-Timestamp", time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC).Format(time.RFC3339Nano))
	req.Header.Set("X-LabKit-Nonce", "nonce-precheck")
	req.Header.Set("X-LabKit-Signature", base64.StdEncoding.EncodeToString([]byte("signature")))
	rr := httptest.NewRecorder()

	handler.GetSubmitPrecheck(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	var payload submissionsvc.SubmitPrecheck
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if payload.Quota == nil || payload.Quota.Left != 2 {
		t.Fatalf("quota = %#v, want left=2", payload.Quota)
	}
	if payload.LatestSubmission == nil || payload.LatestSubmission.ContentHash != "hash-latest" {
		t.Fatalf("latest submission = %#v, want hash-latest", payload.LatestSubmission)
	}
	if want := (submissionsvc.ProblemRef{LabID: "perflab", ProblemID: "p1"}); service.precheckRef != want {
		t.Fatalf("precheck ref = %+v, want %+v", service.precheckRef, want)
	}
}

func TestSubmissionsHandlerMapsSubmitPrecheckLabNotFound(t *testing.T) {
	service := &capturingSubmissionsService{err: submissionsvc.ErrLabNotFound}
	handler := &SubmissionsHandler{
		Service:  service,
		Personal: submitPrecheckPersonalService{},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/labs/missing/problems/p1/submit/precheck", nil)
	req.SetPathValue("labID", "missing")
	req.SetPathValue("problemID", "p1")
	req.Header.Set("X-LabKit-Key-Fingerprint", "SHA256:test-fingerprint")
	req.Header.Set("X-LabKit-Timestamp", time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC).Format(time.RFC3339Nano))
	req.Header.Set("X-LabKit-Nonce", "nonce-precheck-missing")
	req.Header.Set("X-LabKit-Signature", base64.StdEncoding.EncodeToString([]byte("signature")))

	rr := httptest.NewRecorder()
	handler.GetSubmitPrecheck(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", "lab_not_found", "Lab not found")
}

var _ SubmissionsService = (*capturingSubmissionsService)(nil)

func mustLoadHTTPTestLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	location, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%q) error = %v", name, err)
	}
	return location
}

type submitPrecheckPersonalService struct{}

func (submitPrecheckPersonalService) Authenticate(context.Context, personal.AuthInput) (personal.AuthenticatedUser, error) {
	return personal.AuthenticatedUser{UserID: 7, KeyID: 11}, nil
}

func (submitPrecheckPersonalService) GetProfile(context.Context, int64) (personal.UserProfile, error) {
	return personal.UserProfile{}, nil
}

func (submitPrecheckPersonalService) UpdateUserProfile(context.Context, int64, string) (personal.UserProfile, error) {
	return personal.UserProfile{}, nil
}

func (submitPrecheckPersonalService) ListSubmissionHistory(context.Context, int64, submissionsvc.ProblemRef) (personal.HistoryResponse, error) {
	return personal.HistoryResponse{}, nil
}

func (submitPrecheckPersonalService) GetSubmissionDetail(context.Context, int64, submissionsvc.ProblemRef, uuid.UUID) (personal.SubmissionDetail, error) {
	return personal.SubmissionDetail{}, nil
}

func (submitPrecheckPersonalService) UpdateTrack(context.Context, int64, submissionsvc.ProblemRef, string) (personal.TrackChoice, error) {
	return personal.TrackChoice{}, nil
}

func (submitPrecheckPersonalService) ListKeys(context.Context, int64) ([]personal.Key, error) {
	return nil, nil
}

func (submitPrecheckPersonalService) RevokeKey(context.Context, int64, int64) error {
	return nil
}

func newMultipartSubmission(t *testing.T, name, content string) (*bytes.Buffer, string) {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("files", name)
	if err != nil {
		t.Fatalf("CreateFormFile(%s): %v", name, err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	return body, writer.FormDataContentType()
}

func TestSubmissionsHandlerAcceptsBrowserSessionSubmission(t *testing.T) {
	service := &capturingSubmissionsService{response: submissionsvc.Submission{Status: "queued"}}
	handler := &SubmissionsHandler{Service: service}

	body, contentType := newMultipartSubmission(t, "kernel.c", "int main(void){return 0;}")
	req := httptest.NewRequest(http.MethodPost, "/api/labs/perflab/problems/p2/submit", body)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p2")
	req.Header.Set("Content-Type", contentType)
	req.Header.Set(webClientHeader, "web")
	req = withBrowserSession(req, webSession(7, "2026001"))
	rr := httptest.NewRecorder()

	handler.CreateSubmission(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusCreated, rr.Body.String())
	}
	if service.sessionCalls != 1 || service.intakeCalls != 0 {
		t.Fatalf("session calls = %d, signed calls = %d; want 1 and 0", service.sessionCalls, service.intakeCalls)
	}
	got := service.sessionInput
	if got.LabID != "perflab" || got.ProblemID != "p2" || got.UserID != 7 {
		t.Fatalf("session input = %+v, want perflab/p2 user 7", got)
	}
	if len(got.Files) != 1 || got.Files[0].Name != "kernel.c" || string(got.Files[0].Content) != "int main(void){return 0;}" {
		t.Fatalf("files = %+v, want kernel.c with its content", got.Files)
	}
}

func TestSubmissionsHandlerRejectsBrowserSessionSubmissionWithoutClientHeader(t *testing.T) {
	service := &capturingSubmissionsService{}
	handler := &SubmissionsHandler{Service: service}

	body, contentType := newMultipartSubmission(t, "kernel.c", "x")
	req := httptest.NewRequest(http.MethodPost, "/api/labs/perflab/problems/p2/submit", body)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p2")
	req.Header.Set("Content-Type", contentType)
	req = withBrowserSession(req, webSession(7, "2026001"))
	rr := httptest.NewRecorder()

	handler.CreateSubmission(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusForbidden, "", "missing_client_header", webClientHeader+" header is required for browser-session writes")
	if service.sessionCalls != 0 || service.intakeCalls != 0 {
		t.Fatalf("service was called (session %d, signed %d); want no calls", service.sessionCalls, service.intakeCalls)
	}
}

func TestSubmissionsHandlerMapsProblemErrors(t *testing.T) {
	for _, tc := range []struct {
		err         error
		wantStatus  int
		wantCode    string
		wantMessage string
	}{
		{err: submissionsvc.ErrProblemNotFound, wantStatus: http.StatusNotFound, wantCode: "problem_not_found", wantMessage: "Problem not found"},
		{err: submissionsvc.ErrProblemClosed, wantStatus: http.StatusConflict, wantCode: "problem_closed", wantMessage: "Problem is not open for submissions"},
	} {
		t.Run(tc.wantCode, func(t *testing.T) {
			service := &capturingSubmissionsService{err: tc.err}
			handler := &SubmissionsHandler{Service: service}

			body, contentType := newMultipartSubmission(t, "kernel.c", "x")
			req := httptest.NewRequest(http.MethodPost, "/api/labs/perflab/problems/p1/submit", body)
			req.SetPathValue("labID", "perflab")
			req.SetPathValue("problemID", "p1")
			req.Header.Set("Content-Type", contentType)
			req.Header.Set(webClientHeader, "web")
			req = withBrowserSession(req, webSession(7, "2026001"))
			rr := httptest.NewRecorder()

			handler.CreateSubmission(rr, req)

			assertStructuredErrorResponse(t, rr, tc.wantStatus, "", tc.wantCode, tc.wantMessage)
		})
	}
}
