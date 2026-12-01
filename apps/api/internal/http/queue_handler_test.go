package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	queuesvc "labkit.local/apps/api/internal/service/queue"
	"labkit.local/packages/go/db/sqlc"
)

type pendingQueue struct{}

func (pendingQueue) ListPendingEvaluationJobs(context.Context) ([]sqlc.ListPendingEvaluationJobsRow, error) {
	return []sqlc.ListPendingEvaluationJobsRow{
		{SubmissionID: uuid.New(), LabID: "perflab", ProblemID: "w1", Status: "queued"},
		{SubmissionID: uuid.New(), LabID: "perflab", ProblemID: "w1", Status: "queued"},
	}, nil
}

func (pendingQueue) ListTypicalEvaluationSeconds(context.Context) ([]sqlc.ListTypicalEvaluationSecondsRow, error) {
	return []sqlc.ListTypicalEvaluationSecondsRow{{LabID: "perflab", ProblemID: "w1", MedianSeconds: 7, Samples: 5}}, nil
}

func TestQueueEndpointSummarisesTheQueueWithoutSignIn(t *testing.T) {
	router := NewRouter(WithQueueService(queuesvc.NewService(pendingQueue{}, 1)))
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/queue", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
	}
	var got struct {
		Queued      int  `json:"queued"`
		Running     int  `json:"running"`
		WaitSeconds *int `json:"wait_seconds"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Queued != 2 || got.Running != 0 || got.WaitSeconds == nil || *got.WaitSeconds != 14 {
		t.Fatalf("summary = %+v wait %v, want 2 queued and 14 s", got, got.WaitSeconds)
	}
}
