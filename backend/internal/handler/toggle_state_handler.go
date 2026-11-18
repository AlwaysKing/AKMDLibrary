package handler

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/alwaysking/akmdlibrary/internal/middleware"
	"github.com/alwaysking/akmdlibrary/internal/service"
	"github.com/go-chi/chi/v5"
)

type ToggleStateHandler struct {
	toggleService   *service.ToggleStateService
	pageService     *service.PageService
	databaseService *service.DatabaseService
	spaceService    *service.SpaceService
}

func NewToggleStateHandler(
	toggleService *service.ToggleStateService,
	pageService *service.PageService,
	databaseService *service.DatabaseService,
	spaceService *service.SpaceService,
) *ToggleStateHandler {
	return &ToggleStateHandler{
		toggleService:   toggleService,
		pageService:     pageService,
		databaseService: databaseService,
		spaceService:    spaceService,
	}
}

func (h *ToggleStateHandler) checkSpacePageAccess(w http.ResponseWriter, r *http.Request) (string, bool) {
	slug := chi.URLParam(r, "slug")
	userID := middleware.GetUserID(r)
	space, err := h.spaceService.GetBySlug(slug)
	if err != nil {
		http.Error(w, "Space not found", http.StatusNotFound)
		return "", false
	}
	if !h.spaceService.IsSpaceMember(space.ID, userID) {
		http.Error(w, "Access denied", http.StatusForbidden)
		return "", false
	}

	pageID := chi.URLParam(r, "id")
	if pageID == "" || len(pageID) > 300 {
		http.Error(w, "Invalid page id", http.StatusBadRequest)
		return "", false
	}
	if parts := strings.SplitN(pageID, ":", 2); len(parts) == 2 {
		if _, err := h.databaseService.GetRow(slug, parts[0], parts[1]); err != nil {
			http.Error(w, "Database row not found", http.StatusNotFound)
			return "", false
		}
	} else {
		repo, err := h.pageService.GetRepo(slug)
		if err != nil {
			http.Error(w, "Space not found", http.StatusNotFound)
			return "", false
		}
		if _, err := repo.GetByID(pageID); err != nil {
			http.Error(w, "Page not found", http.StatusNotFound)
			return "", false
		}
	}
	return pageID, true
}

func (h *ToggleStateHandler) List(w http.ResponseWriter, r *http.Request) {
	pageID, ok := h.checkSpacePageAccess(w, r)
	if !ok {
		return
	}
	userID := middleware.GetUserID(r)
	states, err := h.toggleService.List(userID, pageID)
	if err != nil {
		http.Error(w, "Failed to load toggle states", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(states)
}

func (h *ToggleStateHandler) Update(w http.ResponseWriter, r *http.Request) {
	pageID, ok := h.checkSpacePageAccess(w, r)
	if !ok {
		return
	}

	blockID := strings.TrimSpace(chi.URLParam(r, "blockId"))
	if blockID == "" || len(blockID) > 200 {
		http.Error(w, "Invalid block id", http.StatusBadRequest)
		return
	}
	slug := chi.URLParam(r, "slug")
	if !strings.Contains(pageID, ":") {
		repo, err := h.pageService.GetRepo(slug)
		if err != nil {
			http.Error(w, "Space not found", http.StatusNotFound)
			return
		}
		if _, err := repo.GetByID(pageID); err != nil {
			http.Error(w, "Page not found", http.StatusNotFound)
			return
		}
	}

	var req struct {
		Expanded *bool `json:"expanded"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Expanded == nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	userID := middleware.GetUserID(r)
	if err := h.toggleService.Update(userID, pageID, blockID, *req.Expanded); err != nil {
		http.Error(w, "Failed to update toggle state", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
