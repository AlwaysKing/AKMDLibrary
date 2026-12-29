package middleware

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/alwaysking/akmdlibrary/internal/service"
	"github.com/go-chi/chi/v5"
)

type contextKey string

const (
	UserIDKey            contextKey = "user_id"
	AssetTokenCookieName            = "akmd_asset_token"
)

type AuthMiddleware struct {
	authService  *service.AuthService
	spaceService *service.SpaceService
}

func NewAuthMiddleware(authService *service.AuthService, spaceService *service.SpaceService) *AuthMiddleware {
	return &AuthMiddleware{
		authService:  authService,
		spaceService: spaceService,
	}
}

func (m *AuthMiddleware) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		debug := isPageDebugPath(r.URL.Path)
		start := time.Now()
		if debug {
			log.Printf("[page-debug] auth.RequireAuth start path=%s hasAuthorization=%t remote=%s", r.URL.Path, r.Header.Get("Authorization") != "", r.RemoteAddr)
		}
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			if debug {
				log.Printf("[page-debug] auth.RequireAuth missing-authorization path=%s elapsed=%s", r.URL.Path, time.Since(start))
			}
			http.Error(w, "Authorization header required", http.StatusUnauthorized)
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || parts[0] != "Bearer" {
			if debug {
				log.Printf("[page-debug] auth.RequireAuth invalid-header path=%s elapsed=%s", r.URL.Path, time.Since(start))
			}
			http.Error(w, "Invalid authorization header format", http.StatusUnauthorized)
			return
		}

		if debug {
			log.Printf("[page-debug] auth.RequireAuth before-VerifyToken path=%s tokenBytes=%d elapsed=%s", r.URL.Path, len(parts[1]), time.Since(start))
		}
		userID, err := m.authService.VerifyToken(parts[1])
		if err != nil {
			if debug {
				log.Printf("[page-debug] auth.RequireAuth VerifyToken-error path=%s err=%v elapsed=%s", r.URL.Path, err, time.Since(start))
			}
			http.Error(w, "Invalid token", http.StatusUnauthorized)
			return
		}
		if debug {
			log.Printf("[page-debug] auth.RequireAuth VerifyToken-ok path=%s userID=%d elapsed=%s", r.URL.Path, userID, time.Since(start))
		}

		ctx := context.WithValue(r.Context(), UserIDKey, userID)
		next.ServeHTTP(w, r.WithContext(ctx))
		if debug {
			log.Printf("[page-debug] auth.RequireAuth done path=%s userID=%d elapsed=%s", r.URL.Path, userID, time.Since(start))
		}
	})
}

func (m *AuthMiddleware) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			http.Error(w, "Authorization header required", http.StatusUnauthorized)
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || parts[0] != "Bearer" {
			http.Error(w, "Invalid authorization header format", http.StatusUnauthorized)
			return
		}

		userID, err := m.authService.VerifyToken(parts[1])
		if err != nil {
			http.Error(w, "Invalid token", http.StatusUnauthorized)
			return
		}

		// Check if user is admin
		user, err := m.authService.Me(userID)
		if err != nil || user.Role != "admin" {
			http.Error(w, "Admin access required", http.StatusForbidden)
			return
		}

		ctx := context.WithValue(r.Context(), UserIDKey, userID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireSpaceReadAccess allows space members and global administrators to
// read space metadata and member lists. It must run after RequireAuth.
func (m *AuthMiddleware) RequireSpaceReadAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID := GetUserID(r)
		if userID == 0 {
			http.Error(w, "Authorization header required", http.StatusUnauthorized)
			return
		}

		if !m.authorizeSpaceRead(w, r, userID) {
			return
		}

		next.ServeHTTP(w, r)
	})
}

// RequireSpaceAssetAccess authenticates browser asset requests with either a
// Bearer access token or the dedicated HttpOnly asset cookie.
func (m *AuthMiddleware) RequireSpaceAssetAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := m.assetRequestUserID(r)
		if !ok {
			http.Error(w, "Invalid or missing asset credentials", http.StatusUnauthorized)
			return
		}
		if !m.authorizeSpaceRead(w, r, userID) {
			return
		}

		w.Header().Set("Cache-Control", "private, max-age=3600")
		ctx := context.WithValue(r.Context(), UserIDKey, userID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireUserAssetAccess authenticates user-owned media through the dedicated
// HttpOnly asset cookie or a Bearer token.
func (m *AuthMiddleware) RequireUserAssetAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := m.assetRequestUserID(r)
		if !ok {
			http.Error(w, "Invalid or missing asset credentials", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), UserIDKey, userID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (m *AuthMiddleware) authorizeSpaceRead(w http.ResponseWriter, r *http.Request, userID int) bool {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		http.Error(w, "Space slug required", http.StatusBadRequest)
		return false
	}

	space, err := m.spaceService.GetBySlug(slug)
	if err != nil {
		http.Error(w, "Space not found", http.StatusNotFound)
		return false
	}
	if m.spaceService.IsSpaceMember(space.ID, userID) {
		return true
	}

	user, err := m.authService.Me(userID)
	if err != nil || user.Role != "admin" {
		http.Error(w, "Access denied", http.StatusForbidden)
		return false
	}
	return true
}

func (m *AuthMiddleware) assetRequestUserID(r *http.Request) (int, bool) {
	if authHeader := r.Header.Get("Authorization"); authHeader != "" {
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || parts[0] != "Bearer" {
			return 0, false
		}
		userID, err := m.authService.VerifyToken(parts[1])
		return userID, err == nil
	}

	cookie, err := r.Cookie(AssetTokenCookieName)
	if err != nil || cookie.Value == "" {
		return 0, false
	}
	userID, err := m.authService.VerifyRefreshToken(cookie.Value)
	return userID, err == nil
}

// RequireSpaceEditAccess allows space editors and space administrators to
// change space content. It must run after RequireAuth.
func (m *AuthMiddleware) RequireSpaceEditAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID := GetUserID(r)
		if userID == 0 {
			http.Error(w, "Authorization header required", http.StatusUnauthorized)
			return
		}

		slug := chi.URLParam(r, "slug")
		if slug == "" {
			http.Error(w, "Space slug required", http.StatusBadRequest)
			return
		}

		space, err := m.spaceService.GetBySlug(slug)
		if err != nil {
			http.Error(w, "Space not found", http.StatusNotFound)
			return
		}
		role, ok := m.spaceService.MemberRole(space.ID, userID)
		if !ok {
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}
		if role != "editor" && role != "admin" {
			http.Error(w, "Read only", http.StatusForbidden)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func GetUserID(r *http.Request) int {
	if userID, ok := r.Context().Value(UserIDKey).(int); ok {
		return userID
	}
	return 0
}

func isPageDebugPath(path string) bool {
	return strings.HasPrefix(path, "/api/spaces/") &&
		strings.Contains(path, "/pages/") &&
		!strings.Contains(path, "/pages/starred") &&
		!strings.Contains(path, "/pages/recent")
}
