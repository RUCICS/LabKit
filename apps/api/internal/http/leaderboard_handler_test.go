package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	boardsvc "labkit.local/apps/api/internal/service/leaderboard"
	personal "labkit.local/apps/api/internal/service/personal"
	submissionsvc "labkit.local/apps/api/internal/service/submissions"
)

func newBoardRequest(lab, problem, query string) *http.Request {
	target := "/api/labs/" + lab + "/problems/" + problem + "/board"
	if query != "" {
		target += "?" + query
	}
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.SetPathValue("labID", lab)
	req.SetPathValue("problemID", problem)
	return req
}

func TestLeaderboardHandlerReturnsBoardJSON(t *testing.T) {
	svc := newLeaderboardHTTPTestService()
	handler := &LeaderboardHandler{Service: svc}

	rr := httptest.NewRecorder()
	handler.GetBoard(rr, newBoardRequest(perflabID, "p1", "by=latency"))

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	if got := rr.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("content type = %q, want application/json", got)
	}

	var payload boardsvc.Board
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if payload.LabID != perflabID || payload.ProblemID != "p1" {
		t.Fatalf("board = %s/%s, want perflab/p1", payload.LabID, payload.ProblemID)
	}
	if payload.SelectedMetric != "latency" {
		t.Fatalf("selected metric = %q, want %q", payload.SelectedMetric, "latency")
	}
	if len(payload.Rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2", len(payload.Rows))
	}
	if payload.Rows[0].Rank != 1 {
		t.Fatalf("first rank = %d, want 1", payload.Rows[0].Rank)
	}
}

func TestLeaderboardHandlerReturnsNotFoundBeforeVisible(t *testing.T) {
	handler := &LeaderboardHandler{Service: leaderboardHTTPErrorService{err: boardsvc.ErrLabHidden}}

	rr := httptest.NewRecorder()
	handler.GetBoard(rr, newBoardRequest("hidden", "p1", ""))

	assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", "lab_hidden", "Leaderboard is hidden")
}

func TestLeaderboardHandlerReturnsNotFoundForUnknownLab(t *testing.T) {
	handler := &LeaderboardHandler{Service: leaderboardHTTPErrorService{err: boardsvc.ErrLabNotFound}}

	rr := httptest.NewRecorder()
	handler.GetBoard(rr, newBoardRequest("missing", "p1", ""))

	assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", "lab_not_found", "Lab not found")
}

func TestLeaderboardHandlerReturnsNotFoundForUnknownProblem(t *testing.T) {
	handler := &LeaderboardHandler{Service: leaderboardHTTPErrorService{err: boardsvc.ErrProblemNotFound}}

	rr := httptest.NewRecorder()
	handler.GetBoard(rr, newBoardRequest(perflabID, "p9", ""))

	assertStructuredErrorResponse(t, rr, http.StatusNotFound, "", "problem_not_found", "Problem not found")
}

func TestLeaderboardHandlerReturnsInvalidMetric(t *testing.T) {
	handler := &LeaderboardHandler{Service: leaderboardHTTPErrorService{err: boardsvc.ErrMetricNotFound}}

	rr := httptest.NewRecorder()
	handler.GetBoard(rr, newBoardRequest(perflabID, "p1", "by=missing"))

	assertStructuredErrorResponse(t, rr, http.StatusBadRequest, "", "invalid_metric", "Invalid metric")
}

func TestLeaderboardHandlerUsesBrowserSessionViewer(t *testing.T) {
	svc := &capturingLeaderboardHTTPService{}
	handler := &LeaderboardHandler{Service: svc}
	rr := httptest.NewRecorder()
	req := withBrowserSession(newBoardRequest(perflabID, "p2", ""), deviceSession(7, 12))

	handler.GetBoard(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	if svc.viewerUserID != 7 {
		t.Fatalf("viewerUserID = %d, want 7", svc.viewerUserID)
	}
	if want := (submissionsvc.ProblemRef{LabID: perflabID, ProblemID: "p2"}); svc.ref != want {
		t.Fatalf("ref = %+v, want %+v", svc.ref, want)
	}
}

func TestLeaderboardHandlerUsesPersonalAuthViewerWithByQuery(t *testing.T) {
	repo := newPersonalTestRepo(t, true)
	personalSvc := personal.NewService(repo)
	svc := &capturingLeaderboardHTTPService{}
	handler := &LeaderboardHandler{Service: svc, Personal: personalSvc}

	rr := httptest.NewRecorder()
	req := newBoardRequest(perflabID, "p1", "by=latency")
	repo.signRequest(t, req, "/api/labs/perflab/problems/p1/board?by=latency", nil, "nonce-board-signed-by", 11)

	handler.GetBoard(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	if svc.viewerUserID != 7 {
		t.Fatalf("viewerUserID = %d, want 7", svc.viewerUserID)
	}
	if svc.by != "latency" {
		t.Fatalf("by = %q, want latency", svc.by)
	}
}

type leaderboardHTTPTestService struct{}

func newLeaderboardHTTPTestService() *leaderboardHTTPTestService {
	return &leaderboardHTTPTestService{}
}

type leaderboardHTTPErrorService struct {
	err error
}

type capturingLeaderboardHTTPService struct {
	ref          submissionsvc.ProblemRef
	by           string
	viewerUserID int64
}

func (s leaderboardHTTPErrorService) GetBoard(context.Context, submissionsvc.ProblemRef, string, int64) (boardsvc.Board, error) {
	return boardsvc.Board{}, s.err
}

func (s leaderboardHTTPErrorService) Standings(context.Context, string, int64) ([]boardsvc.Standing, error) {
	return nil, s.err
}

func (s *capturingLeaderboardHTTPService) GetBoard(_ context.Context, ref submissionsvc.ProblemRef, by string, viewerUserID int64) (boardsvc.Board, error) {
	s.ref = ref
	s.by = by
	s.viewerUserID = viewerUserID
	return boardsvc.Board{}, nil
}

func (s *capturingLeaderboardHTTPService) Standings(context.Context, string, int64) ([]boardsvc.Standing, error) {
	return nil, errors.New("unexpected Standings call")
}

func (s *leaderboardHTTPTestService) GetBoard(_ context.Context, ref submissionsvc.ProblemRef, by string, _ int64) (boardsvc.Board, error) {
	if ref != (submissionsvc.ProblemRef{LabID: perflabID, ProblemID: "p1"}) {
		return boardsvc.Board{}, errors.New("unexpected problem")
	}
	return boardsvc.Board{
		LabID:          ref.LabID,
		ProblemID:      ref.ProblemID,
		SelectedMetric: by,
		Metrics: []boardsvc.BoardMetric{
			{ID: "throughput", Name: "Throughput", Sort: "desc", Selected: by == "" || by == "throughput"},
			{ID: "latency", Name: "Latency", Sort: "asc", Selected: by == "latency"},
		},
		Rows: []boardsvc.BoardRow{
			{Rank: 1, Nickname: "Bob", Track: "latency", Scores: []boardsvc.BoardScore{{MetricID: "throughput", Value: 88}, {MetricID: "latency", Value: 35}}, UpdatedAt: time.Date(2026, 3, 31, 10, 0, 0, 0, time.UTC)},
			{Rank: 2, Nickname: "Ada", Track: "throughput", Scores: []boardsvc.BoardScore{{MetricID: "throughput", Value: 92}, {MetricID: "latency", Value: 50}}, UpdatedAt: time.Date(2026, 3, 31, 11, 0, 0, 0, time.UTC)},
		},
	}, nil
}

func (s *leaderboardHTTPTestService) Standings(context.Context, string, int64) ([]boardsvc.Standing, error) {
	return nil, errors.New("unexpected Standings call")
}
