package browsersession

import (
	"context"
	"errors"
	"testing"
	"time"

	"labkit.local/packages/go/db/sqlc"

	"github.com/jackc/pgx/v5"
)

type fakeRepo struct {
	rows       map[string]sqlc.CreateBrowserSessionParams
	pruneCalls int
	pruneErr   error
	lookupErr  error
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{rows: make(map[string]sqlc.CreateBrowserSessionParams)}
}

func (r *fakeRepo) CreateBrowserSession(_ context.Context, arg sqlc.CreateBrowserSessionParams) error {
	r.rows[arg.TokenHash] = arg
	return nil
}

func (r *fakeRepo) GetActiveBrowserSession(_ context.Context, tokenHash string) (sqlc.GetActiveBrowserSessionRow, error) {
	if r.lookupErr != nil {
		return sqlc.GetActiveBrowserSessionRow{}, r.lookupErr
	}
	row, ok := r.rows[tokenHash]
	if !ok {
		return sqlc.GetActiveBrowserSessionRow{}, pgx.ErrNoRows
	}
	return sqlc.GetActiveBrowserSessionRow{UserID: row.UserID, KeyID: row.KeyID, StudentID: row.StudentID, Source: row.Source}, nil
}

func (r *fakeRepo) DeleteExpiredBrowserSessions(context.Context) error {
	r.pruneCalls++
	return r.pruneErr
}

func newTestService(repo *fakeRepo) *Service {
	svc := NewService(repo)
	svc.now = func() time.Time { return time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC) }
	return svc
}

func TestIssueStoresHashAndLookupResolvesToken(t *testing.T) {
	repo := newFakeRepo()
	svc := newTestService(repo)

	token, err := svc.Issue(context.Background(), Session{UserID: 7, KeyID: 12, StudentID: "2026001", Source: SourceDevice})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if _, stored := repo.rows[token]; stored {
		t.Fatal("raw token was stored; want only its hash")
	}
	if repo.pruneCalls != 1 {
		t.Fatalf("prune calls = %d, want 1", repo.pruneCalls)
	}
	for _, row := range repo.rows {
		if want := svc.now().Add(TTL); !row.ExpiresAt.Time.Equal(want) {
			t.Fatalf("expires_at = %v, want %v", row.ExpiresAt.Time, want)
		}
		if !row.KeyID.Valid || row.KeyID.Int64 != 12 {
			t.Fatalf("key_id = %#v, want 12", row.KeyID)
		}
	}

	got, ok, err := svc.Lookup(context.Background(), token)
	if err != nil || !ok {
		t.Fatalf("Lookup() = %+v, %v, %v; want session", got, ok, err)
	}
	want := Session{UserID: 7, KeyID: 12, StudentID: "2026001", Source: SourceDevice}
	if got != want {
		t.Fatalf("Lookup() = %+v, want %+v", got, want)
	}
}

func TestWebSessionStoresNullKey(t *testing.T) {
	repo := newFakeRepo()
	svc := newTestService(repo)

	token, err := svc.Issue(context.Background(), Session{UserID: 7, StudentID: "2026001", Source: SourceWeb})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	for _, row := range repo.rows {
		if row.KeyID.Valid {
			t.Fatalf("key_id = %#v, want NULL for a web session", row.KeyID)
		}
	}
	got, ok, err := svc.Lookup(context.Background(), token)
	if err != nil || !ok || got.KeyID != 0 || got.Source != SourceWeb {
		t.Fatalf("Lookup() = %+v, %v, %v; want key-less web session", got, ok, err)
	}
}

func TestLookupUnknownTokenIsNotAnError(t *testing.T) {
	svc := newTestService(newFakeRepo())

	for _, token := range []string{"", "never-issued"} {
		if _, ok, err := svc.Lookup(context.Background(), token); ok || err != nil {
			t.Fatalf("Lookup(%q) = %v, %v; want no session and no error", token, ok, err)
		}
	}
}

func TestLookupPropagatesRepositoryErrors(t *testing.T) {
	repo := newFakeRepo()
	repo.lookupErr = errors.New("db offline")
	svc := newTestService(repo)

	if _, _, err := svc.Lookup(context.Background(), "token"); err == nil {
		t.Fatal("Lookup() error = nil, want repository error")
	}
}

func TestIssueRejectsInconsistentSessions(t *testing.T) {
	svc := newTestService(newFakeRepo())
	cases := map[string]Session{
		"missing user":       {KeyID: 12, Source: SourceDevice},
		"device without key": {UserID: 7, Source: SourceDevice},
		"web with key":       {UserID: 7, KeyID: 12, Source: SourceWeb},
		"unknown source":     {UserID: 7, Source: "cli"},
	}
	for name, session := range cases {
		if _, err := svc.Issue(context.Background(), session); !errors.Is(err, ErrInvalidSession) {
			t.Fatalf("%s: Issue() error = %v, want ErrInvalidSession", name, err)
		}
	}
}

func TestIssueFailsWhenPruneFails(t *testing.T) {
	repo := newFakeRepo()
	repo.pruneErr = errors.New("db offline")
	svc := newTestService(repo)

	if _, err := svc.Issue(context.Background(), Session{UserID: 7, Source: SourceWeb}); err == nil {
		t.Fatal("Issue() error = nil, want prune error")
	}
	if len(repo.rows) != 0 {
		t.Fatalf("rows = %d, want none after failed prune", len(repo.rows))
	}
}
