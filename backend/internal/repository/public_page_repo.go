package repository

import (
	"database/sql"
	"fmt"

	"github.com/alwaysking/akmdlibrary/internal/model"
)

type PublicPageRepository struct {
	db *sql.DB
}

func NewPublicPageRepository(db *sql.DB) *PublicPageRepository {
	return &PublicPageRepository{db: db}
}

func (r *PublicPageRepository) Create(publicPage *model.PublicPage) (*model.PublicPage, error) {
	result, err := r.db.Exec(
		`INSERT INTO public_pages (
			access_key, space_id, page_id, password_hash, allow_subpages, created_by
		) VALUES (?, ?, ?, ?, ?, ?)`,
		publicPage.AccessKey,
		publicPage.SpaceID,
		publicPage.PageID,
		publicPage.PasswordHash,
		publicPage.AllowSubpages,
		publicPage.CreatedBy,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create public page: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("failed to read public page id: %w", err)
	}
	return r.GetByID(id)
}

func (r *PublicPageRepository) GetByID(id int64) (*model.PublicPage, error) {
	row := r.db.QueryRow(
		`SELECT id, access_key, space_id, page_id, password_hash, allow_subpages,
			auth_version, created_by, created_at, updated_at
		FROM public_pages WHERE id = ?`,
		id,
	)
	return scanPublicPage(row)
}

func (r *PublicPageRepository) GetByAccessKey(accessKey string) (*model.PublicPage, error) {
	row := r.db.QueryRow(
		`SELECT id, access_key, space_id, page_id, password_hash, allow_subpages,
			auth_version, created_by, created_at, updated_at
		FROM public_pages WHERE access_key = ?`,
		accessKey,
	)
	return scanPublicPage(row)
}

func (r *PublicPageRepository) GetByPage(spaceID int, pageID string) (*model.PublicPage, error) {
	row := r.db.QueryRow(
		`SELECT id, access_key, space_id, page_id, password_hash, allow_subpages,
			auth_version, created_by, created_at, updated_at
		FROM public_pages WHERE space_id = ? AND page_id = ?`,
		spaceID,
		pageID,
	)
	return scanPublicPage(row)
}

func (r *PublicPageRepository) ListPublishedPageIDs(spaceID int) (map[string]bool, error) {
	orderedIDs, err := r.ListPublishedPageIDsOrdered(spaceID)
	if err != nil {
		return nil, err
	}
	pageIDs := make(map[string]bool, len(orderedIDs))
	for _, pageID := range orderedIDs {
		pageIDs[pageID] = true
	}
	return pageIDs, nil
}

func (r *PublicPageRepository) ListPublishedPageIDsOrdered(spaceID int) ([]string, error) {
	rows, err := r.db.Query(
		`SELECT page_id FROM public_pages WHERE space_id = ? ORDER BY created_at DESC, page_id ASC`,
		spaceID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list published pages: %w", err)
	}
	defer rows.Close()

	pageIDs := make([]string, 0)
	for rows.Next() {
		var pageID string
		if err := rows.Scan(&pageID); err != nil {
			return nil, fmt.Errorf("failed to scan published page id: %w", err)
		}
		pageIDs = append(pageIDs, pageID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate published pages: %w", err)
	}
	return pageIDs, nil
}

func (r *PublicPageRepository) UpdateSettings(
	id int64,
	passwordHash *string,
	allowSubpages *bool,
) (*model.PublicPage, error) {
	query := `UPDATE public_pages SET updated_at = CURRENT_TIMESTAMP`
	args := make([]any, 0, 5)
	if passwordHash != nil {
		query += `, password_hash = ?, auth_version = auth_version + 1`
		args = append(args, *passwordHash)
	}
	if allowSubpages != nil {
		query += `, allow_subpages = ?`
		args = append(args, *allowSubpages)
	}
	query += ` WHERE id = ?`
	args = append(args, id)

	if _, err := r.db.Exec(query, args...); err != nil {
		return nil, fmt.Errorf("failed to update public page: %w", err)
	}
	return r.GetByID(id)
}

func (r *PublicPageRepository) Delete(id int64) error {
	result, err := r.db.Exec(`DELETE FROM public_pages WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("failed to delete public page: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to read deleted public page count: %w", err)
	}
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPublicPage(row rowScanner) (*model.PublicPage, error) {
	publicPage := &model.PublicPage{}
	err := row.Scan(
		&publicPage.ID,
		&publicPage.AccessKey,
		&publicPage.SpaceID,
		&publicPage.PageID,
		&publicPage.PasswordHash,
		&publicPage.AllowSubpages,
		&publicPage.AuthVersion,
		&publicPage.CreatedBy,
		&publicPage.CreatedAt,
		&publicPage.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read public page: %w", err)
	}
	return publicPage, nil
}
