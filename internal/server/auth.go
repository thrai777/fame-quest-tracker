package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// GoogleAuth configures "Sign in with Google" for a single
// allowed account. The app is personal: only AllowedEmail gets
// in, everyone else is turned away after Google authentication.
type GoogleAuth struct {
	ClientID     string
	ClientSecret string
	AllowedEmail string
	// SessionSecret signs the session cookie (HMAC key). Rotating
	// it logs everyone out.
	SessionSecret string
	// RedirectURL is the OAuth callback registered in Google
	// Cloud, e.g. https://example.run.app/auth/callback. When
	// empty it is derived from the request (scheme + host).
	RedirectURL string

	// Overridable in tests.
	endpoint    oauth2.Endpoint
	userinfoURL string
	httpClient  *http.Client
}

const (
	sessionCookieName = "fqt_session"
	stateCookieName   = "fqt_oauth_state"
	sessionLifetime   = 30 * 24 * time.Hour
)

// Validate reports missing fields, for fail-closed startup checks.
func (a *GoogleAuth) Validate() error {
	var missing []string
	if a.ClientID == "" {
		missing = append(missing, "FQT_GOOGLE_CLIENT_ID")
	}
	if a.ClientSecret == "" {
		missing = append(missing, "FQT_GOOGLE_CLIENT_SECRET")
	}
	if a.AllowedEmail == "" {
		missing = append(missing, "FQT_ALLOWED_EMAIL")
	}
	if a.SessionSecret == "" {
		missing = append(missing, "FQT_SESSION_SECRET")
	}
	if len(missing) > 0 {
		return fmt.Errorf("googleログインの設定が不足しています: %s", strings.Join(missing, ", "))
	}
	return nil
}

func (a *GoogleAuth) oauthConfig(r *http.Request) *oauth2.Config {
	endpoint := a.endpoint
	if endpoint.AuthURL == "" {
		endpoint = google.Endpoint
	}
	redirect := a.RedirectURL
	if redirect == "" {
		scheme := "http"
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			scheme = "https"
		}
		redirect = scheme + "://" + r.Host + "/auth/callback"
	}
	return &oauth2.Config{
		ClientID:     a.ClientID,
		ClientSecret: a.ClientSecret,
		RedirectURL:  redirect,
		Scopes:       []string{"openid", "email"},
		Endpoint:     endpoint,
	}
}

// middleware requires a valid session for everything except
// /health (Cloud Run startup checks) and /auth/* (the login flow
// itself). API requests get 401 JSON; page requests redirect to
// the login flow.
func (a *GoogleAuth) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" || strings.HasPrefix(r.URL.Path, "/auth/") {
			next.ServeHTTP(w, r)
			return
		}
		if a.sessionEmail(r) == a.AllowedEmail {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusUnauthorized, "認証が必要です")
			return
		}
		http.Redirect(w, r, "/auth/login", http.StatusFound)
	})
}

// handleLogin starts the OAuth flow with a random state value
// kept in a short-lived cookie (CSRF protection).
func (a *GoogleAuth) handleLogin(w http.ResponseWriter, r *http.Request) {
	stateBytes := make([]byte, 32)
	if _, err := rand.Read(stateBytes); err != nil {
		writeError(w, http.StatusInternalServerError, "ログインを開始できません")
		return
	}
	state := base64.RawURLEncoding.EncodeToString(stateBytes)
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookieName,
		Value:    state,
		Path:     "/auth",
		MaxAge:   600,
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	url := a.oauthConfig(r).AuthCodeURL(state, oauth2.AccessTypeOnline)
	http.Redirect(w, r, url, http.StatusFound)
}

// handleCallback verifies state, exchanges the code, checks the
// account against the allowlist, and issues the session cookie.
func (a *GoogleAuth) handleCallback(w http.ResponseWriter, r *http.Request) {
	stateCookie, err := r.Cookie(stateCookieName)
	if err != nil || subtle.ConstantTimeCompare(
		[]byte(r.URL.Query().Get("state")), []byte(stateCookie.Value)) != 1 {
		writeError(w, http.StatusBadRequest, "ログイン状態が不正です。もう一度お試しください")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if a.httpClient != nil {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, a.httpClient)
	}
	token, err := a.oauthConfig(r).Exchange(ctx, r.URL.Query().Get("code"))
	if err != nil {
		log.Printf("OAuthトークン交換に失敗しました: %v", err)
		writeError(w, http.StatusBadGateway, "Googleログインに失敗しました")
		return
	}
	email, err := a.fetchEmail(ctx, token.AccessToken)
	if err != nil {
		log.Printf("ユーザー情報の取得に失敗しました: %v", err)
		writeError(w, http.StatusBadGateway, "Googleログインに失敗しました")
		return
	}
	if email != a.AllowedEmail {
		writeError(w, http.StatusForbidden, "このアカウントではログインできません")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    a.signSession(email, time.Now().Add(sessionLifetime)),
		Path:     "/",
		MaxAge:   int(sessionLifetime.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/", http.StatusFound)
}

func (a *GoogleAuth) handleLogout(w http.ResponseWriter, r *http.Request) {
	// POST-only (registered as such) plus a fetch-metadata check,
	// so other sites cannot force a logout (CSRF).
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		writeError(w, http.StatusForbidden, "不正なリクエストです")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	// リダイレクトしない。フロントは fetch で呼ぶため、302 を返すと
	// fetch が /auth/login → Google 認可 → コールバックまで追跡し、
	// Google 側のセッションが生きていると即再ログインしてしまう。
	// 遷移（ログアウト完了表示）はフロント側で制御する。
	w.WriteHeader(http.StatusNoContent)
}

func (a *GoogleAuth) fetchEmail(ctx context.Context, accessToken string) (string, error) {
	url := a.userinfoURL
	if url == "" {
		url = "https://openidconnect.googleapis.com/v1/userinfo"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	client := a.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("userinfo: HTTP %d", res.StatusCode)
	}
	var info struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if err := json.NewDecoder(res.Body).Decode(&info); err != nil {
		return "", err
	}
	if info.Email == "" || !info.EmailVerified {
		return "", fmt.Errorf("userinfo: email not verified")
	}
	return info.Email, nil
}

// signSession builds "email|expiryUnix|hmac" (base64url parts).
func (a *GoogleAuth) signSession(email string, expiry time.Time) string {
	payload := email + "|" + strconv.FormatInt(expiry.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(a.SessionSecret))
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." +
		base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// sessionEmail returns the email from a valid, unexpired session
// cookie, or "" when there is none.
func (a *GoogleAuth) sessionEmail(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	payloadB64, sigB64, ok := strings.Cut(cookie.Value, ".")
	if !ok {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return ""
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(a.SessionSecret))
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return ""
	}
	email, expiryStr, ok := strings.Cut(string(payload), "|")
	if !ok {
		return ""
	}
	expiry, err := strconv.ParseInt(expiryStr, 10, 64)
	if err != nil || time.Now().Unix() > expiry {
		return ""
	}
	return email
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}
