package repository

import (
	"fmt"
	"strings"
)

type ToggleStateRepository struct {
	db *DB
}

func NewToggleStateRepository(db *DB) *ToggleStateRepository {
	return &ToggleStateRepository{db: db}
}

func (r *ToggleStateRepository) ListByUserAndPage(userID int, pageID string) (map[string]bool, error) {
	rows, err := r.db.Query(
		`SELECT block_id, expanded FROM user_toggle_states WHERE user_id = ? AND page_id = ?`,
		userID,
		pageID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list toggle states: %w", err)
	}
	defer rows.Close()

	states := make(map[string]bool)
	for rows.Next() {
		var blockID string
		var expanded bool
		if err := rows.Scan(&blockID, &expanded); err != nil {
			return nil, fmt.Errorf("failed to scan toggle state: %w", err)
		}
		states[blockID] = expanded
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate toggle states: %w", err)
	}
	return states, nil
}

func (r *ToggleStateRepository) Upsert(userID int, pageID, blockID string, expanded bool) error {
	_, err := r.db.Exec(`
		INSERT INTO user_toggle_states (user_id, page_id, block_id, expanded, updated_at)
		VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, page_id, block_id) DO UPDATE SET
			expanded = excluded.expanded,
			updated_at = CURRENT_TIMESTAMP
	`, userID, pageID, blockID, expanded)
	if err != nil {
		return fmt.Errorf("failed to upsert toggle state: %w", err)
	}
	return nil
}

func (r *ToggleStateRepository) DeleteByPageIDs(pageIDs []string) error {
	if len(pageIDs) == 0 {
		return nil
	}

	const chunkSize = 500
	for start := 0; start < len(pageIDs); start += chunkSize {
		end := start + chunkSize
		if end > len(pageIDs) {
			end = len(pageIDs)
		}
		chunk := pageIDs[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]interface{}, len(chunk))
		for i, pageID := range chunk {
			args[i] = pageID
		}
		if _, err := r.db.Exec(
			fmt.Sprintf(`DELETE FROM user_toggle_states WHERE page_id IN (%s)`, placeholders),
			args...,
		); err != nil {
			return fmt.Errorf("failed to delete toggle states by page: %w", err)
		}
	}
	return nil
}
