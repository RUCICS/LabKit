package httpapi

import (
	"context"
	"net/http"
	"strings"

	"labkit.local/apps/api/internal/http/middleware"
	"labkit.local/apps/api/internal/service/browsersession"
)

const browserSessionCookieName = "labkit_browser_session"

type browserSession = browsersession.Session

// BrowserSessions issues and resolves cookie sessions.
type BrowserSessions interface {
	Issue(context.Context, browsersession.Session) (string, error)
	Lookup(context.Context, string) (browsersession.Session, bool, error)
}

type browserSessionContextKey struct{}

// browserSessionMiddleware resolves the session cookie once per request and
// stores the session in the request context for the auth helpers.
func browserSessionMiddleware(sessions BrowserSessions, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(browserSessionCookieName)
		if err != nil || strings.TrimSpace(cookie.Value) == "" {
			next.ServeHTTP(w, r)
			return
		}
		if sessions == nil {
			middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", "browser sessions are not configured")
			return
		}
		session, ok, err := sessions.Lookup(r.Context(), strings.TrimSpace(cookie.Value))
		if err != nil {
			middleware.WriteError(w, r, http.StatusInternalServerError, "internal_server_error", http.StatusText(http.StatusInternalServerError))
			return
		}
		if ok {
			r = withBrowserSession(r, session)
		}
		next.ServeHTTP(w, r)
	})
}

func withBrowserSession(r *http.Request, session browserSession) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), browserSessionContextKey{}, session))
}

func browserSessionFromRequest(r *http.Request) (browserSession, bool) {
	if r == nil {
		return browserSession{}, false
	}
	session, ok := r.Context().Value(browserSessionContextKey{}).(browserSession)
	return session, ok
}

func setBrowserSessionCookie(w http.ResponseWriter, token string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     browserSessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(browsersession.TTL.Seconds()),
	})
}
