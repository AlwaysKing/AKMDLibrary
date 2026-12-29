package model

import "time"

type PublicPage struct {
	ID            int64     `json:"-" db:"id"`
	AccessKey     string    `json:"access_key" db:"access_key"`
	SpaceID       int       `json:"-" db:"space_id"`
	PageID        string    `json:"-" db:"page_id"`
	PasswordHash  string    `json:"-" db:"password_hash"`
	AllowSubpages bool      `json:"allow_subpages" db:"allow_subpages"`
	AuthVersion   int       `json:"-" db:"auth_version"`
	CreatedBy     int       `json:"-" db:"created_by"`
	CreatedAt     time.Time `json:"created_at" db:"created_at"`
	UpdatedAt     time.Time `json:"updated_at" db:"updated_at"`
}

type PublicPageSettings struct {
	Published     bool   `json:"published"`
	URL           string `json:"url,omitempty"`
	AccessKey     string `json:"access_key,omitempty"`
	HasPassword   bool   `json:"has_password"`
	AllowSubpages bool   `json:"allow_subpages"`
}

type UpdatePublicPageRequest struct {
	Password      *string `json:"password"`
	ClearPassword bool    `json:"clear_password"`
	AllowSubpages *bool   `json:"allow_subpages"`
}

type PublicPageInfo struct {
	AccessKey        string `json:"access_key"`
	RequiresPassword bool   `json:"requires_password"`
	Unlocked         bool   `json:"unlocked"`
}

type PublicPageView struct {
	ID            string                     `json:"id,omitempty"`
	Title         string                     `json:"title"`
	Icon          string                     `json:"icon,omitempty"`
	CoverURL      string                     `json:"cover_url,omitempty"`
	Content       string                     `json:"content"`
	AllowSubpages bool                       `json:"allow_subpages"`
	IsRoot        bool                       `json:"is_root"`
	FullPage      bool                       `json:"full_page"`
	IconLarge     bool                       `json:"icon_large"`
	CoverOffset   int                        `json:"cover_offset"`
	Breadcrumb    []PublicPageBreadcrumbItem `json:"breadcrumb"`
}

type PublicPageBreadcrumbItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type PublicPageUnlockResponse struct {
	Unlocked bool `json:"unlocked"`
}
