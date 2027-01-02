package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

func testAuth() *GoogleAuth {
	return &GoogleAuth{
		ClientID:      "client-id",
		ClientSecret:  "client-secret",
		AllowedEmail:  "owner@example.com",
		SessionSecret: "session-secret",
	}
}

func TestAuthMiddleware(t *testing.T) {
	s := New(domain.SeedQuests())
	auth := testAuth()
	s.SetGoogleAuth(auth)
	handler := s.Handler()

	// 未認証のAPIは401、ページはログインへリダイレクト、/healthは開放
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/quests", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated API: expected 401, got %d", rec.Code)
	}
	// エクスポートもAPI扱いで401（フロントがfetchで受けてログインへ誘導する）
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/export", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated export: expected 401, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/auth/login" {
		t.Errorf("unauthenticated page: expected redirect to /auth/login, got %d %q",
			rec.Code, rec.Header().Get("Location"))
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("health: expected 200, got %d", rec.Code)
	}

	// 有効なセッションCookieで通る
	req := httptest.NewRequest(http.MethodGet, "/api/quests", nil)
	req.AddCookie(&http.Cookie{
		Name:  sessionCookieName,
		Value: auth.signSession("owner@example.com", time.Now().Add(time.Hour)),
	})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("authenticated API: expected 200, got %d", rec.Code)
	}

	// 許可外アカウント・期限切れ・改竄は通らない
	for name, value := range map[string]string{
		"other account": auth.signSession("other@example.com", time.Now().Add(time.Hour)),
		"expired":       auth.signSession("owner@example.com", time.Now().Add(-time.Hour)),
		"tampered":      auth.signSession("owner@example.com", time.Now().Add(time.Hour)) + "x",
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/quests", nil)
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: value})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: expected 401, got %d", name, rec.Code)
		}
	}
}

// fakeGoogle stands in for Google's token and userinfo endpoints.
func fakeGoogle(t *testing.T, email string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"access_token":"test-token","token_type":"Bearer"}`)
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"email":%q,"email_verified":true}`, email)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestAuthCallback(t *testing.T) {
	for _, tc := range []struct {
		email string
		want  int
	}{
		{"owner@example.com", http.StatusFound},
		{"other@example.com", http.StatusForbidden},
	} {
		google := fakeGoogle(t, tc.email)
		auth := testAuth()
		auth.endpoint = oauth2.Endpoint{
			AuthURL:  google.URL + "/auth",
			TokenURL: google.URL + "/token",
		}
		auth.userinfoURL = google.URL + "/userinfo"
		s := New(domain.SeedQuests())
		s.SetGoogleAuth(auth)

		req := httptest.NewRequest(http.MethodGet, "/auth/callback?code=abc&state=xyz", nil)
		req.AddCookie(&http.Cookie{Name: stateCookieName, Value: "xyz"})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("email %s: expected %d, got %d", tc.email, tc.want, rec.Code)
		}
		if tc.want == http.StatusFound {
			var session *http.Cookie
			for _, c := range rec.Result().Cookies() {
				if c.Name == sessionCookieName {
					session = c
				}
			}
			if session == nil || !session.HttpOnly {
				t.Errorf("session cookie missing or not HttpOnly: %+v", session)
			}
		}
	}

	// state不一致は400
	auth := testAuth()
	s := New(domain.SeedQuests())
	s.SetGoogleAuth(auth)
	req := httptest.NewRequest(http.MethodGet, "/auth/callback?code=abc&state=wrong", nil)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: "xyz"})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("state mismatch: expected 400, got %d", rec.Code)
	}
}

func TestAuthLoginRedirect(t *testing.T) {
	s := New(domain.SeedQuests())
	s.SetGoogleAuth(testAuth())
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("login: expected 302, got %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "https://accounts.google.com/") {
		t.Errorf("login redirect should go to Google, got %q", loc)
	}
}

func TestGoogleAuthValidate(t *testing.T) {
	if err := testAuth().Validate(); err != nil {
		t.Errorf("complete config: %v", err)
	}
	if err := (&GoogleAuth{ClientID: "x"}).Validate(); err == nil {
		t.Error("incomplete config should fail validation")
	}
}

func TestStaticFallback(t *testing.T) {
	s := New(domain.SeedQuests())
	for _, path := range []string{"/", "/some/spa/route"} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: expected 200, got %d", path, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("GET %s: Cache-Control = %q, want no-cache", path, cc)
		}
	}
}

func TestLogoutRequiresSameOriginPost(t *testing.T) {
	s := New(domain.SeedQuests())
	s.SetGoogleAuth(testAuth())
	handler := s.Handler()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/logout", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET logout: expected 405, got %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site POST logout: expected 403, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	// 204でリダイレクトしないこと。302だとfetchがログイン〜Google認可
	// まで追跡して即再ログインしてしまう（Issue #68の回帰防止）
	if rec.Code != http.StatusNoContent {
		t.Errorf("same-origin POST logout: expected 204, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Errorf("logout must not redirect, got Location %q", loc)
	}
	var cleared *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			cleared = c
		}
	}
	if cleared == nil {
		t.Fatal("logout: session cookie deletion missing")
	}
	if cleared.Value != "" || cleared.MaxAge >= 0 || cleared.Path != "/" || !cleared.HttpOnly {
		t.Errorf("logout: unexpected cookie deletion attrs: %+v", cleared)
	}
}

func TestStaticUnknownAPIAndAssetPaths404(t *testing.T) {
	s := New(domain.SeedQuests())
	for _, path := range []string{"/api/unknown", "/assets/missing.js"} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: expected 404, got %d", path, rec.Code)
		}
	}
}
