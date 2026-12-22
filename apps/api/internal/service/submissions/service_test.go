package submissions

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"labkit.local/apps/api/internal/storage"
	"labkit.local/packages/go/auth"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/crypto/ssh"
)

var (
	refP1 = ProblemRef{LabID: "perflab", ProblemID: "p1"}
	refP2 = ProblemRef{LabID: "perflab", ProblemID: "p2"}
)

// p1Files satisfies problem p1, which requires main.c and README.md.
func p1Files() []UploadFile {
	return []UploadFile{
		{Name: "main.c", Content: []byte("int main(void) { return 0; }\n")},
		{Name: "README.md", Content: []byte("# perflab\n")},
	}
}

// p2Files satisfies problem p2, which requires only main.c.
func p2Files() []UploadFile {
	return []UploadFile{{Name: "main.c", Content: []byte("int main(void) { return 2; }\n")}}
}

func TestIntakeRejectsMissingFiles(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	svc := newTestService(repo)
	files := []UploadFile{{Name: "main.c", Content: []byte("int main(void) { return 0; }\n")}}

	_, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-1", files))
	if !errors.Is(err, ErrMissingFiles) {
		t.Fatalf("Intake() error = %v, want ErrMissingFiles", err)
	}
	if repo.beginCalls != 0 {
		t.Fatalf("begin calls = %d, want 0", repo.beginCalls)
	}
}

func TestIntakeRejectsInvalidSignature(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	svc := newTestService(repo)

	input := signer.input(t, repo, "p1", "nonce-2", p1Files())
	input.Signature = []byte("bad-signature")
	_, err := svc.Intake(context.Background(), input)
	if !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("Intake() error = %v, want ErrInvalidSignature", err)
	}
	if repo.artifacts.saveCalls != 0 {
		t.Fatalf("artifact save calls = %d, want 0", repo.artifacts.saveCalls)
	}
}

func TestIntakeRejectsSignatureMadeForAnotherProblem(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	svc := newTestService(repo)
	files := p2Files() // main.c alone is a valid file set for p2

	forP1 := signer.input(t, repo, "p1", "nonce-cross", files)
	forP1.ProblemID = "p2"
	if _, err := svc.Intake(context.Background(), forP1); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("Intake() of p1-signed payload to p2 error = %v, want ErrInvalidSignature", err)
	}

	unbound := signer.input(t, repo, "", "nonce-unbound", files)
	unbound.ProblemID = "p2"
	if _, err := svc.Intake(context.Background(), unbound); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("Intake() of payload signed without a problem error = %v, want ErrInvalidSignature", err)
	}
	if repo.beginCalls != 0 {
		t.Fatalf("begin calls = %d, want 0", repo.beginCalls)
	}

	if _, err := svc.Intake(context.Background(), signer.input(t, repo, "p2", "nonce-p2", files)); err != nil {
		t.Fatalf("Intake() signed for p2 error = %v", err)
	}
}

func TestIntakeRejectsClosedProblem(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{Close: "2026-03-30T00:00:00Z"})
	svc := newTestService(repo)

	_, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-3", p1Files()))
	if !errors.Is(err, ErrProblemClosed) {
		t.Fatalf("Intake() error = %v, want ErrProblemClosed", err)
	}
	if repo.artifacts.saveCalls != 0 {
		t.Fatalf("artifact save calls = %d, want 0", repo.artifacts.saveCalls)
	}
}

func TestIntakeRecordsSubmissionsInTheLateWindowAsLate(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{Close: "2026-03-30T00:00:00Z", LateClose: "2026-04-05T00:00:00Z"})
	svc := newTestService(repo)

	cli, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-late", p1Files()))
	if err != nil {
		t.Fatalf("Intake() error = %v", err)
	}
	if !cli.Late || !repo.lastTx.stagedSubmission.Late {
		t.Fatalf("CLI submission late = %v, stored %v, want late", cli.Late, repo.lastTx.stagedSubmission.Late)
	}

	// Paying with bonus quota does not make it on time.
	repo.quotaUsage[refP1], repo.bonusQuota[refP1] = 3, 1
	web, err := svc.IntakeFromSession(context.Background(), SessionSubmitInput{LabID: "perflab", ProblemID: "p1", UserID: 7, Files: p1Files()})
	if err != nil {
		t.Fatalf("IntakeFromSession() error = %v", err)
	}
	if !web.Late || !repo.lastTx.stagedSubmission.Late {
		t.Fatalf("web submission late = %v, stored %v, want late", web.Late, repo.lastTx.stagedSubmission.Late)
	}

	repo.now = time.Date(2026, 4, 5, 0, 0, 1, 0, time.UTC)
	if _, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-too-late", p1Files())); !errors.Is(err, ErrProblemClosed) {
		t.Fatalf("Intake() after late_close error = %v, want ErrProblemClosed", err)
	}
}

func TestIntakeRejectsProblemWhoseOverrideHasNotOpened(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{P2Open: "2026-04-05T00:00:00Z"})
	svc := newTestService(repo)

	_, err := svc.Intake(context.Background(), signer.input(t, repo, "p2", "nonce-p2-early", p2Files()))
	if !errors.Is(err, ErrProblemClosed) {
		t.Fatalf("Intake() p2 error = %v, want ErrProblemClosed", err)
	}
	_, err = svc.IntakeFromSession(context.Background(), SessionSubmitInput{LabID: "perflab", ProblemID: "p2", UserID: 7, Files: p2Files()})
	if !errors.Is(err, ErrProblemClosed) {
		t.Fatalf("IntakeFromSession() p2 error = %v, want ErrProblemClosed", err)
	}
	if repo.beginCalls != 0 {
		t.Fatalf("begin calls = %d, want 0", repo.beginCalls)
	}

	if _, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-p1-open", p1Files())); err != nil {
		t.Fatalf("Intake() p1 in the open lab error = %v", err)
	}
}

func TestIntakeRejectsUnknownProblemAndLab(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	svc := newTestService(repo)

	if _, err := svc.Intake(context.Background(), signer.input(t, repo, "p3", "nonce-p3", p2Files())); !errors.Is(err, ErrProblemNotFound) {
		t.Fatalf("Intake() unknown problem error = %v, want ErrProblemNotFound", err)
	}
	_, err := svc.IntakeFromSession(context.Background(), SessionSubmitInput{LabID: "perflab", ProblemID: "p3", UserID: 7, Files: p2Files()})
	if !errors.Is(err, ErrProblemNotFound) {
		t.Fatalf("IntakeFromSession() unknown problem error = %v, want ErrProblemNotFound", err)
	}
	_, err = svc.IntakeFromSession(context.Background(), SessionSubmitInput{LabID: "missing", ProblemID: "p1", UserID: 7, Files: p1Files()})
	if !errors.Is(err, ErrLabNotFound) {
		t.Fatalf("IntakeFromSession() unknown lab error = %v, want ErrLabNotFound", err)
	}
	if repo.beginCalls != 0 {
		t.Fatalf("begin calls = %d, want 0", repo.beginCalls)
	}
}

func TestIntakeAcceptsSubmissionWhenEachFileFitsManifestMaxSize(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{P1MaxSize: "10B"})
	svc := newTestService(repo)
	files := []UploadFile{
		{Name: "main.c", Content: []byte("1234567890")},
		{Name: "README.md", Content: []byte("12345")},
	}

	result, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-per-file-ok", files))
	if err != nil {
		t.Fatalf("Intake() error = %v", err)
	}
	if result.Status != "queued" {
		t.Fatalf("status = %q, want %q", result.Status, "queued")
	}
	if repo.artifacts.saveCalls != 1 {
		t.Fatalf("artifact save calls = %d, want 1", repo.artifacts.saveCalls)
	}
}

func TestIntakeRejectsFileExceedingManifestMaxSize(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{P1MaxSize: "10B"})
	svc := newTestService(repo)
	files := []UploadFile{
		{Name: "main.c", Content: []byte("12345678901")},
		{Name: "README.md", Content: []byte("12345")},
	}

	_, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-oversize", files))
	if !errors.Is(err, ErrSubmissionTooLarge) {
		t.Fatalf("Intake() error = %v, want ErrSubmissionTooLarge", err)
	}
	if repo.artifacts.saveCalls != 0 {
		t.Fatalf("artifact save calls = %d, want 0", repo.artifacts.saveCalls)
	}
	if repo.beginCalls != 0 {
		t.Fatalf("begin calls = %d, want 0", repo.beginCalls)
	}
}

func TestIntakeAcceptsValidSubmissionAndPersistsArtifact(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	svc := newTestService(repo)

	result, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-4", p1Files()))
	if err != nil {
		t.Fatalf("Intake() error = %v", err)
	}
	if result.Status != "queued" {
		t.Fatalf("status = %q, want %q", result.Status, "queued")
	}
	if result.ContentHash == "" {
		t.Fatalf("content hash was empty")
	}
	if !strings.HasPrefix(result.ArtifactKey, "perflab/p1/7/") {
		t.Fatalf("artifact key = %q, want prefix perflab/p1/7/", result.ArtifactKey)
	}
	if repo.artifacts.saveCalls != 1 || repo.artifacts.lastKey != result.ArtifactKey {
		t.Fatalf("artifact saves = %d at %q, want 1 at %q", repo.artifacts.saveCalls, repo.artifacts.lastKey, result.ArtifactKey)
	}
	got := repo.lastCommittedSubmission
	if got.ArtifactKey != result.ArtifactKey || got.LabID != "perflab" || got.ProblemID != "p1" {
		t.Fatalf("stored submission = key %q lab %q problem %q", got.ArtifactKey, got.LabID, got.ProblemID)
	}
	if repo.lastCommittedJob.SubmissionID != result.ID {
		t.Fatalf("job submission id = %v, want %v", repo.lastCommittedJob.SubmissionID, result.ID)
	}
	if result.Quota == nil {
		t.Fatal("Quota = nil, want summary")
	}
	if result.Quota.Daily != 3 || result.Quota.Used != 1 || result.Quota.Left != 2 {
		t.Fatalf("quota summary = %#v, want daily=3 used=1 left=2", result.Quota)
	}

	files, err := untarGzip(repo.artifacts.lastArchive)
	if err != nil {
		t.Fatalf("untar artifact: %v", err)
	}
	if string(files["main.c"]) != "int main(void) { return 0; }\n" {
		t.Fatalf("artifact main.c = %q", string(files["main.c"]))
	}
	if string(files["README.md"]) != "# perflab\n" {
		t.Fatalf("artifact README.md = %q", string(files["README.md"]))
	}
}

func TestIntakeUsesTheSubmittedProblemsRules(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	svc := newTestService(repo)

	result, err := svc.Intake(context.Background(), signer.input(t, repo, "p2", "nonce-p2-rules", p2Files()))
	if err != nil {
		t.Fatalf("Intake() error = %v", err)
	}
	if !strings.HasPrefix(result.ArtifactKey, "perflab/p2/7/") {
		t.Fatalf("artifact key = %q, want prefix perflab/p2/7/", result.ArtifactKey)
	}
	if got := repo.lastCommittedSubmission.ProblemID; got != "p2" {
		t.Fatalf("stored problem id = %q, want p2", got)
	}
	if result.Quota == nil || result.Quota.Daily != 5 {
		t.Fatalf("quota = %#v, want p2 daily limit 5", result.Quota)
	}

	// p1's file set is not valid for p2.
	_, err = svc.IntakeFromSession(context.Background(), SessionSubmitInput{LabID: "perflab", ProblemID: "p2", UserID: 7, Files: p1Files()})
	if !errors.Is(err, ErrInvalidSubmission) {
		t.Fatalf("p1 files to p2 error = %v, want ErrInvalidSubmission", err)
	}
}

func TestIntakeRecordsSigningKeyAndCLISource(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	svc := newTestService(repo)

	if _, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-cli-source", p1Files())); err != nil {
		t.Fatalf("Intake() error = %v", err)
	}
	got := repo.lastCommittedSubmission
	if got.Source != SourceCLI || !got.KeyID.Valid || got.KeyID.Int64 != 11 {
		t.Fatalf("submission source/key = %q/%#v, want cli/11", got.Source, got.KeyID)
	}
}

func TestIntakeFromSessionQueuesWebSubmissionWithoutKeyOrNonce(t *testing.T) {
	repo, _ := newTestRepo(t, labFixture{})
	svc := newTestService(repo)

	result, err := svc.IntakeFromSession(context.Background(), SessionSubmitInput{
		LabID:     "perflab",
		ProblemID: "p1",
		UserID:    7,
		Files:     p1Files(),
	})
	if err != nil {
		t.Fatalf("IntakeFromSession() error = %v", err)
	}
	got := repo.lastCommittedSubmission
	if got.UserID != 7 || got.Source != SourceWeb || got.KeyID.Valid || got.ProblemID != "p1" {
		t.Fatalf("submission = user %d source %q key %#v problem %q, want user 7, web, no key, p1", got.UserID, got.Source, got.KeyID, got.ProblemID)
	}
	if repo.lastCommittedJob.SubmissionID != result.ID {
		t.Fatalf("job submission id = %v, want %v", repo.lastCommittedJob.SubmissionID, result.ID)
	}
	if repo.lastTx.reserveNonceCalls != 0 {
		t.Fatalf("reserve nonce calls = %d, want 0", repo.lastTx.reserveNonceCalls)
	}
	if result.Quota == nil || result.Quota.Used != 1 {
		t.Fatalf("quota = %#v, want one submission charged", result.Quota)
	}
}

func TestIntakeFromSessionEnforcesManifestAndQuota(t *testing.T) {
	repo, _ := newTestRepo(t, labFixture{})
	svc := newTestService(repo)

	_, err := svc.IntakeFromSession(context.Background(), SessionSubmitInput{
		LabID:     "perflab",
		ProblemID: "p1",
		UserID:    7,
		Files:     []UploadFile{{Name: "main.c", Content: []byte("x")}},
	})
	if !errors.Is(err, ErrMissingFiles) {
		t.Fatalf("missing README: error = %v, want ErrMissingFiles", err)
	}

	repo.quotaUsage[refP1] = 3
	_, err = svc.IntakeFromSession(context.Background(), SessionSubmitInput{
		LabID:     "perflab",
		ProblemID: "p1",
		UserID:    7,
		Files:     p1Files(),
	})
	if !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("exhausted quota: error = %v, want ErrDailyQuotaExceeded", err)
	}
}

func TestGetSubmitPrecheckReturnsQuotaSummaryAndLatestSubmission(t *testing.T) {
	repo, _ := newTestRepo(t, labFixture{})
	repo.quotaUsage[refP1] = 1
	repo.latestSubmissions = []sqlc.Submissions{{
		ID:          uuid.MustParse("99999999-9999-7999-8999-999999999999"),
		UserID:      7,
		LabID:       "perflab",
		ProblemID:   "p1",
		ContentHash: "hash-latest",
		CreatedAt:   pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 11, 0, 0, 0, time.UTC), Valid: true},
	}}
	svc := newTestService(repo)
	svc.SetQuotaLocation(mustLoadLocation(t, "Asia/Shanghai"))

	got, err := svc.GetSubmitPrecheck(context.Background(), 7, refP1)
	if err != nil {
		t.Fatalf("GetSubmitPrecheck() error = %v", err)
	}
	if got.Quota == nil {
		t.Fatal("Quota = nil, want summary")
	}
	if got.Quota.Daily != 3 || got.Quota.Used != 1 || got.Quota.Left != 2 {
		t.Fatalf("quota summary = %#v, want daily=3 used=1 left=2", got.Quota)
	}
	if got.LatestSubmission == nil {
		t.Fatal("LatestSubmission = nil, want metadata")
	}
	if got.LatestSubmission.ContentHash != "hash-latest" {
		t.Fatalf("latest content hash = %q, want %q", got.LatestSubmission.ContentHash, "hash-latest")
	}
	if !got.LatestSubmission.CreatedAt.Equal(time.Date(2026, 3, 31, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("latest created_at = %v", got.LatestSubmission.CreatedAt)
	}
}

func TestGetSubmitPrecheckIsScopedToTheProblem(t *testing.T) {
	repo, _ := newTestRepo(t, labFixture{})
	repo.quotaUsage[refP1] = 3
	repo.quotaUsage[refP2] = 1
	repo.bonusQuota[refP1] = 4
	repo.latestSubmissions = []sqlc.Submissions{{
		ID:          uuid.MustParse("99999999-9999-7999-8999-999999999999"),
		UserID:      7,
		LabID:       "perflab",
		ProblemID:   "p1",
		ContentHash: "hash-p1",
		CreatedAt:   pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 11, 0, 0, 0, time.UTC), Valid: true},
	}}
	svc := newTestService(repo)

	got, err := svc.GetSubmitPrecheck(context.Background(), 7, refP2)
	if err != nil {
		t.Fatalf("GetSubmitPrecheck() error = %v", err)
	}
	if got.Quota == nil || got.Quota.Daily != 5 || got.Quota.Used != 1 || got.Quota.Left != 4 || got.Quota.Bonus != nil {
		t.Fatalf("p2 quota = %#v, want daily=5 used=1 left=4 and no bonus", got.Quota)
	}
	if got.LatestSubmission != nil {
		t.Fatalf("p2 latest submission = %#v, want nil (only p1 has one)", got.LatestSubmission)
	}
	if !slices.Equal(repo.quotaCountRefs, []ProblemRef{refP2}) {
		t.Fatalf("quota count refs = %v, want [p2]", repo.quotaCountRefs)
	}
}

func TestGetSubmitPrecheckReturnsNotFound(t *testing.T) {
	repo, _ := newTestRepo(t, labFixture{})
	svc := newTestService(repo)

	if _, err := svc.GetSubmitPrecheck(context.Background(), 7, ProblemRef{LabID: "missing", ProblemID: "p1"}); !errors.Is(err, ErrLabNotFound) {
		t.Fatalf("GetSubmitPrecheck() missing lab error = %v, want ErrLabNotFound", err)
	}
	if _, err := svc.GetSubmitPrecheck(context.Background(), 7, ProblemRef{LabID: "perflab", ProblemID: "perflab"}); !errors.Is(err, ErrProblemNotFound) {
		t.Fatalf("GetSubmitPrecheck() missing problem error = %v, want ErrProblemNotFound", err)
	}
}

func TestIntakeDailyQuotaRejectsWhenQuotaDayIsExhausted(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	repo.now = time.Date(2026, 3, 31, 16, 30, 0, 0, time.UTC)
	repo.quotaUsage[refP1] = 3
	svc := newTestService(repo)
	svc.SetQuotaLocation(mustLoadLocation(t, "Asia/Shanghai"))

	_, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-quota-hit", p1Files()))
	if err == nil {
		t.Fatal("Intake() error = nil, want daily quota error")
	}
	if !strings.Contains(err.Error(), "Daily submission limit reached") {
		t.Fatalf("Intake() error = %v, want daily quota message", err)
	}
	if repo.beginCalls != 1 {
		t.Fatalf("begin calls = %d, want 1", repo.beginCalls)
	}
	if repo.artifacts.saveCalls != 0 {
		t.Fatalf("artifact save calls = %d, want 0", repo.artifacts.saveCalls)
	}
	if repo.lastTx == nil {
		t.Fatal("transaction was not started")
	}
	if !slices.Equal(repo.lastTx.lockRefs, []ProblemRef{refP1}) {
		t.Fatalf("quota lock refs = %v, want [p1]", repo.lastTx.lockRefs)
	}
	if repo.lastTx.quotaCountCalls != 1 {
		t.Fatalf("quota count calls = %d, want 1", repo.lastTx.quotaCountCalls)
	}
	if repo.lastTx.reserveNonceCalls != 0 {
		t.Fatalf("reserve nonce calls = %d, want 0", repo.lastTx.reserveNonceCalls)
	}
	if _, ok := repo.reservedNonces["nonce-quota-hit"]; ok {
		t.Fatal("quota rejection unexpectedly reserved nonce")
	}

	wantStart := time.Date(2026, 4, 1, 0, 0, 0, 0, mustLoadLocation(t, "Asia/Shanghai"))
	wantEnd := wantStart.AddDate(0, 0, 1)
	if !repo.lastQuotaWindowStart.Equal(wantStart) {
		t.Fatalf("quota window start = %v, want %v", repo.lastQuotaWindowStart, wantStart)
	}
	if !repo.lastQuotaWindowEnd.Equal(wantEnd) {
		t.Fatalf("quota window end = %v, want %v", repo.lastQuotaWindowEnd, wantEnd)
	}

	repo.quotaUsage[refP1] = 0
	if _, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-quota-hit", p1Files())); err != nil {
		t.Fatalf("retry Intake() error = %v, want success after quota frees up", err)
	}
}

func TestDailyQuotaIsCountedPerProblem(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	repo.quotaUsage[refP1] = 3
	svc := newTestService(repo)

	_, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-p1-full", p1Files()))
	if !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("Intake() p1 error = %v, want ErrDailyQuotaExceeded", err)
	}

	result, err := svc.Intake(context.Background(), signer.input(t, repo, "p2", "nonce-p2-free", p2Files()))
	if err != nil {
		t.Fatalf("Intake() p2 error = %v, want success while only p1 is exhausted", err)
	}
	if !slices.Equal(repo.lastTx.quotaCountRefsTx, []ProblemRef{refP2}) {
		t.Fatalf("p2 quota count refs = %v, want [p2]", repo.lastTx.quotaCountRefsTx)
	}
	if len(repo.lastTx.bonusConsumeRefs) != 0 {
		t.Fatalf("p2 consumed bonus %v, want none", repo.lastTx.bonusConsumeRefs)
	}
	if result.Quota == nil || result.Quota.Daily != 5 || result.Quota.Used != 1 {
		t.Fatalf("p2 quota = %#v, want daily=5 used=1", result.Quota)
	}
}

func TestIntakeFallsBackToBonusQuotaWhenDailyExhausted(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	repo.now = time.Date(2026, 3, 31, 16, 30, 0, 0, time.UTC)
	repo.quotaUsage[refP1] = 3
	repo.bonusQuota[refP1] = 2
	svc := newTestService(repo)
	svc.SetQuotaLocation(mustLoadLocation(t, "Asia/Shanghai"))

	result, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-bonus-fallback", p1Files()))
	if err != nil {
		t.Fatalf("Intake() error = %v, want success via bonus quota", err)
	}
	if repo.lastTx == nil || !slices.Equal(repo.lastTx.bonusConsumeRefs, []ProblemRef{refP1}) {
		t.Fatalf("bonus consume refs = %v, want [p1]", repo.lastTx.bonusConsumeRefs)
	}
	if repo.bonusQuota[refP1] != 1 {
		t.Fatalf("bonus quota after consume = %d, want 1", repo.bonusQuota[refP1])
	}
	if repo.lastCommittedSubmission.QuotaState != "bonus" {
		t.Fatalf("committed submission quota_state = %q, want %q", repo.lastCommittedSubmission.QuotaState, "bonus")
	}
	if result.Quota == nil || result.Quota.Bonus == nil || result.Quota.Bonus.Remaining != 1 {
		t.Fatalf("result.Quota = %#v, want bonus remaining=1", result.Quota)
	}
}

func TestBonusQuotaIsConsumedPerProblem(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	repo.quotaUsage[refP1] = 3
	repo.bonusQuota[refP2] = 2
	svc := newTestService(repo)

	_, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-p1-no-bonus", p1Files()))
	if !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("Intake() p1 error = %v, want ErrDailyQuotaExceeded despite p2 bonus", err)
	}
	if !slices.Equal(repo.lastTx.bonusConsumeRefs, []ProblemRef{refP1}) {
		t.Fatalf("bonus consume refs = %v, want [p1]", repo.lastTx.bonusConsumeRefs)
	}
	if repo.bonusQuota[refP2] != 2 {
		t.Fatalf("p2 bonus = %d, want untouched 2", repo.bonusQuota[refP2])
	}
}

func TestIntakeRejectsWhenDailyAndBonusBothExhausted(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	repo.now = time.Date(2026, 3, 31, 16, 30, 0, 0, time.UTC)
	repo.quotaUsage[refP1] = 3
	svc := newTestService(repo)
	svc.SetQuotaLocation(mustLoadLocation(t, "Asia/Shanghai"))

	_, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-no-bonus", p1Files()))
	if !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("Intake() error = %v, want ErrDailyQuotaExceeded", err)
	}
	if repo.lastTx == nil || len(repo.lastTx.bonusConsumeRefs) != 1 {
		t.Fatalf("bonus consume refs = %v, want one call", repo.lastTx.bonusConsumeRefs)
	}
	if repo.artifacts.saveCalls != 0 {
		t.Fatalf("artifact save calls = %d, want 0", repo.artifacts.saveCalls)
	}
}

func TestGetSubmitPrecheckSurfacesBonusRemaining(t *testing.T) {
	repo, _ := newTestRepo(t, labFixture{})
	repo.quotaUsage[refP1] = 2
	repo.bonusQuota[refP1] = 4
	svc := newTestService(repo)
	svc.SetQuotaLocation(mustLoadLocation(t, "Asia/Shanghai"))

	got, err := svc.GetSubmitPrecheck(context.Background(), 7, refP1)
	if err != nil {
		t.Fatalf("GetSubmitPrecheck() error = %v", err)
	}
	if got.Quota == nil || got.Quota.Bonus == nil || got.Quota.Bonus.Remaining != 4 {
		t.Fatalf("precheck quota = %#v, want bonus remaining=4", got.Quota)
	}
}

func TestSubmissionQuotaLockIsPerProblem(t *testing.T) {
	day := time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)
	if submissionQuotaLockKey(7, refP1, day) == submissionQuotaLockKey(7, refP2, day) {
		t.Fatal("p1 and p2 share a quota lock key")
	}
	if submissionQuotaLockKey(7, refP1, day) != submissionQuotaLockKey(7, refP1, day) {
		t.Fatal("quota lock key is not deterministic")
	}

	repo, _ := newTestRepo(t, labFixture{})
	svc := newTestService(repo)
	if _, err := svc.IntakeFromSession(context.Background(), SessionSubmitInput{LabID: "perflab", ProblemID: "p2", UserID: 7, Files: p2Files()}); err != nil {
		t.Fatalf("IntakeFromSession() error = %v", err)
	}
	if !slices.Equal(repo.lastTx.lockRefs, []ProblemRef{refP2}) {
		t.Fatalf("quota lock refs = %v, want [p2]", repo.lastTx.lockRefs)
	}
}

func TestIntakeCreatesSubmissionAndEvaluationJobAtomically(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	repo.failCreateJob = errors.New("queue insert failed")
	svc := newTestService(repo)

	_, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-5", p1Files()))
	if err == nil {
		t.Fatalf("Intake() error = nil, want error")
	}
	if repo.lastTx == nil {
		t.Fatalf("transaction was not started")
	}
	if repo.lastTx.commitCalls != 0 {
		t.Fatalf("commit calls = %d, want 0", repo.lastTx.commitCalls)
	}
	if repo.lastTx.rollbackCalls != 1 {
		t.Fatalf("rollback calls = %d, want 1", repo.lastTx.rollbackCalls)
	}
	if repo.lastCommittedSubmission.ID != uuid.Nil {
		t.Fatalf("submission committed unexpectedly: %v", repo.lastCommittedSubmission.ID)
	}
	if repo.lastCommittedJob.ID != uuid.Nil {
		t.Fatalf("job committed unexpectedly: %v", repo.lastCommittedJob.ID)
	}
	if repo.artifacts.deleteCalls != 1 {
		t.Fatalf("artifact delete calls = %d, want 1", repo.artifacts.deleteCalls)
	}
}

func TestIntakeRejectsTamperedContentWhenSignatureHashDoesNotMatch(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	svc := newTestService(repo)

	input := signer.input(t, repo, "p1", "nonce-tampered", p1Files())
	input.Files = []UploadFile{
		{Name: "main.c", Content: []byte("int main(void) { return 1; }\n")},
		{Name: "README.md", Content: []byte("# perflab\n")},
	}
	_, err := svc.Intake(context.Background(), input)
	if !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("Intake() error = %v, want ErrInvalidSignature", err)
	}
	if repo.beginCalls != 0 {
		t.Fatalf("begin calls = %d, want 0", repo.beginCalls)
	}
}

func TestIntakeRejectsReplayedNonceAcrossServiceInstances(t *testing.T) {
	repo, signer := newTestRepo(t, labFixture{})
	input := signer.input(t, repo, "p1", "nonce-replay", p1Files())

	first := newTestService(repo)
	if _, err := first.Intake(context.Background(), input); err != nil {
		t.Fatalf("first Intake() error = %v", err)
	}

	second := newTestService(repo)
	_, err := second.Intake(context.Background(), input)
	if !errors.Is(err, auth.ErrNonceReplayed) {
		t.Fatalf("second Intake() error = %v, want auth.ErrNonceReplayed", err)
	}
}

func TestIntakeRejectsInvalidFileSets(t *testing.T) {
	cases := map[string][]UploadFile{
		"undeclared file": append(p1Files(), UploadFile{Name: "notes.txt", Content: []byte("extra\n")}),
		"duplicate name":  append(p1Files(), UploadFile{Name: "README.md", Content: []byte("# duplicate\n")}),
		"whitespace name": {
			{Name: " main.c", Content: []byte("int main(void) { return 0; }\n")},
			{Name: "README.md", Content: []byte("# perflab\n")},
		},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			repo, signer := newTestRepo(t, labFixture{})
			svc := newTestService(repo)

			_, err := svc.Intake(context.Background(), signer.input(t, repo, "p1", "nonce-"+name, files))
			if !errors.Is(err, ErrInvalidSubmission) {
				t.Fatalf("Intake() error = %v, want ErrInvalidSubmission", err)
			}
			if repo.artifacts.saveCalls != 0 {
				t.Fatalf("artifact save calls = %d, want 0", repo.artifacts.saveCalls)
			}
		})
	}
}

func newTestService(repo *fakeRepository) *Service {
	svc := NewService(repo, repo.artifacts)
	svc.now = func() time.Time { return repo.now }
	return svc
}

type testSigner struct {
	privateKey  ed25519.PrivateKey
	fingerprint string
}

// input builds a CLI submission to perflab signed for problemID, at the
// repository's current time. An empty problemID signs without a problem.
func (s testSigner) input(t *testing.T, repo *fakeRepository, problemID, nonce string, files []UploadFile) SubmitInput {
	t.Helper()
	payload := auth.NewPayload("perflab", repo.now, nonce, fileNames(files)).WithContentHash(mustContentHash(t, files))
	if problemID != "" {
		payload = payload.WithProblem(problemID)
	}
	signingBytes, err := payload.SigningBytes()
	if err != nil {
		t.Fatalf("SigningBytes() error = %v", err)
	}
	return SubmitInput{
		LabID:          "perflab",
		ProblemID:      problemID,
		KeyFingerprint: s.fingerprint,
		Timestamp:      repo.now,
		Nonce:          nonce,
		Signature:      ed25519.Sign(s.privateKey, signingBytes),
		Files:          files,
	}
}

// fakeRepository serves one lab, "perflab", with quota, bonus and latest
// submission state kept per problem.
type fakeRepository struct {
	now                     time.Time
	lab                     sqlc.Labs
	problems                []sqlc.Problems
	userKeys                map[int64]sqlc.UserKeys
	artifacts               *fakeArtifactStore
	beginCalls              int
	quotaUsage              map[ProblemRef]int64
	bonusQuota              map[ProblemRef]int
	latestSubmissions       []sqlc.Submissions
	quotaCountRefs          []ProblemRef
	lastQuotaWindowStart    time.Time
	lastQuotaWindowEnd      time.Time
	failCreateJob           error
	lastTx                  *fakeTx
	lastCommittedSubmission sqlc.Submissions
	lastCommittedJob        sqlc.EvaluationJobs
	reservedNonces          map[string]struct{}
}

func newTestRepo(t *testing.T, fx labFixture) (*fakeRepository, testSigner) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	sshKey, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		t.Fatalf("NewPublicKey() error = %v", err)
	}
	lab, problems := mustStoredLab(t, fx.toml())
	repo := &fakeRepository{
		now:      time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC),
		lab:      lab,
		problems: problems,
		userKeys: map[int64]sqlc.UserKeys{
			11: {
				ID:        11,
				UserID:    7,
				PublicKey: string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(sshKey))),
			},
		},
		artifacts:      newFakeArtifactStore(),
		quotaUsage:     map[ProblemRef]int64{},
		bonusQuota:     map[ProblemRef]int{},
		reservedNonces: map[string]struct{}{},
	}
	return repo, testSigner{privateKey: privateKey, fingerprint: auth.PublicKeyFingerprint(publicKey)}
}

func (r *fakeRepository) GetLab(_ context.Context, labID string) (sqlc.Labs, error) {
	if labID != r.lab.ID {
		return sqlc.Labs{}, pgx.ErrNoRows
	}
	return r.lab, nil
}

func (r *fakeRepository) ListProblemsByLab(_ context.Context, labID string) ([]sqlc.Problems, error) {
	if labID != r.lab.ID {
		return nil, nil
	}
	return slices.Clone(r.problems), nil
}

func (r *fakeRepository) GetUserKeyByFingerprint(_ context.Context, fingerprint string) (sqlc.UserKeys, error) {
	for _, key := range r.userKeys {
		publicKey, err := parseAuthorizedKey(key.PublicKey)
		if err != nil {
			return sqlc.UserKeys{}, err
		}
		if auth.PublicKeyFingerprint(publicKey) == fingerprint {
			return key, nil
		}
	}
	return sqlc.UserKeys{}, pgx.ErrNoRows
}

func (r *fakeRepository) ListUserKeys(_ context.Context, userID int64) ([]sqlc.UserKeys, error) {
	keys := make([]sqlc.UserKeys, 0, len(r.userKeys))
	for _, key := range r.userKeys {
		if key.UserID == userID {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

func (r *fakeRepository) BeginTx(context.Context) (Tx, error) {
	r.beginCalls++
	tx := &fakeTx{repo: r}
	r.lastTx = tx
	return tx, nil
}

func (r *fakeRepository) ReserveNonce(_ context.Context, nonce string) (bool, error) {
	if _, ok := r.reservedNonces[nonce]; ok {
		return false, nil
	}
	r.reservedNonces[nonce] = struct{}{}
	return true, nil
}

func (r *fakeRepository) CountSubmissionQuotaUsage(_ context.Context, _ int64, ref ProblemRef, start, end time.Time) (int64, error) {
	r.quotaCountRefs = append(r.quotaCountRefs, ref)
	r.lastQuotaWindowStart = start
	r.lastQuotaWindowEnd = end
	return r.quotaUsage[ref], nil
}

func (r *fakeRepository) GetBonusQuotaRemaining(_ context.Context, _ int64, ref ProblemRef) (int, error) {
	return r.bonusQuota[ref], nil
}

func (r *fakeRepository) GetLatestSubmissionByUserProblem(_ context.Context, userID int64, ref ProblemRef) (sqlc.Submissions, error) {
	for _, row := range r.latestSubmissions {
		if row.UserID == userID && row.LabID == ref.LabID && row.ProblemID == ref.ProblemID {
			return row, nil
		}
	}
	return sqlc.Submissions{}, pgx.ErrNoRows
}

type fakeTx struct {
	repo              *fakeRepository
	stagedSubmission  sqlc.Submissions
	stagedJob         sqlc.EvaluationJobs
	lockRefs          []ProblemRef
	quotaCountCalls   int
	quotaCountRefsTx  []ProblemRef
	bonusConsumeRefs  []ProblemRef
	reserveNonceCalls int
	commitCalls       int
	rollbackCalls     int
}

func (tx *fakeTx) LockSubmissionQuota(_ context.Context, _ int64, ref ProblemRef, _ time.Time) error {
	tx.lockRefs = append(tx.lockRefs, ref)
	return nil
}

func (tx *fakeTx) CountSubmissionQuotaUsage(_ context.Context, _ int64, ref ProblemRef, start, end time.Time) (int64, error) {
	tx.quotaCountCalls++
	tx.quotaCountRefsTx = append(tx.quotaCountRefsTx, ref)
	tx.repo.lastQuotaWindowStart = start
	tx.repo.lastQuotaWindowEnd = end
	return tx.repo.quotaUsage[ref], nil
}

func (tx *fakeTx) ReserveNonce(ctx context.Context, nonce string) (bool, error) {
	tx.reserveNonceCalls++
	return tx.repo.ReserveNonce(ctx, nonce)
}

func (tx *fakeTx) CreateSubmission(_ context.Context, arg sqlc.CreateSubmissionParams) (sqlc.Submissions, error) {
	tx.stagedSubmission = sqlc.Submissions{
		ID:          uuid.MustParse("11111111-1111-7111-8111-111111111111"),
		UserID:      arg.UserID,
		LabID:       arg.LabID,
		ProblemID:   arg.ProblemID,
		KeyID:       arg.KeyID,
		Source:      arg.Source,
		ArtifactKey: arg.ArtifactKey,
		ContentHash: arg.ContentHash,
		Status:      arg.Status,
		Late:        arg.Late,
		QuotaState:  "pending",
	}
	return tx.stagedSubmission, nil
}

func (tx *fakeTx) CreateBonusSubmission(ctx context.Context, arg sqlc.CreateSubmissionParams) (sqlc.Submissions, error) {
	row, err := tx.CreateSubmission(ctx, arg)
	if err != nil {
		return row, err
	}
	row.QuotaState = "bonus"
	tx.stagedSubmission = row
	return row, nil
}

func (tx *fakeTx) ConsumeBonusQuota(_ context.Context, _ int64, ref ProblemRef) (int, bool, error) {
	tx.bonusConsumeRefs = append(tx.bonusConsumeRefs, ref)
	if tx.repo.bonusQuota[ref] <= 0 {
		return 0, false, nil
	}
	tx.repo.bonusQuota[ref]--
	return tx.repo.bonusQuota[ref], true, nil
}

func (tx *fakeTx) CreateEvaluationJob(_ context.Context, submissionID uuid.UUID) (sqlc.EvaluationJobs, error) {
	if tx.repo.failCreateJob != nil {
		return sqlc.EvaluationJobs{}, tx.repo.failCreateJob
	}
	tx.stagedJob = sqlc.EvaluationJobs{
		ID:           uuid.MustParse("22222222-2222-7222-8222-222222222222"),
		SubmissionID: submissionID,
		Status:       "queued",
		AvailableAt:  pgtype.Timestamptz{Time: tx.repo.now, Valid: true},
	}
	return tx.stagedJob, nil
}

func (tx *fakeTx) Commit(context.Context) error {
	tx.commitCalls++
	tx.repo.lastCommittedSubmission = tx.stagedSubmission
	tx.repo.lastCommittedJob = tx.stagedJob
	return nil
}

func (tx *fakeTx) Rollback(context.Context) error {
	tx.rollbackCalls++
	return nil
}

type fakeArtifactStore struct {
	saveCalls   int
	lastKey     string
	lastArchive []byte
	deleteCalls int
}

func newFakeArtifactStore() *fakeArtifactStore {
	return &fakeArtifactStore{}
}

func (s *fakeArtifactStore) Save(_ context.Context, key string, archive []byte) error {
	s.saveCalls++
	s.lastKey = key
	s.lastArchive = append([]byte(nil), archive...)
	return nil
}

func (s *fakeArtifactStore) Delete(_ context.Context, key string) error {
	s.deleteCalls++
	if s.lastKey == key {
		s.lastArchive = nil
	}
	return nil
}

func mustContentHash(t *testing.T, files []UploadFile) string {
	t.Helper()
	artifactFiles := make([]storage.ArtifactFile, 0, len(files))
	for _, file := range files {
		artifactFiles = append(artifactFiles, storage.ArtifactFile{
			Name:    file.Name,
			Content: append([]byte(nil), file.Content...),
		})
	}
	_, contentHash, err := storage.Archive(artifactFiles)
	if err != nil {
		t.Fatalf("Archive() error = %v", err)
	}
	return contentHash
}

func fileNames(files []UploadFile) []string {
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Name)
	}
	return names
}

// labFixture describes perflab: p1 needs main.c and README.md (daily 3), p2
// needs main.c (daily 5). Empty fields keep the defaults: the lab is open
// 2026-03-01..2026-04-30 and p2 inherits that window.
type labFixture struct {
	Close     string
	LateClose string
	P1MaxSize string
	P2Open    string
}

func (fx labFixture) toml() string {
	closeAt := fx.Close
	if closeAt == "" {
		closeAt = "2026-04-30T00:00:00Z"
	}
	maxSize := fx.P1MaxSize
	if maxSize == "" {
		maxSize = "1MB"
	}
	late := ""
	if fx.LateClose != "" {
		late = "late_close = " + fx.LateClose
	}
	doc := fmt.Sprintf(`
[lab]
id = "perflab"
name = "Perf Lab"

[schedule]
visible = 2026-03-01T00:00:00Z
open = 2026-03-01T00:00:00Z
close = %s
%s

[[problem]]
id = "p1"
name = "Problem One"

[problem.submit]
files = ["main.c", "README.md"]
max_size = %q

[problem.eval]
image = "ghcr.io/labkit/p1:latest"
timeout = 60

[problem.quota]
daily = 3

[[problem.metric]]
id = "time_ms"
sort = "asc"

[problem.board]
rank_by = "time_ms"

[[problem]]
id = "p2"
name = "Problem Two"

[problem.submit]
files = ["main.c"]

[problem.eval]
image = "ghcr.io/labkit/p2:latest"

[problem.quota]
daily = 5

[[problem.metric]]
id = "speedup"
sort = "desc"
`, closeAt, late, maxSize)
	if fx.P2Open != "" {
		doc += "\n[problem.schedule]\nopen = " + fx.P2Open + "\n"
	}
	return doc
}

// mustStoredLab parses a lab manifest and returns the rows the labs service
// would store for it.
func mustStoredLab(t *testing.T, raw string) (sqlc.Labs, []sqlc.Problems) {
	t.Helper()
	parsed, err := manifest.ParseLab([]byte(raw))
	if err != nil {
		t.Fatalf("manifest.ParseLab() error = %v", err)
	}
	header, err := json.Marshal(parsed.Header())
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	lab := sqlc.Labs{ID: parsed.Lab.ID, Name: parsed.Lab.Name, Manifest: header}
	problems := make([]sqlc.Problems, len(parsed.Problems))
	for i := range parsed.Problems {
		stored, err := json.Marshal(&parsed.Problems[i])
		if err != nil {
			t.Fatalf("marshal problem: %v", err)
		}
		problems[i] = sqlc.Problems{
			LabID:    parsed.Lab.ID,
			ID:       parsed.Problems[i].ID,
			Name:     parsed.Problems[i].Name,
			Manifest: stored,
			Position: int32(i),
		}
	}
	return lab, problems
}

func untarGzip(data []byte) (map[string][]byte, error) {
	gzr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	files := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		content, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		files[hdr.Name] = content
	}
}

func mustLoadLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	location, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%q) error = %v", name, err)
	}
	return location
}
