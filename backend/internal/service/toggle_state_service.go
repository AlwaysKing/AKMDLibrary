package service

import "github.com/alwaysking/akmdlibrary/internal/repository"

type ToggleStateService struct {
	repo *repository.ToggleStateRepository
}

func NewToggleStateService(repo *repository.ToggleStateRepository) *ToggleStateService {
	return &ToggleStateService{repo: repo}
}

func (s *ToggleStateService) List(userID int, pageID string) (map[string]bool, error) {
	return s.repo.ListByUserAndPage(userID, pageID)
}

func (s *ToggleStateService) Update(userID int, pageID, blockID string, expanded bool) error {
	return s.repo.Upsert(userID, pageID, blockID, expanded)
}
