package service

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/alwaysking/akmdlibrary/internal/model"
	"github.com/alwaysking/akmdlibrary/internal/repository"
)

var (
	ErrPublicPageNotFound      = errors.New("public page not found")
	ErrPublicPasswordRequired  = errors.New("public page password required")
	ErrPublicInvalidPassword   = errors.New("invalid public page password")
	ErrPublicTooManyAttempts   = errors.New("too many public page unlock attempts")
	ErrPublicPasswordTooShort  = errors.New("public page password must contain 4 to 72 bytes")
	ErrPublicConflictingConfig = errors.New("password and clear_password cannot be set together")
)

const (
	publicAccessDuration = 12 * time.Hour
)

var (
	publicSubpagePattern       = regexp.MustCompile(`(?m)^[ \t]*<sub-page\s+data-id="([a-f0-9]{32})"\s*></sub-page>[ \t]*$`)
	publicLegacySubpagePattern = regexp.MustCompile(`(?m)^[ \t]*<!--\s*subpage:([a-f0-9]{32})\s*-->[ \t]*$`)
	publicPageRefPattern       = regexp.MustCompile(`(?m)^[ \t]*<page-ref\s+data-id="([a-f0-9]{32})"\s*></page-ref>[ \t]*$`)
	publicLegacyPageRefPattern = regexp.MustCompile(`(?m)^[ \t]*<!--\s*pageref:([a-f0-9]{32})\s*-->[ \t]*$`)
	publicDatabasePattern      = regexp.MustCompile(`(?ms)^[ \t]*<database\b[^>]*>[ \t]*\n.*?^[ \t]*</database>[ \t]*$`)
	publicSyncedMirrorPattern  = regexp.MustCompile(`(?m)^[ \t]*<sync-block\b[^>]*\/>[ \t]*$`)
	publicSyncedSourcePattern  = regexp.MustCompile(`(?ms)^[ \t]*<sync-block\b[^>]*>[ \t]*\n.*?^[ \t]*</sync-block>[ \t]*$`)
	publicFileContentPattern   = regexp.MustCompile(`(?m)^[ \t]*<content\s+file="[^"]*"\s+lang="[^"]*"\s*(?:/>|>.*?</content>)[ \t]*$`)
	publicBookmarkPattern      = regexp.MustCompile(`(?m)^[ \t]*(?:<book-mark\s+data-url="[^"]+"\s*></book-mark>|<!--\s*bookmark:https?://.+?\s*-->)[ \t]*$`)
	privatePageAssetPattern    = regexp.MustCompile(`(?i)(?:(?:[a-z][a-z0-9+.-]*:)?//[^/\s"'<>()]+)?/api/spaces/[^/\s"'<>()]+/pages/([a-f0-9]{32})/assets/([^\s"'<>()]+)`)
	privatePageLinkPattern     = regexp.MustCompile(`/s/[^/\s)"'<>]+/p/([a-f0-9]{32})(?:[/?#][^\s)"'<>]*)?`)
	blockedPageLinkPattern     = regexp.MustCompile(`\[([^\]\r\n]+)\]\(#public-page-link-unavailable(?:\s+"[^"]*")?\)`)
)

type PublicPageService struct {
	repo          *repository.PublicPageRepository
	spaceRepo     *repository.SpaceRepository
	pageService   *PageService
	secret        []byte
	unlockLimiter *LoginLimiter
	now           func() time.Time
}

func NewPublicPageService(
	repo *repository.PublicPageRepository,
	spaceRepo *repository.SpaceRepository,
	pageService *PageService,
	secret string,
) *PublicPageService {
	return &PublicPageService{
		repo:          repo,
		spaceRepo:     spaceRepo,
		pageService:   pageService,
		secret:        []byte(secret),
		unlockLimiter: NewLoginLimiter(),
		now:           time.Now,
	}
}

func (s *PublicPageService) GetSettings(spaceSlug, pageID string) (*model.PublicPageSettings, error) {
	space, page, err := s.resolvePrivatePage(spaceSlug, pageID)
	if err != nil {
		return nil, err
	}
	publicPage, err := s.repo.GetByPage(space.ID, page.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return &model.PublicPageSettings{}, nil
	}
	if err != nil {
		return nil, err
	}
	return publicPageSettings(publicPage), nil
}

func (s *PublicPageService) Publish(
	spaceSlug, pageID string,
	req *model.UpdatePublicPageRequest,
	userID int,
) (*model.PublicPageSettings, error) {
	if req.Password != nil && req.ClearPassword {
		return nil, ErrPublicConflictingConfig
	}
	space, page, err := s.resolvePrivatePage(spaceSlug, pageID)
	if err != nil {
		return nil, err
	}

	passwordHash, hasPasswordChange, err := s.preparePassword(req.Password, req.ClearPassword)
	if err != nil {
		return nil, err
	}

	publicPage, err := s.repo.GetByPage(space.ID, page.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if errors.Is(err, sql.ErrNoRows) {
		accessKey, keyErr := newPublicAccessKey()
		if keyErr != nil {
			return nil, keyErr
		}
		allowSubpages := false
		if req.AllowSubpages != nil {
			allowSubpages = *req.AllowSubpages
		}
		publicPage, err = s.repo.Create(&model.PublicPage{
			AccessKey:     accessKey,
			SpaceID:       space.ID,
			PageID:        page.ID,
			PasswordHash:  passwordHash,
			AllowSubpages: allowSubpages,
			CreatedBy:     userID,
		})
		if err != nil {
			return nil, err
		}
		return publicPageSettings(publicPage), nil
	}

	var passwordUpdate *string
	if hasPasswordChange {
		passwordUpdate = &passwordHash
	}
	var allowSubpagesUpdate *bool
	if req.AllowSubpages != nil {
		allowSubpagesUpdate = req.AllowSubpages
	}
	updated, err := s.repo.UpdateSettings(publicPage.ID, passwordUpdate, allowSubpagesUpdate)
	if err != nil {
		return nil, err
	}
	return publicPageSettings(updated), nil
}

func (s *PublicPageService) Unpublish(spaceSlug, pageID string) error {
	space, page, err := s.resolvePrivatePage(spaceSlug, pageID)
	if err != nil {
		return err
	}
	publicPage, err := s.repo.GetByPage(space.ID, page.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.repo.Delete(publicPage.ID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

func (s *PublicPageService) Info(accessKey, sessionToken string) (*model.PublicPageInfo, error) {
	publicPage, _, _, err := s.resolvePublicRoot(accessKey)
	if err != nil {
		return nil, err
	}
	unlocked := publicPage.PasswordHash == "" || s.verifySession(publicPage, sessionToken)
	return &model.PublicPageInfo{
		AccessKey:        publicPage.AccessKey,
		RequiresPassword: publicPage.PasswordHash != "",
		Unlocked:         unlocked,
	}, nil
}

func (s *PublicPageService) Unlock(
	accessKey, password, client string,
) (sessionToken string, retryAfter time.Duration, err error) {
	publicPage, _, _, resolveErr := s.resolvePublicRoot(accessKey)
	if resolveErr != nil {
		return "", 0, resolveErr
	}
	if publicPage.PasswordHash == "" {
		return "", 0, nil
	}
	if retryAfter = s.unlockLimiter.RetryAfter(accessKey, client); retryAfter > 0 {
		return "", retryAfter, ErrPublicTooManyAttempts
	}
	if bcrypt.CompareHashAndPassword([]byte(publicPage.PasswordHash), []byte(password)) != nil {
		s.unlockLimiter.RecordFailure(accessKey, client)
		return "", 0, ErrPublicInvalidPassword
	}
	s.unlockLimiter.RecordSuccess(accessKey, client)
	sessionToken, err = s.createSession(publicPage)
	return sessionToken, 0, err
}

func (s *PublicPageService) GetContent(accessKey, targetPageID, sessionToken string) (*model.PublicPageView, error) {
	publicPage, space, root, err := s.resolvePublicRoot(accessKey)
	if err != nil {
		return nil, err
	}
	if publicPage.PasswordHash != "" && !s.verifySession(publicPage, sessionToken) {
		return nil, ErrPublicPasswordRequired
	}

	target := root
	if targetPageID != "" && targetPageID != root.ID {
		target, err = s.pageService.GetReadOnlyByID(space.Slug, targetPageID)
		if err != nil {
			return nil, ErrPublicPageNotFound
		}
		if !publicPage.AllowSubpages || !isPublicDescendant(root, target) {
			return nil, ErrPublicPageNotFound
		}
	}

	content, err := s.sanitizePublicContent(publicPage, space, root, target.Content)
	if err != nil {
		return nil, err
	}
	path, err := s.pageService.GetDescendantPath(space.Slug, root, target)
	if err != nil {
		return nil, ErrPublicPageNotFound
	}
	breadcrumb := make([]model.PublicPageBreadcrumbItem, 0, len(path))
	for _, page := range path {
		breadcrumb = append(breadcrumb, model.PublicPageBreadcrumbItem{
			ID:    page.ID,
			Title: page.Title,
		})
	}
	view := &model.PublicPageView{
		Title:         target.Title,
		Icon:          s.rewritePublicAssetURL(publicPage, space, root, target.Icon),
		CoverURL:      s.rewritePublicAssetURL(publicPage, space, root, target.CoverURL),
		Content:       content,
		AllowSubpages: publicPage.AllowSubpages,
		IsRoot:        target.ID == root.ID,
		FullPage:      target.FullPage,
		IconLarge:     target.IconLarge,
		CoverOffset:   target.CoverOffset,
		Breadcrumb:    breadcrumb,
	}
	if target.ID != root.ID {
		view.ID = target.ID
	}
	return view, nil
}

func (s *PublicPageService) ResolveAsset(
	accessKey, targetPageID, sessionToken string,
) (spaceSlug string, pageID string, err error) {
	publicPage, space, root, err := s.resolvePublicRoot(accessKey)
	if err != nil {
		return "", "", err
	}
	if publicPage.PasswordHash != "" && !s.verifySession(publicPage, sessionToken) {
		return "", "", ErrPublicPasswordRequired
	}

	if targetPageID == root.ID {
		return space.Slug, root.ID, nil
	}
	if !publicPage.AllowSubpages {
		return "", "", ErrPublicPageNotFound
	}
	target, err := s.pageService.GetReadOnlyByID(space.Slug, targetPageID)
	if err != nil || !isPublicDescendant(root, target) {
		return "", "", ErrPublicPageNotFound
	}
	return space.Slug, target.ID, nil
}

func (s *PublicPageService) resolvePrivatePage(spaceSlug, pageID string) (*model.Space, *model.Page, error) {
	space, err := s.spaceRepo.GetBySlug(spaceSlug)
	if err != nil {
		return nil, nil, ErrPublicPageNotFound
	}
	page, err := s.pageService.GetReadOnlyByID(space.Slug, pageID)
	if err != nil {
		return nil, nil, ErrPublicPageNotFound
	}
	return space, page, nil
}

func (s *PublicPageService) resolvePublicRoot(
	accessKey string,
) (*model.PublicPage, *model.Space, *model.Page, error) {
	publicPage, err := s.repo.GetByAccessKey(accessKey)
	if err != nil {
		return nil, nil, nil, ErrPublicPageNotFound
	}
	space, err := s.spaceRepo.GetByID(publicPage.SpaceID)
	if err != nil {
		return nil, nil, nil, ErrPublicPageNotFound
	}
	root, err := s.pageService.GetReadOnlyByID(space.Slug, publicPage.PageID)
	if err != nil {
		return nil, nil, nil, ErrPublicPageNotFound
	}
	return publicPage, space, root, nil
}

func (s *PublicPageService) preparePassword(password *string, clear bool) (string, bool, error) {
	if clear {
		return "", true, nil
	}
	if password == nil {
		return "", false, nil
	}
	if len([]byte(*password)) < 4 || len([]byte(*password)) > 72 {
		return "", false, ErrPublicPasswordTooShort
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(*password), bcrypt.DefaultCost)
	if err != nil {
		return "", false, fmt.Errorf("failed to hash public page password: %w", err)
	}
	return string(hash), true, nil
}

func (s *PublicPageService) createSession(publicPage *model.PublicPage) (string, error) {
	expiresAt := s.now().Add(publicAccessDuration).Unix()
	payload := publicPage.AccessKey + ":" + strconv.Itoa(publicPage.AuthVersion) + ":" + strconv.FormatInt(expiresAt, 10)
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte(payload))
	signature := mac.Sum(nil)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func (s *PublicPageService) verifySession(publicPage *model.PublicPage, token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 2 || token == "" {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write(payload)
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return false
	}
	segments := strings.Split(string(payload), ":")
	if len(segments) != 3 {
		return false
	}
	authVersion, err := strconv.Atoi(segments[1])
	if err != nil {
		return false
	}
	expiresAt, err := strconv.ParseInt(segments[2], 10, 64)
	if err != nil {
		return false
	}
	return segments[0] == publicPage.AccessKey &&
		authVersion == publicPage.AuthVersion &&
		expiresAt > s.now().Unix()
}

func (s *PublicPageService) sanitizePublicContent(
	publicPage *model.PublicPage,
	space *model.Space,
	root *model.Page,
	content string,
) (string, error) {
	// Escape directives that may already exist in user-authored content before
	// emitting the server-generated public directives below.
	for _, directive := range []string{"public-link", "public-unavailable"} {
		content = strings.ReplaceAll(content, "<"+directive, "&lt;"+directive)
	}

	content = publicDatabasePattern.ReplaceAllString(content, "<public-unavailable data-kind=\"content\"></public-unavailable>")
	content = publicSyncedSourcePattern.ReplaceAllString(content, "<public-unavailable data-kind=\"content\"></public-unavailable>")
	content = publicSyncedMirrorPattern.ReplaceAllString(content, "<public-unavailable data-kind=\"content\"></public-unavailable>")
	content = publicFileContentPattern.ReplaceAllString(content, "<public-unavailable data-kind=\"content\"></public-unavailable>")
	content = publicBookmarkPattern.ReplaceAllString(content, "<public-unavailable data-kind=\"content\"></public-unavailable>")

	content = s.replacePublicReference(
		publicPage, space, root, content, publicSubpagePattern, "subpage", false,
	)
	content = s.replacePublicReference(
		publicPage, space, root, content, publicLegacySubpagePattern, "subpage", false,
	)
	content = s.replacePublicReference(
		publicPage, space, root, content, publicPageRefPattern, "page", true,
	)
	content = s.replacePublicReference(
		publicPage, space, root, content, publicLegacyPageRefPattern, "page", true,
	)
	content = s.rewriteContentPageLinks(publicPage, space, root, content)
	return s.rewriteContentAssetURLs(publicPage, space, root, content), nil
}

func (s *PublicPageService) replacePublicReference(
	publicPage *model.PublicPage,
	space *model.Space,
	root *model.Page,
	content string,
	pattern *regexp.Regexp,
	kind string,
	allowRoot bool,
) string {
	return pattern.ReplaceAllStringFunc(content, func(match string) string {
		submatches := pattern.FindStringSubmatch(match)
		if len(submatches) != 2 {
			return "<public-unavailable data-kind=\"" + kind + "\"></public-unavailable>"
		}
		targetID := submatches[1]
		target, err := s.pageService.GetReadOnlyByID(space.Slug, targetID)
		if err != nil {
			return "<public-unavailable data-kind=\"" + kind + "\"></public-unavailable>"
		}
		allowed := target.ID == root.ID && allowRoot
		if !allowed && publicPage.AllowSubpages {
			allowed = isPublicDescendant(root, target)
		}
		if !allowed {
			return "<public-unavailable data-kind=\"" + kind + "\"></public-unavailable>"
		}
		title := encodePublicDirectiveValue(target.Title)
		icon := encodePublicDirectiveValue(s.rewritePublicAssetURL(publicPage, space, root, target.Icon))
		return "<public-link data-kind=\"" + kind + "\" data-page-id=\"" + target.ID +
			"\" data-title=\"" + title + "\" data-icon=\"" + icon + "\"></public-link>"
	})
}

func (s *PublicPageService) rewritePublicAssetURL(
	publicPage *model.PublicPage,
	space *model.Space,
	root *model.Page,
	value string,
) string {
	if value == "" {
		return ""
	}
	if !privatePageAssetPattern.MatchString(value) {
		return value
	}
	return privatePageAssetPattern.ReplaceAllStringFunc(value, func(match string) string {
		if !strings.HasPrefix(match, "/api/") {
			return match
		}
		parts := privatePageAssetPattern.FindStringSubmatch(match)
		if len(parts) != 3 {
			return ""
		}
		targetID := parts[1]
		if !s.publicAssetTargetAllowed(publicPage, space, root, targetID) {
			return ""
		}
		return "/api/public-pages/" + publicPage.AccessKey + "/pages/" + targetID + "/assets/" + parts[2]
	})
}

func (s *PublicPageService) rewriteContentAssetURLs(
	publicPage *model.PublicPage,
	space *model.Space,
	root *model.Page,
	content string,
) string {
	return privatePageAssetPattern.ReplaceAllStringFunc(content, func(match string) string {
		if !strings.HasPrefix(match, "/api/") {
			return match
		}
		parts := privatePageAssetPattern.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		if !s.publicAssetTargetAllowed(publicPage, space, root, parts[1]) {
			return "#public-page-unavailable"
		}
		return "/api/public-pages/" + publicPage.AccessKey + "/pages/" + parts[1] + "/assets/" + parts[2]
	})
}

func (s *PublicPageService) rewriteContentPageLinks(
	publicPage *model.PublicPage,
	space *model.Space,
	root *model.Page,
	content string,
) string {
	rewritten := privatePageLinkPattern.ReplaceAllStringFunc(content, func(match string) string {
		parts := privatePageLinkPattern.FindStringSubmatch(match)
		if len(parts) != 2 {
			return "#public-page-link-unavailable"
		}
		targetID := parts[1]
		if !s.publicLinkTargetAllowed(publicPage, space, root, targetID) {
			return "#public-page-link-unavailable"
		}
		if targetID == root.ID {
			return "/public/" + publicPage.AccessKey
		}
		return "/public/" + publicPage.AccessKey + "/" + targetID
	})
	return blockedPageLinkPattern.ReplaceAllString(rewritten, "$1")
}

func (s *PublicPageService) publicAssetTargetAllowed(
	publicPage *model.PublicPage,
	space *model.Space,
	root *model.Page,
	targetID string,
) bool {
	if targetID == root.ID {
		return true
	}
	if !publicPage.AllowSubpages {
		return false
	}
	target, err := s.pageService.GetReadOnlyByID(space.Slug, targetID)
	return err == nil && isPublicDescendant(root, target)
}

func (s *PublicPageService) publicLinkTargetAllowed(
	publicPage *model.PublicPage,
	space *model.Space,
	root *model.Page,
	targetID string,
) bool {
	if targetID == root.ID {
		return true
	}
	if !publicPage.AllowSubpages {
		return false
	}
	target, err := s.pageService.GetReadOnlyByID(space.Slug, targetID)
	return err == nil && isPublicDescendant(root, target)
}

func isPublicDescendant(root, target *model.Page) bool {
	if root == nil || target == nil || root.ID == target.ID {
		return false
	}
	rootPath := filepath.ToSlash(root.FilePath)
	targetPath := filepath.ToSlash(target.FilePath)
	rootPrefix := strings.TrimSuffix(rootPath, ".md") + "/"
	return strings.HasPrefix(targetPath, rootPrefix) && strings.HasSuffix(targetPath, ".md")
}

func publicPageSettings(publicPage *model.PublicPage) *model.PublicPageSettings {
	return &model.PublicPageSettings{
		Published:     true,
		URL:           "/public/" + publicPage.AccessKey,
		AccessKey:     publicPage.AccessKey,
		HasPassword:   publicPage.PasswordHash != "",
		AllowSubpages: publicPage.AllowSubpages,
	}
}

func newPublicAccessKey() (string, error) {
	random := make([]byte, 24)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("failed to generate public page access key: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(random), nil
}

func encodePublicDirectiveValue(value string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}
