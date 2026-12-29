package service

import (
	"errors"
	"testing"

	"github.com/alwaysking/akmdlibrary/internal/repository"
)

func newAuthServiceForTest(t *testing.T) *AuthService {
	t.Helper()
	db, err := repository.NewDB(t.TempDir())
	if err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	userRepo := repository.NewUserRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	return NewAuthService(userRepo, sessionRepo, "auth-service-test-secret")
}

func TestSessionRevocationInvalidatesAccessAndRefreshTokens(t *testing.T) {
	authService := newAuthServiceForTest(t)
	response, refreshToken, _, err := authService.Login("admin", "admin123", false)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, err := authService.VerifyToken(response.Token); err != nil {
		t.Fatalf("access token should be active: %v", err)
	}

	if err := authService.RevokeAccessToken(response.Token); err != nil {
		t.Fatalf("revoke access token: %v", err)
	}
	if _, err := authService.VerifyToken(response.Token); err == nil {
		t.Fatal("revoked access token was accepted")
	}
	if _, err := authService.VerifyRefreshToken(refreshToken); err == nil {
		t.Fatal("refresh token for the same revoked session was accepted")
	}

	response, refreshToken, _, err = authService.Login("admin", "admin123", false)
	if err != nil {
		t.Fatalf("second login: %v", err)
	}
	if err := authService.RevokeRefreshToken(refreshToken); err != nil {
		t.Fatalf("revoke refresh token: %v", err)
	}
	if _, err := authService.VerifyToken(response.Token); err == nil {
		t.Fatal("access token for the revoked refresh session was accepted")
	}
}

func TestPasswordChangeValidatesInputAndRevokesAllSessions(t *testing.T) {
	authService := newAuthServiceForTest(t)
	first, _, _, err := authService.Login("admin", "admin123", false)
	if err != nil {
		t.Fatalf("first login: %v", err)
	}
	second, _, _, err := authService.Login("admin", "admin123", true)
	if err != nil {
		t.Fatalf("second login: %v", err)
	}

	if err := authService.ChangePassword(1, "admin123", "short"); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("weak password error = %v, want ErrInvalidPassword", err)
	}
	if err := authService.ChangePassword(1, "admin123", "new-password-123"); err != nil {
		t.Fatalf("change password: %v", err)
	}
	for _, token := range []string{first.Token, second.Token} {
		if _, err := authService.VerifyToken(token); err == nil {
			t.Fatal("session survived password change")
		}
	}
	if _, _, _, err := authService.Login("admin", "admin123", false); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password login error = %v, want ErrInvalidCredentials", err)
	}
	if _, _, _, err := authService.Login("admin", "new-password-123", false); err != nil {
		t.Fatalf("new password login failed: %v", err)
	}
}

func TestUserResetAndDeleteRevokeSessions(t *testing.T) {
	authService := newAuthServiceForTest(t)
	userService := NewUserService(authService.userRepo, authService)

	first, _, _, err := authService.Login("admin", "admin123", false)
	if err != nil {
		t.Fatalf("login before reset: %v", err)
	}
	if err := userService.ResetPassword(1, "reset-password-123"); err != nil {
		t.Fatalf("reset password: %v", err)
	}
	if _, err := authService.VerifyToken(first.Token); err == nil {
		t.Fatal("session survived administrator password reset")
	}

	second, _, _, err := authService.Login("admin", "reset-password-123", false)
	if err != nil {
		t.Fatalf("login after reset: %v", err)
	}
	if err := userService.Delete(1); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	if _, err := authService.VerifyToken(second.Token); err == nil {
		t.Fatal("session survived user deletion")
	}
}
