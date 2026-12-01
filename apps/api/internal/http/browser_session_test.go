package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"labkit.local/apps/api/internal/service/browsersession"
)

// fakeBrowserSessions is an in-memory BrowserSessions for handler tests.
type fakeBrowserSessions struct {
	mu        sync.Mutex
	sessions  map[string]browserSession
	issued    []browserSession
	lookupErr error
}

func newFakeBrowserSessions() *fakeBrowserSessions {
	return &fakeBrowserSessions{sessions: make(map[string]browserSession)}
}

func (f *fakeBrowserSessions) Issue(_ context.Context, session browserSession) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	token := fmt.Sprintf("session-token-%d", len(f.issued)+1)
	f.sessions[token] = session
	f.issued = append(f.issued, session)
	return token, nil
}

func (f *fakeBrowserSessions) Lookup(_ context.Context, token string) (browserSession, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lookupErr != nil {
		return browserSession{}, false, f.lookupErr
	}
	session, ok := f.sessions[token]
	return session, ok, nil
}

func (f *fakeBrowserSessions) mustIssue(t *testing.T, session browserSession) string {
	t.Helper()
	token, err := f.Issue(context.Background(), session)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	return token
}

func deviceSession(userID, keyID int64) browserSession {
	return browserSession{UserID: userID, KeyID: keyID, Source: browsersession.SourceDevice}
}

func webSession(userID int64, studentID string) browserSession {
	return browserSession{UserID: userID, StudentID: studentID, Source: browsersession.SourceWeb}
}

func serveThroughSessionMiddleware(sessions BrowserSessions, req *http.Request) (*httptest.ResponseRecorder, browserSession, bool) {
	var got browserSession
	var found bool
	handler := browserSessionMiddleware(sessions, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, found = browserSessionFromRequest(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr, got, found
}

func TestBrowserSessionMiddlewareResolvesCookie(t *testing.T) {
	sessions := newFakeBrowserSessions()
	token := sessions.mustIssue(t, webSession(7, "2026001"))
	req := httptest.NewRequest(http.MethodGet, "/api/profile", nil)
	req.AddCookie(&http.Cookie{Name: browserSessionCookieName, Value: token})

	rr, got, found := serveThroughSessionMiddleware(sessions, req)

	if rr.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusNoContent)
	}
	if !found || got.UserID != 7 || got.StudentID != "2026001" || got.Source != browsersession.SourceWeb {
		t.Fatalf("session = %+v found=%v, want web session for user 7", got, found)
	}
}

func TestBrowserSessionMiddlewareIgnoresUnknownCookie(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/profile", nil)
	req.AddCookie(&http.Cookie{Name: browserSessionCookieName, Value: "expired-or-forged"})

	rr, _, found := serveThroughSessionMiddleware(newFakeBrowserSessions(), req)

	if rr.Code != http.StatusNoContent || found {
		t.Fatalf("status = %d found = %v, want pass-through without session", rr.Code, found)
	}
}

func TestBrowserSessionMiddlewareFailsWhenLookupFails(t *testing.T) {
	sessions := newFakeBrowserSessions()
	sessions.lookupErr = errors.New("db offline")
	req := httptest.NewRequest(http.MethodGet, "/api/profile", nil)
	req.AddCookie(&http.Cookie{Name: browserSessionCookieName, Value: "anything"})

	rr, _, _ := serveThroughSessionMiddleware(sessions, req)

	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusInternalServerError)
	}
}

func TestBrowserSessionMiddlewareFailsWhenUnconfigured(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/profile", nil)
	req.AddCookie(&http.Cookie{Name: browserSessionCookieName, Value: "anything"})

	rr, _, _ := serveThroughSessionMiddleware(nil, req)

	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusInternalServerError)
	}
}
