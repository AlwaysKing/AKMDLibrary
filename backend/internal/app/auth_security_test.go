package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alwaysking/akmdlibrary/internal/model"
)

func TestLogoutRevokesAccessToken(t *testing.T) {
	application := newTestApplication(t)
	token := loginForAuthorizationTest(t, application, "admin", "admin123")

	if status := doTestRequest(t, application, http.MethodGet, "/api/auth/me", token, nil); status != http.StatusOK {
		t.Fatalf("me before logout status = %d, want %d", status, http.StatusOK)
	}
	if status := doTestRequest(t, application, http.MethodPost, "/api/auth/logout", token, nil); status != http.StatusOK {
		t.Fatalf("logout status = %d, want %d", status, http.StatusOK)
	}
	if status := doTestRequest(t, application, http.MethodGet, "/api/auth/me", token, nil); status != http.StatusUnauthorized {
		t.Fatalf("me after logout status = %d, want %d", status, http.StatusUnauthorized)
	}
}

func TestLoginRateLimit(t *testing.T) {
	application := newTestApplication(t)

	for attempt := 1; attempt <= 5; attempt++ {
		body, _ := json.Marshal(model.LoginRequest{Username: "admin", Password: "wrong-password"})
		status, _ := doAuthorizationTestRequest(t, application, http.MethodPost, "/api/auth/login", "", bytes.NewReader(body))
		if status != http.StatusUnauthorized {
			t.Fatalf("failed login %d status = %d, want %d", attempt, status, http.StatusUnauthorized)
		}
	}

	body, _ := json.Marshal(model.LoginRequest{Username: "admin", Password: "admin123"})
	request := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	application.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("blocked login status = %d, want %d", recorder.Code, http.StatusTooManyRequests)
	}
	if recorder.Header().Get("Retry-After") == "" {
		t.Fatal("blocked login did not include Retry-After")
	}
}
