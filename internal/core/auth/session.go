package auth

import (
	"net/http"
	"time"
)

// Refresh-token transport. Web clients get an HttpOnly cookie scoped to the auth routes;
// mobile clients send `X-Client-Type: mobile` and receive/send the token in the JSON body.
const (
	RefreshCookieName = "sms_refresh"
	RefreshCookiePath = "/api/v1/auth"
	ClientTypeHeader  = "X-Client-Type"
)

// Session is a freshly issued token pair.
type Session struct {
	AccessToken      string
	AccessExpiresAt  time.Time
	RefreshToken     string
	RefreshExpiresAt time.Time
}

// TokenResponse is the JSON body returned by login, refresh, switch-tenant and sign-up.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`              // seconds
	RefreshToken string `json:"refresh_token,omitempty"` // mobile clients only
}

// IsMobile reports whether the client asked for body-transported refresh tokens.
func IsMobile(r *http.Request) bool { return r.Header.Get(ClientTypeHeader) == "mobile" }

// PrepareSession sets the refresh cookie (web) and returns the response body.
func PrepareSession(w http.ResponseWriter, r *http.Request, s Session, now time.Time, secureCookie bool) TokenResponse {
	res := TokenResponse{
		AccessToken: s.AccessToken,
		TokenType:   "Bearer",
		ExpiresIn:   int(s.AccessExpiresAt.Sub(now).Seconds()),
	}
	if IsMobile(r) {
		res.RefreshToken = s.RefreshToken
		return res
	}
	//nolint:gosec // G124: Secure comes from config (COOKIE_SECURE, forced on in production).
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    s.RefreshToken,
		Path:     RefreshCookiePath,
		Expires:  s.RefreshExpiresAt,
		MaxAge:   int(s.RefreshExpiresAt.Sub(now).Seconds()),
		HttpOnly: true,
		Secure:   secureCookie,
		SameSite: http.SameSiteStrictMode,
	})
	return res
}

// ClearRefreshCookie deletes the refresh cookie.
func ClearRefreshCookie(w http.ResponseWriter, secureCookie bool) {
	//nolint:gosec // G124: see PrepareSession.
	http.SetCookie(w, &http.Cookie{
		Name: RefreshCookieName, Value: "", Path: RefreshCookiePath, MaxAge: -1,
		HttpOnly: true, Secure: secureCookie, SameSite: http.SameSiteStrictMode,
	})
}

// RefreshTokenFromCookie returns the refresh cookie value ("" if absent).
func RefreshTokenFromCookie(r *http.Request) string {
	c, err := r.Cookie(RefreshCookieName)
	if err != nil {
		return ""
	}
	return c.Value
}
