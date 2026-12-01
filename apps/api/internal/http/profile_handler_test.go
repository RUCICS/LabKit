package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	personal "labkit.local/apps/api/internal/service/personal"
	"labkit.local/packages/go/auth"
	"labkit.local/packages/go/db/sqlc"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/crypto/ssh"
	queuesvc "labkit.local/apps/api/internal/service/queue"
)

func TestHistoryHandlerListsSubmissionHistory(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	svc.SetNow(func() time.Time { return time.Date(2026, 3, 31, 13, 30, 0, 0, time.UTC) })
	handler := &HistoryHandler{Service: svc}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab/problems/p1/history", nil)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	repo.signRequest(t, req, "/api/labs/perflab/problems/p1/history", nil, "nonce-history", 11)

	handler.ListHistory(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}

	var payload struct {
		Submissions []personal.HistoryItem `json:"submissions"`
		Quota       map[string]any         `json:"quota"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if len(payload.Submissions) != 2 {
		t.Fatalf("len(submissions) = %d, want 2", len(payload.Submissions))
	}
	if payload.Submissions[0].ID != uuid.MustParse("22222222-2222-7222-8222-222222222222") {
		t.Fatalf("first submission id = %v, want %v", payload.Submissions[0].ID, uuid.MustParse("22222222-2222-7222-8222-222222222222"))
	}
	if payload.Submissions[0].Status != "queued" {
		t.Fatalf("first submission status = %q, want %q", payload.Submissions[0].Status, "queued")
	}
	if len(payload.Submissions[0].Scores) != 0 {
		t.Fatalf("queued submission scores = %#v, want none", payload.Submissions[0].Scores)
	}
	if len(payload.Submissions[1].Scores) != 2 {
		t.Fatalf("scored submission scores = %#v, want 2 entries", payload.Submissions[1].Scores)
	}
	if payload.Quota == nil {
		t.Fatal("quota = nil, want summary")
	}
	if payload.Quota["left"] != float64(1) {
		t.Fatalf("quota.left = %#v, want 1", payload.Quota["left"])
	}
}

func TestHistoryHandlerListsSubmissionHistoryFromBrowserSession(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	svc.SetNow(func() time.Time { return time.Date(2026, 3, 31, 13, 30, 0, 0, time.UTC) })
	handler := &HistoryHandler{Service: svc}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab/problems/p1/history", nil)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	req = withBrowserSession(req, deviceSession(7, 12))

	handler.ListHistory(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}

	var payload struct {
		Submissions []personal.HistoryItem `json:"submissions"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if len(payload.Submissions) != 2 {
		t.Fatalf("len(submissions) = %d, want 2", len(payload.Submissions))
	}
}

func TestHistoryHandlerFetchesSubmissionDetailWithScores(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	svc.SetNow(func() time.Time { return time.Date(2026, 3, 31, 13, 30, 0, 0, time.UTC) })
	handler := &HistoryHandler{Service: svc}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab/problems/p1/submissions/11111111-1111-7111-8111-111111111111", nil)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	req.SetPathValue("submissionID", "11111111-1111-7111-8111-111111111111")
	repo.signRequest(t, req, "/api/labs/perflab/problems/p1/submissions/11111111-1111-7111-8111-111111111111", nil, "nonce-detail", 11)

	handler.GetSubmissionDetail(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}

	var payload personal.SubmissionDetail
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if payload.ID != uuid.MustParse("11111111-1111-7111-8111-111111111111") {
		t.Fatalf("submission id = %v, want %v", payload.ID, uuid.MustParse("11111111-1111-7111-8111-111111111111"))
	}
	if len(payload.Scores) != 2 {
		t.Fatalf("len(scores) = %d, want 2", len(payload.Scores))
	}
	if payload.Scores[0].MetricID != "latency" {
		t.Fatalf("first score metric = %q, want %q", payload.Scores[0].MetricID, "latency")
	}
	if payload.Quota == nil || payload.Quota.Left != 1 {
		t.Fatalf("quota = %#v, want left=1", payload.Quota)
	}
}

func TestHistoryHandlerReturnsSubmissionDetailFieldsForWaitFlow(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &HistoryHandler{Service: svc}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab/problems/p1/submissions/11111111-1111-7111-8111-111111111111", nil)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	req.SetPathValue("submissionID", "11111111-1111-7111-8111-111111111111")
	repo.signRequest(t, req, "/api/labs/perflab/problems/p1/submissions/11111111-1111-7111-8111-111111111111", nil, "nonce-detail-fields", 11)

	handler.GetSubmissionDetail(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	wantStringField(t, payload, "id", "11111111-1111-7111-8111-111111111111")
	wantStringField(t, payload, "status", "done")
	wantStringField(t, payload, "verdict", "scored")
	wantStringField(t, payload, "message", "all good")
	wantStringField(t, payload, "lab_id", "perflab")
	wantStringField(t, payload, "problem_id", "p1")
	wantNumberField(t, payload, "key_id", 11)
	wantStringField(t, payload, "artifact_key", "perflab/p1/7/a.tar.gz")
	wantStringField(t, payload, "content_hash", "hash-a")

	detail, ok := payload["detail"].(map[string]any)
	if !ok {
		t.Fatalf("detail = %#v, want object", payload["detail"])
	}
	if detail["format"] != "markdown" {
		t.Fatalf("detail.format = %#v, want %q", detail["format"], "markdown")
	}
	if detail["content"] != "great" {
		t.Fatalf("detail.content = %#v, want %q", detail["content"], "great")
	}

	scores, ok := payload["scores"].([]any)
	if !ok {
		t.Fatalf("scores = %#v, want array", payload["scores"])
	}
	if len(scores) != 2 {
		t.Fatalf("len(scores) = %d, want 2", len(scores))
	}
	firstScore, ok := scores[0].(map[string]any)
	if !ok {
		t.Fatalf("scores[0] = %#v, want object", scores[0])
	}
	if firstScore["metric_id"] != "latency" {
		t.Fatalf("scores[0].metric_id = %#v, want %q", firstScore["metric_id"], "latency")
	}

	finishedAt, ok := payload["finished_at"].(string)
	if !ok || finishedAt == "" {
		t.Fatalf("finished_at = %#v, want non-empty string", payload["finished_at"])
	}
}

func TestHistoryHandlerRejectsOtherUsersSubmissionDetail(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &HistoryHandler{Service: svc}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab/problems/p1/submissions/33333333-3333-7333-8333-333333333333", nil)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	req.SetPathValue("submissionID", "33333333-3333-7333-8333-333333333333")
	repo.signRequest(t, req, "/api/labs/perflab/problems/p1/submissions/33333333-3333-7333-8333-333333333333", nil, "nonce-other-detail", 11)

	handler.GetSubmissionDetail(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", "submission_not_found", "Submission not found")
}

func TestHistoryHandlerRejectsSubmissionDetailFromAnotherProblem(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &HistoryHandler{Service: svc}

	// Submission 4444… is the user's own, but on p2.
	path := "/api/labs/perflab/problems/p1/submissions/44444444-4444-7444-8444-444444444444"
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	req.SetPathValue("submissionID", "44444444-4444-7444-8444-444444444444")
	repo.signRequest(t, req, path, nil, "nonce-cross-problem-detail", 11)

	handler.GetSubmissionDetail(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", "submission_not_found", "Submission not found")
}

func TestHistoryHandlerReturnsProblemNotFoundForUnknownProblem(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &HistoryHandler{Service: svc}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab/problems/p9/history", nil)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p9")
	req = withBrowserSession(req, deviceSession(7, 12))

	handler.ListHistory(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", "problem_not_found", "Problem not found")
}

func TestProfileHandlerReturnsProfile(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &ProfileHandler{Service: svc}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/profile", nil)
	repo.signRequest(t, req, "/api/profile", nil, "nonce-profile-get", 11)

	handler.GetProfile(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	var payload personal.UserProfile
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if payload.UserID != 7 {
		t.Fatalf("user id = %d, want %d", payload.UserID, 7)
	}
	if payload.Nickname == "" {
		t.Fatalf("nickname = %q, want non-empty", payload.Nickname)
	}
	if len(payload.Keys) == 0 {
		t.Fatalf("keys = %#v, want at least one key", payload.Keys)
	}
}

func TestProfileHandlerUpdatesProfileNickname(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &ProfileHandler{Service: svc}

	body := []byte(`{"nickname":"New Nick"}`)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/profile", bytes.NewReader(body))
	repo.signRequest(t, req, "/api/profile", body, "nonce-profile-put", 11)

	handler.UpdateProfile(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	var payload personal.UserProfile
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if payload.Nickname != "New Nick" {
		t.Fatalf("nickname = %q, want %q", payload.Nickname, "New Nick")
	}
}

func TestProfileHandlerRejectsTrackUpdateWhenPickDisabled(t *testing.T) {
	repo := newPersonalTestRepo(t, false)
	svc := newQueuedPersonalService(repo)
	handler := &ProfileHandler{Service: svc}

	body := bytes.NewBufferString(`{"track":"throughput"}`)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/labs/perflab/problems/p1/track", body)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	repo.signRequest(t, req, "/api/labs/perflab/problems/p1/track", []byte(`{"track":"throughput"}`), "nonce-track-disabled", 11)

	handler.UpdateTrack(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusBadRequest, "", "track_not_allowed", "Track selection is disabled")
}

func TestProfileHandlerUpdatesTrackWhenPickEnabled(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &ProfileHandler{Service: svc}

	body := bytes.NewBufferString(`{"track":"latency"}`)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/labs/perflab/problems/p1/track", body)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	repo.signRequest(t, req, "/api/labs/perflab/problems/p1/track", []byte(`{"track":"latency"}`), "nonce-track-enabled", 11)

	handler.UpdateTrack(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}

	var payload personal.TrackChoice
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if payload.LabID != "perflab" || payload.ProblemID != "p1" || payload.Track != "latency" {
		t.Fatalf("track choice = %+v, want perflab/p1 latency", payload)
	}
	if got := repo.profiles["perflab/p1"][7].Track.String; got != "latency" {
		t.Fatalf("stored p1 track = %q, want latency", got)
	}
	if _, ok := repo.profiles["perflab/p2"][7]; ok {
		t.Fatal("p2 profile was written, want only p1")
	}
}

func TestKeysHandlerListsAndRevokesKeys(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &KeysHandler{Service: svc}

	listRR := httptest.NewRecorder()
	listReq := httptest.NewRequest(http.MethodGet, "/api/keys", nil)
	repo.signRequest(t, listReq, "/api/keys", nil, "nonce-keys-list", 11)
	handler.ListKeys(listRR, listReq)

	if listRR.Code != http.StatusOK {
		t.Fatalf("list status = %d, want %d body=%s", listRR.Code, http.StatusOK, listRR.Body.String())
	}

	var listPayload struct {
		Keys []personal.Key `json:"keys"`
	}
	if err := json.Unmarshal(listRR.Body.Bytes(), &listPayload); err != nil {
		t.Fatalf("unmarshal list response: %v", err)
	}
	if len(listPayload.Keys) != 2 {
		t.Fatalf("len(keys) = %d, want 2", len(listPayload.Keys))
	}

	deleteRR := httptest.NewRecorder()
	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/keys/11", nil)
	deleteReq.SetPathValue("keyID", "11")
	repo.signRequest(t, deleteReq, "/api/keys/11", nil, "nonce-keys-delete", 11)
	handler.RevokeKey(deleteRR, deleteReq)

	if deleteRR.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want %d body=%s", deleteRR.Code, http.StatusNoContent, deleteRR.Body.String())
	}

	row, ok := repo.keys[11]
	if !ok {
		t.Fatal("revoked key row removed, want soft delete")
	}
	if !row.RevokedAt.Valid {
		t.Fatalf("revoked_at = %#v, want valid timestamp", row.RevokedAt)
	}

	listRR = httptest.NewRecorder()
	listReq = httptest.NewRequest(http.MethodGet, "/api/keys", nil)
	listReq = withBrowserSession(listReq, deviceSession(7, 12))
	handler.ListKeys(listRR, listReq)

	if listRR.Code != http.StatusOK {
		t.Fatalf("list-after-revoke status = %d, want %d body=%s", listRR.Code, http.StatusOK, listRR.Body.String())
	}
	if err := json.Unmarshal(listRR.Body.Bytes(), &listPayload); err != nil {
		t.Fatalf("unmarshal list-after-revoke response: %v", err)
	}
	if len(listPayload.Keys) != 1 {
		t.Fatalf("len(keys after revoke) = %d, want 1", len(listPayload.Keys))
	}
	if listPayload.Keys[0].ID != 12 {
		t.Fatalf("remaining key id = %d, want 12", listPayload.Keys[0].ID)
	}

	unauthRR := httptest.NewRecorder()
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/keys", nil)
	repo.signRequest(t, unauthReq, "/api/keys", nil, "nonce-keys-list-revoked", 11)
	handler.ListKeys(unauthRR, unauthReq)

	assertStructuredErrorResponse(t, unauthRR, http.StatusUnauthorized, "", "unauthorized", "Unauthorized")
}

func TestKeysHandlerDoesNotRevokeOtherUsersKey(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &KeysHandler{Service: svc}

	deleteRR := httptest.NewRecorder()
	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/keys/21", nil)
	deleteReq.SetPathValue("keyID", "21")
	repo.signRequest(t, deleteReq, "/api/keys/21", nil, "nonce-foreign-key", 11)
	handler.RevokeKey(deleteRR, deleteReq)

	if deleteRR.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want %d body=%s", deleteRR.Code, http.StatusNoContent, deleteRR.Body.String())
	}

	if _, ok := repo.keys[21]; !ok {
		t.Fatalf("foreign key was deleted, want ownership boundary to preserve it")
	}
}

func TestBrowserSessionAuthorizesMutatingPersonalRequests(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &ProfileHandler{Service: svc}

	req := httptest.NewRequest(http.MethodPut, "/api/profile", bytes.NewBufferString(`{"nickname":"Cat"}`))
	req.Header.Set(webClientHeader, "web")
	req = withBrowserSession(req, deviceSession(7, 12))
	rr := httptest.NewRecorder()

	handler.UpdateProfile(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
}

func TestWebLoginSessionCanMutateProfile(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &ProfileHandler{Service: svc}

	req := httptest.NewRequest(http.MethodPut, "/api/profile", bytes.NewBufferString(`{"nickname":"Cat"}`))
	req.Header.Set(webClientHeader, "web")
	req = withBrowserSession(req, webSession(7, "2026001"))
	rr := httptest.NewRecorder()

	handler.UpdateProfile(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
}

func TestBrowserSessionWriteRequiresWebClientHeader(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &ProfileHandler{Service: svc}

	req := httptest.NewRequest(http.MethodPut, "/api/profile", bytes.NewBufferString(`{"nickname":"Cat"}`))
	req = withBrowserSession(req, webSession(7, "2026001"))
	rr := httptest.NewRecorder()

	handler.UpdateProfile(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusForbidden, "", "missing_client_header", webClientHeader+" header is required for browser-session writes")
}

func wantStringField(t *testing.T, payload map[string]any, key, want string) {
	t.Helper()
	got, ok := payload[key].(string)
	if !ok {
		t.Fatalf("%s = %#v, want %q", key, payload[key], want)
	}
	if got != want {
		t.Fatalf("%s = %q, want %q", key, got, want)
	}
}

func wantNumberField(t *testing.T, payload map[string]any, key string, want int64) {
	t.Helper()
	got, ok := payload[key].(float64)
	if !ok {
		t.Fatalf("%s = %#v, want number", key, payload[key])
	}
	if int64(got) != want {
		t.Fatalf("%s = %v, want %d", key, got, want)
	}
}

func TestRouterWiresAuthenticatedPersonalRoutes(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	personalSvc := newQueuedPersonalService(repo)
	router := NewRouter(WithPersonalService(personalSvc))

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab/problems/p1/history", nil)
	repo.signRequest(t, req, "/api/labs/perflab/problems/p1/history", nil, "nonce-router-history", 11)
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("router history status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/keys", nil)
	repo.signRequest(t, req, "/api/keys", nil, "nonce-router-keys", 11)
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("router keys status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
}

func TestProfileHandlerRejectsMissingAuthentication(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &HistoryHandler{Service: svc}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab/problems/p1/history", nil)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")

	handler.ListHistory(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusUnauthorized, "", "unauthorized", "Unauthorized")
}

func TestHistoryHandlerRejectsForgedKeyFingerprint(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	svc := newQueuedPersonalService(repo)
	handler := &HistoryHandler{Service: svc}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/labs/perflab/problems/p1/history", nil)
	req.SetPathValue("labID", "perflab")
	req.SetPathValue("problemID", "p1")
	repo.signRequest(t, req, "/api/labs/perflab/problems/p1/history", nil, "nonce-forged", 11)
	req.Header.Set("X-LabKit-Key-Fingerprint", "SHA256:forged")

	handler.ListHistory(rr, req)

	assertStructuredErrorResponse(t, rr, http.StatusUnauthorized, "", "unauthorized", "Unauthorized")
}

type personalTestRepo struct {
	t         *testing.T
	labs      map[string]sqlc.Labs
	problems  map[string][]sqlc.Problems
	profiles  map[string]map[int64]sqlc.ProblemProfiles // keyed by "lab/problem"
	users     map[int64]sqlc.Users
	submits   map[uuid.UUID]sqlc.Submissions
	scores    map[uuid.UUID][]sqlc.Scores
	keys      map[int64]sqlc.UserKeys
	nonceSeen map[string]struct{}
	private   ed25519.PrivateKey
	nextKeyID int64
}

func newPersonalTestRepo(t *testing.T, pick bool) *personalTestRepo {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	sshKey, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		t.Fatalf("NewPublicKey() error = %v", err)
	}

	labRow, problemRows := storedLab(t, perflabTOML(pick, openSchedule))

	submissionA := uuid.MustParse("11111111-1111-7111-8111-111111111111")
	submissionB := uuid.MustParse("22222222-2222-7222-8222-222222222222")
	submissionC := uuid.MustParse("33333333-3333-7333-8333-333333333333")
	submissionD := uuid.MustParse("44444444-4444-7444-8444-444444444444")

	return &personalTestRepo{
		t:        t,
		labs:     map[string]sqlc.Labs{perflabID: labRow},
		problems: map[string][]sqlc.Problems{perflabID: problemRows},
		profiles: map[string]map[int64]sqlc.ProblemProfiles{
			"perflab/p1": {
				7: {UserID: 7, LabID: perflabID, ProblemID: "p1", Track: pgtype.Text{String: "throughput", Valid: true}},
			},
		},
		users: map[int64]sqlc.Users{
			7: {ID: 7, StudentID: "s123", Nickname: "Anonymous", CreatedAt: pgtype.Timestamptz{Time: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), Valid: true}},
			8: {ID: 8, StudentID: "s456", Nickname: "Other", CreatedAt: pgtype.Timestamptz{Time: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), Valid: true}},
		},
		submits: map[uuid.UUID]sqlc.Submissions{
			submissionA: {
				ID:          submissionA,
				UserID:      7,
				LabID:       perflabID,
				ProblemID:   "p1",
				KeyID:       pgtype.Int8{Int64: 11, Valid: true},
				Status:      "done",
				QuotaState:  "charged",
				Verdict:     pgtype.Text{String: "scored", Valid: true},
				Message:     pgtype.Text{String: "all good", Valid: true},
				Detail:      []byte(`{"format":"markdown","content":"great"}`),
				ContentHash: "hash-a",
				ArtifactKey: "perflab/p1/7/a.tar.gz",
				FinishedAt:  pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 12, 10, 0, 0, time.UTC), Valid: true},
				CreatedAt:   pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC), Valid: true},
			},
			submissionB: {
				ID:          submissionB,
				UserID:      7,
				LabID:       perflabID,
				ProblemID:   "p1",
				Status:      "queued",
				QuotaState:  "pending",
				ContentHash: "hash-b",
				ArtifactKey: "perflab/p1/7/b.tar.gz",
				CreatedAt:   pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC), Valid: true},
			},
			submissionC: {
				ID:          submissionC,
				UserID:      8,
				LabID:       perflabID,
				ProblemID:   "p1",
				Status:      "done",
				QuotaState:  "charged",
				Verdict:     pgtype.Text{String: "scored", Valid: true},
				Message:     pgtype.Text{String: "other user", Valid: true},
				ContentHash: "hash-c",
				ArtifactKey: "perflab/p1/8/c.tar.gz",
				FinishedAt:  pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 13, 20, 0, 0, time.UTC), Valid: true},
				CreatedAt:   pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 13, 10, 0, 0, time.UTC), Valid: true},
			},
			// User 7's own submission on p2; p1 views must not see it.
			submissionD: {
				ID:          submissionD,
				UserID:      7,
				LabID:       perflabID,
				ProblemID:   "p2",
				KeyID:       pgtype.Int8{Int64: 11, Valid: true},
				Status:      "done",
				QuotaState:  "charged",
				Verdict:     pgtype.Text{String: "scored", Valid: true},
				ContentHash: "hash-d",
				ArtifactKey: "perflab/p2/7/d.tar.gz",
				FinishedAt:  pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 12, 40, 0, 0, time.UTC), Valid: true},
				CreatedAt:   pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 12, 30, 0, 0, time.UTC), Valid: true},
			},
		},
		scores: map[uuid.UUID][]sqlc.Scores{
			submissionD: {
				{SubmissionID: submissionD, MetricID: "speedup", Value: 3},
			},
			submissionA: {
				{SubmissionID: submissionA, MetricID: "latency", Value: 1.45},
				{SubmissionID: submissionA, MetricID: "throughput", Value: 1.82},
			},
		},
		keys: map[int64]sqlc.UserKeys{
			11: {ID: 11, UserID: 7, PublicKey: string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(sshKey))), DeviceName: "laptop", CreatedAt: pgtype.Timestamptz{Time: time.Date(2026, 3, 30, 10, 0, 0, 0, time.UTC), Valid: true}},
			12: {ID: 12, UserID: 7, PublicKey: "ssh-ed25519 BBBB", DeviceName: "desktop", CreatedAt: pgtype.Timestamptz{Time: time.Date(2026, 3, 30, 11, 0, 0, 0, time.UTC), Valid: true}},
			21: {ID: 21, UserID: 8, PublicKey: "ssh-ed25519 CCCC", DeviceName: "tablet", CreatedAt: pgtype.Timestamptz{Time: time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC), Valid: true}},
		},
		nonceSeen: map[string]struct{}{},
		private:   privateKey,
		nextKeyID: 13,
	}
}

func (r *personalTestRepo) GetLab(_ context.Context, labID string) (sqlc.Labs, error) {
	row, ok := r.labs[labID]
	if !ok {
		return sqlc.Labs{}, pgx.ErrNoRows
	}
	return row, nil
}

func (r *personalTestRepo) ListProblemsByLab(_ context.Context, labID string) ([]sqlc.Problems, error) {
	return append([]sqlc.Problems(nil), r.problems[labID]...), nil
}

func (r *personalTestRepo) ListSubmissionsByUserProblem(_ context.Context, arg sqlc.ListSubmissionsByUserProblemParams) ([]sqlc.Submissions, error) {
	rows := make([]sqlc.Submissions, 0)
	for _, row := range r.submits {
		if row.UserID == arg.UserID && row.LabID == arg.LabID && row.ProblemID == arg.ProblemID {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		return rows[i].CreatedAt.Time.After(rows[j].CreatedAt.Time)
	})
	return rows, nil
}

func (r *personalTestRepo) GetUserProfileByID(_ context.Context, userID int64) (sqlc.Users, error) {
	row, ok := r.users[userID]
	if !ok {
		return sqlc.Users{}, pgx.ErrNoRows
	}
	return row, nil
}

func (r *personalTestRepo) UpdateUserNickname(_ context.Context, arg sqlc.UpdateUserNicknameParams) (sqlc.Users, error) {
	row, ok := r.users[arg.ID]
	if !ok {
		return sqlc.Users{}, pgx.ErrNoRows
	}
	row.Nickname = arg.Nickname
	r.users[arg.ID] = row
	return row, nil
}

func (r *personalTestRepo) ListRecentSubmissionsByUser(_ context.Context, arg sqlc.ListRecentSubmissionsByUserParams) ([]sqlc.Submissions, error) {
	rows := make([]sqlc.Submissions, 0)
	for _, row := range r.submits {
		if row.UserID == arg.UserID {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		return rows[i].CreatedAt.Time.After(rows[j].CreatedAt.Time)
	})
	limit := int(arg.Limit)
	if limit <= 0 || limit >= len(rows) {
		return rows, nil
	}
	return rows[:limit], nil
}

func (r *personalTestRepo) GetSubmission(_ context.Context, id uuid.UUID) (sqlc.Submissions, error) {
	row, ok := r.submits[id]
	if !ok {
		return sqlc.Submissions{}, pgx.ErrNoRows
	}
	return row, nil
}

func (r *personalTestRepo) ListScoresBySubmission(_ context.Context, submissionID uuid.UUID) ([]sqlc.Scores, error) {
	rows := append([]sqlc.Scores(nil), r.scores[submissionID]...)
	return rows, nil
}

func (r *personalTestRepo) ListScoresByUserProblem(_ context.Context, arg sqlc.ListScoresByUserProblemParams) ([]sqlc.Scores, error) {
	rows := make([]sqlc.Scores, 0)
	for id, submission := range r.submits {
		if submission.UserID == arg.UserID && submission.LabID == arg.LabID && submission.ProblemID == arg.ProblemID {
			rows = append(rows, r.scores[id]...)
		}
	}
	return rows, nil
}

func (r *personalTestRepo) GetUserKeyByFingerprint(_ context.Context, fingerprint string) (sqlc.UserKeys, error) {
	for _, row := range r.keys {
		if row.RevokedAt.Valid {
			continue
		}
		publicKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(row.PublicKey)))
		if err != nil {
			continue
		}
		cryptoKey, ok := publicKey.(ssh.CryptoPublicKey)
		if !ok {
			continue
		}
		edKey, ok := cryptoKey.CryptoPublicKey().(ed25519.PublicKey)
		if !ok {
			continue
		}
		if auth.PublicKeyFingerprint(edKey) == fingerprint {
			return row, nil
		}
	}
	return sqlc.UserKeys{}, pgx.ErrNoRows
}

func (r *personalTestRepo) ReserveNonce(_ context.Context, nonce string) (bool, error) {
	if _, ok := r.nonceSeen[nonce]; ok {
		return false, nil
	}
	r.nonceSeen[nonce] = struct{}{}
	return true, nil
}

func (r *personalTestRepo) UpsertProblemProfileTrack(_ context.Context, arg sqlc.UpsertProblemProfileTrackParams) (sqlc.ProblemProfiles, error) {
	key := arg.LabID + "/" + arg.ProblemID
	problemProfiles := r.profiles[key]
	if problemProfiles == nil {
		problemProfiles = map[int64]sqlc.ProblemProfiles{}
	}
	row := sqlc.ProblemProfiles{UserID: arg.UserID, LabID: arg.LabID, ProblemID: arg.ProblemID, Track: arg.Track}
	problemProfiles[arg.UserID] = row
	r.profiles[key] = problemProfiles
	return row, nil
}

func (r *personalTestRepo) ListUserKeys(_ context.Context, userID int64) ([]sqlc.UserKeys, error) {
	rows := make([]sqlc.UserKeys, 0, len(r.keys))
	for _, row := range r.keys {
		if row.UserID == userID && !row.RevokedAt.Valid {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func (r *personalTestRepo) DeleteUserKey(_ context.Context, arg sqlc.DeleteUserKeyParams) error {
	row, ok := r.keys[arg.ID]
	if !ok || row.UserID != arg.UserID {
		return nil
	}
	row.RevokedAt = pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
	r.keys[arg.ID] = row
	return nil
}

func (r *personalTestRepo) signRequest(t *testing.T, req *http.Request, path string, body []byte, nonce string, keyID int64) {
	t.Helper()
	now := time.Now().UTC()
	sum := sha256.Sum256(body)
	payload := auth.NewPayload(strings.ToUpper(req.Method)+" "+path, now, nonce, nil).WithContentHash(hex.EncodeToString(sum[:]))
	signingBytes, err := payload.SigningBytes()
	if err != nil {
		t.Fatalf("SigningBytes() error = %v", err)
	}
	row, ok := r.keys[keyID]
	if !ok {
		t.Fatalf("missing key %d", keyID)
	}
	publicKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(row.PublicKey)))
	if err != nil {
		t.Fatalf("ParseAuthorizedKey() error = %v", err)
	}
	cryptoKey, ok := publicKey.(ssh.CryptoPublicKey)
	if !ok {
		t.Fatal("public key does not expose crypto key")
	}
	edKey, ok := cryptoKey.CryptoPublicKey().(ed25519.PublicKey)
	if !ok {
		t.Fatal("public key is not ed25519")
	}
	fingerprint := auth.PublicKeyFingerprint(edKey)
	req.Header.Set("X-LabKit-Key-Fingerprint", fingerprint)
	req.Header.Set("X-LabKit-Timestamp", now.Format(time.RFC3339Nano))
	req.Header.Set("X-LabKit-Nonce", nonce)
	req.Header.Set("X-LabKit-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(r.private, signingBytes)))
}

var _ personal.Repository = (*personalTestRepo)(nil)

// newQueuedPersonalService is a personal service whose queue has nothing
// pending, as after every test submission has been evaluated.
func newQueuedPersonalService(repo personal.Repository) *personal.Service {
	svc := personal.NewService(repo)
	svc.SetQueue(queuesvc.NewService(emptyQueue{}, 1))
	return svc
}

type emptyQueue struct{}

func (emptyQueue) ListPendingEvaluationJobs(context.Context) ([]sqlc.ListPendingEvaluationJobsRow, error) {
	return nil, nil
}

func (emptyQueue) ListTypicalEvaluationSeconds(context.Context) ([]sqlc.ListTypicalEvaluationSecondsRow, error) {
	return nil, nil
}
