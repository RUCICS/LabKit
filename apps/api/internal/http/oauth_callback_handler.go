package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	authsvc "labkit.local/apps/api/internal/service/auth"
	"labkit.local/apps/api/internal/service/browsersession"
)

type OAuthCallbackHandler struct {
	Service              *authsvc.Service
	Sessions             BrowserSessions
	BrowserSessionSecure bool
}

func (h *OAuthCallbackHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Service == nil {
		http.Error(w, "service unavailable", http.StatusInternalServerError)
		return
	}
	result, err := h.Service.HandleOAuthCallback(r.Context(), r.URL.Query().Get("state"), r.URL.Query().Get("code"))
	if err != nil {
		switch {
		case errors.Is(err, authsvc.ErrInvalidState):
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			http.Error(w, err.Error(), http.StatusBadGateway)
		}
		return
	}

	if h.Sessions == nil {
		http.Error(w, "browser sessions are not configured", http.StatusInternalServerError)
		return
	}
	sessionToken, err := h.Sessions.Issue(r.Context(), browsersession.Session{
		UserID:    result.UserID,
		KeyID:     result.UserKeyID,
		StudentID: result.StudentID,
		Source:    browsersession.SourceDevice,
	})
	if err != nil {
		http.Error(w, "failed to create browser session", http.StatusInternalServerError)
		return
	}
	setBrowserSessionCookie(w, sessionToken, h.BrowserSessionSecure)
	location := "/auth/confirm?student_id=" + result.StudentID + "&user_key_id=" + strconv.FormatInt(result.UserKeyID, 10)
	http.Redirect(w, r, location, http.StatusFound)
}
