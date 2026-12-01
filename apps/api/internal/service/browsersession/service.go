// Package browsersession issues and resolves the cookie sessions used by the
// web app. Sessions live in PostgreSQL so they survive API restarts and are
// shared by every API instance; only a hash of each token is stored.
package browsersession

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	dbpkg "labkit.local/packages/go/db"
	"labkit.local/packages/go/db/sqlc"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TTL is how long an issued session stays valid.
const TTL = 8 * time.Hour

const (
	// SourceDevice marks a session minted through a CLI key (device flow or
	// session ticket); it is bound to that key and dies when the key is revoked.
	SourceDevice = "device"
	// SourceWeb marks a session minted by the 微人大 web login; it has no key.
	SourceWeb = "web"
)

var ErrInvalidSession = errors.New("invalid browser session")

type Session struct {
	UserID    int64
	KeyID     int64
	StudentID string
	Source    string
}

type Repository interface {
	CreateBrowserSession(context.Context, sqlc.CreateBrowserSessionParams) error
	GetActiveBrowserSession(context.Context, string) (sqlc.GetActiveBrowserSessionRow, error)
	DeleteExpiredBrowserSessions(context.Context) error
}

type Service struct {
	repo     Repository
	now      func() time.Time
	newToken func() (string, error)
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo, now: time.Now, newToken: randomToken}
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return dbpkg.New(pool).Queries
}

// Issue persists a new session and returns the raw token for the cookie.
func (s *Service) Issue(ctx context.Context, session Session) (string, error) {
	if session.UserID <= 0 {
		return "", fmt.Errorf("%w: missing user", ErrInvalidSession)
	}
	switch session.Source {
	case SourceDevice:
		if session.KeyID <= 0 {
			return "", fmt.Errorf("%w: device session without key", ErrInvalidSession)
		}
	case SourceWeb:
		if session.KeyID != 0 {
			return "", fmt.Errorf("%w: web session bound to key %d", ErrInvalidSession, session.KeyID)
		}
	default:
		return "", fmt.Errorf("%w: unknown source %q", ErrInvalidSession, session.Source)
	}

	// Sessions are issued only at sign-in, so pruning here keeps the table
	// bounded without a background job.
	if err := s.repo.DeleteExpiredBrowserSessions(ctx); err != nil {
		return "", fmt.Errorf("prune expired browser sessions: %w", err)
	}
	token, err := s.newToken()
	if err != nil {
		return "", err
	}
	err = s.repo.CreateBrowserSession(ctx, sqlc.CreateBrowserSessionParams{
		TokenHash: hashToken(token),
		UserID:    session.UserID,
		KeyID:     pgtype.Int8{Int64: session.KeyID, Valid: session.KeyID != 0},
		StudentID: session.StudentID,
		Source:    session.Source,
		ExpiresAt: pgtype.Timestamptz{Time: s.now().UTC().Add(TTL), Valid: true},
	})
	if err != nil {
		return "", fmt.Errorf("create browser session: %w", err)
	}
	return token, nil
}

// Lookup resolves a cookie token. An unknown, expired or revoked token is not
// an error: the request simply carries no session.
func (s *Service) Lookup(ctx context.Context, token string) (Session, bool, error) {
	if token == "" {
		return Session{}, false, nil
	}
	row, err := s.repo.GetActiveBrowserSession(ctx, hashToken(token))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, false, nil
		}
		return Session{}, false, fmt.Errorf("lookup browser session: %w", err)
	}
	return Session{
		UserID:    row.UserID,
		KeyID:     row.KeyID.Int64,
		StudentID: row.StudentID,
		Source:    row.Source,
	}, true, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate browser session token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
