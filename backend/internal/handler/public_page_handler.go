package handler

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/alwaysking/akmdlibrary/internal/middleware"
	"github.com/alwaysking/akmdlibrary/internal/model"
	"github.com/alwaysking/akmdlibrary/internal/service"
)

const publicPageMaxAgeSeconds = int(12 * time.Hour / time.Second)

type PublicPageHandler struct {
	publicService *service.PublicPageService
	assetService  *service.AssetService
}

func NewPublicPageHandler(
	publicService *service.PublicPageService,
	assetService *service.AssetService,
) *PublicPageHandler {
	return &PublicPageHandler{
		publicService: publicService,
		assetService:  assetService,
	}
}

func (h *PublicPageHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := h.publicService.GetSettings(
		chi.URLParam(r, "slug"),
		chi.URLParam(r, "id"),
	)
	if err != nil {
		writePublicJSONError(w, http.StatusNotFound, "not_found")
		return
	}
	writePublicJSON(w, http.StatusOK, settings)
}

func (h *PublicPageHandler) Publish(w http.ResponseWriter, r *http.Request) {
	var req model.UpdatePublicPageRequest
	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writePublicJSONError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	settings, err := h.publicService.Publish(
		chi.URLParam(r, "slug"),
		chi.URLParam(r, "id"),
		&req,
		middleware.GetUserID(r),
	)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrPublicPasswordTooShort):
			writePublicJSONError(w, http.StatusBadRequest, "invalid_password_length")
		case errors.Is(err, service.ErrPublicConflictingConfig):
			writePublicJSONError(w, http.StatusBadRequest, "invalid_request")
		case errors.Is(err, service.ErrPublicPageNotFound):
			writePublicJSONError(w, http.StatusNotFound, "not_found")
		default:
			writePublicJSONError(w, http.StatusInternalServerError, "publish_failed")
		}
		return
	}
	writePublicJSON(w, http.StatusOK, settings)
}

func (h *PublicPageHandler) Unpublish(w http.ResponseWriter, r *http.Request) {
	err := h.publicService.Unpublish(
		chi.URLParam(r, "slug"),
		chi.URLParam(r, "id"),
	)
	if err != nil {
		writePublicJSONError(w, http.StatusNotFound, "not_found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *PublicPageHandler) Info(w http.ResponseWriter, r *http.Request) {
	accessKey := chi.URLParam(r, "accessKey")
	info, err := h.publicService.Info(accessKey, publicSessionToken(r, accessKey))
	if err != nil {
		writePublicJSONError(w, http.StatusNotFound, "not_found")
		return
	}
	setPublicNoCacheHeaders(w)
	writePublicJSON(w, http.StatusOK, info)
}

func (h *PublicPageHandler) Unlock(w http.ResponseWriter, r *http.Request) {
	accessKey := chi.URLParam(r, "accessKey")
	var req struct {
		Password string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writePublicJSONError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	token, retryAfter, err := h.publicService.Unlock(
		accessKey,
		req.Password,
		requestClientIP(r),
	)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrPublicTooManyAttempts):
			retrySeconds := int(math.Ceil(retryAfter.Seconds()))
			if retrySeconds < 1 {
				retrySeconds = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(retrySeconds))
			writePublicJSONError(w, http.StatusTooManyRequests, "too_many_attempts")
		case errors.Is(err, service.ErrPublicInvalidPassword):
			writePublicJSONError(w, http.StatusUnauthorized, "invalid_password")
		default:
			writePublicJSONError(w, http.StatusNotFound, "not_found")
		}
		return
	}
	if token != "" {
		setPublicSessionCookie(w, r, accessKey, token, publicPageMaxAgeSeconds)
	}
	setPublicNoCacheHeaders(w)
	writePublicJSON(w, http.StatusOK, model.PublicPageUnlockResponse{Unlocked: true})
}

func (h *PublicPageHandler) Content(w http.ResponseWriter, r *http.Request) {
	h.content(w, r, false)
}

func (h *PublicPageHandler) SubpageContent(w http.ResponseWriter, r *http.Request) {
	h.content(w, r, true)
}

func (h *PublicPageHandler) content(w http.ResponseWriter, r *http.Request, isSubpage bool) {
	accessKey := chi.URLParam(r, "accessKey")
	targetPageID := ""
	if isSubpage {
		targetPageID = chi.URLParam(r, "pageID")
	}
	content, err := h.publicService.GetContent(
		accessKey,
		targetPageID,
		publicSessionToken(r, accessKey),
	)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrPublicPasswordRequired):
			writePublicJSONError(w, http.StatusUnauthorized, "password_required")
		case errors.Is(err, service.ErrPublicPageNotFound):
			writePublicJSONError(w, http.StatusNotFound, "not_found")
		default:
			writePublicJSONError(w, http.StatusInternalServerError, "load_failed")
		}
		return
	}
	setPublicNoCacheHeaders(w)
	writePublicJSON(w, http.StatusOK, content)
}

func (h *PublicPageHandler) ServeAsset(w http.ResponseWriter, r *http.Request) {
	accessKey := chi.URLParam(r, "accessKey")
	targetPageID := chi.URLParam(r, "pageID")
	assetPath := chi.URLParam(r, "*")
	spaceSlug, pageID, err := h.publicService.ResolveAsset(
		accessKey,
		targetPageID,
		publicSessionToken(r, accessKey),
	)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrPublicPasswordRequired):
			writePublicJSONError(w, http.StatusUnauthorized, "password_required")
		case errors.Is(err, service.ErrPublicPageNotFound):
			writePublicJSONError(w, http.StatusNotFound, "not_found")
		default:
			writePublicJSONError(w, http.StatusInternalServerError, "load_failed")
		}
		return
	}
	filePath, err := h.assetService.GetAssetPath(spaceSlug, pageID, assetPath)
	if err != nil {
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	serveUserFile(w, r, filePath, userFilesInlineMedia)
}

func publicSessionToken(r *http.Request, accessKey string) string {
	cookie, err := r.Cookie(publicSessionCookieName(accessKey))
	if err != nil {
		return ""
	}
	return cookie.Value
}

func setPublicSessionCookie(w http.ResponseWriter, r *http.Request, accessKey, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     publicSessionCookieName(accessKey),
		Value:    token,
		Path:     "/api/public-pages/" + accessKey,
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isSecureRequest(r),
	})
}

func publicSessionCookieName(accessKey string) string {
	return "akmd_public_" + accessKey
}

func setPublicNoCacheHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func writePublicJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writePublicJSONError(w http.ResponseWriter, status int, code string) {
	writePublicJSON(w, status, map[string]string{"error": code})
}
