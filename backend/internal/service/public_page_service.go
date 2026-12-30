package service

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/alwaysking/akmdlibrary/internal/model"
	"github.com/alwaysking/akmdlibrary/internal/repository"
	"github.com/alwaysking/akmdlibrary/internal/service/formula"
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
	publicDatabasePattern      = regexp.MustCompile(`(?ms)^[ \t]*<database\s+([^>]*)>[ \t]*\r?\n(.*?)^[ \t]*</database>[ \t]*$`)
	publicViewPattern          = regexp.MustCompile(`(?s)<view\s+([^>]*)>(.*?)</view>`)
	publicTagAttrPattern       = regexp.MustCompile(`([a-zA-Z_:][-a-zA-Z0-9_:.]*)="([^"]*)"`)
	publicViewSourcePattern    = regexp.MustCompile(`(?i)(\s(?:source|src)=")[^"]*(")`)
	publicViewColumnPattern    = regexp.MustCompile(`(?s)<column>.*?</column>`)
	publicViewRulePattern      = regexp.MustCompile(`(?s)<rule\s+[^>]*?/>`)
	publicViewFilterPattern    = regexp.MustCompile(`(?s)<source-filter\b[^>]*>.*?</source-filter>`)
	publicViewAdvancedPattern  = regexp.MustCompile(`(?s)<advanced-filter\b[^>]*?/>`)
	publicViewSortPattern      = regexp.MustCompile(`(?s)<sort>.*?</sort>`)
	publicViewLimitPattern     = regexp.MustCompile(`(?s)<limit>\d+</limit>`)
	publicSyncedMirrorPattern  = regexp.MustCompile(`(?m)^[ \t]*<sync-block\b[^>]*\/>[ \t]*$`)
	publicSyncedSourcePattern  = regexp.MustCompile(`(?ms)^[ \t]*<sync-block\b[^>]*>[ \t]*\n.*?^[ \t]*</sync-block>[ \t]*$`)
	publicFileContentPattern   = regexp.MustCompile(`(?m)^[ \t]*<content\s+file="[^"]*"\s+lang="[^"]*"\s*(?:/>|>.*?</content>)[ \t]*$`)
	publicBookmarkPattern      = regexp.MustCompile(`(?m)^[ \t]*(?:<book-mark\s+data-url="[^"]+"\s*></book-mark>|<!--\s*bookmark:https?://.+?\s*-->)[ \t]*$`)
	privatePageAssetPattern    = regexp.MustCompile(`(?i)(?:(?:[a-z][a-z0-9+.-]*:)?//[^/\s"'<>()]+)?/api/spaces/[^/\s"'<>()]+/pages/([a-f0-9]{32})/assets/([^\s"'<>()]+)`)
	privatePageLinkPattern     = regexp.MustCompile(`/s/[^/\s)"'<>]+/p/([a-f0-9]{32})(?:[/?#][^\s)"'<>]*)?`)
	blockedPageLinkPattern     = regexp.MustCompile(`\[([^\]\r\n]+)\]\(#public-page-link-unavailable(?:\s+"[^"]*")?\)`)
)

type PublicPageService struct {
	repo            *repository.PublicPageRepository
	spaceRepo       *repository.SpaceRepository
	pageService     *PageService
	databaseService *DatabaseService
	secret          []byte
	unlockLimiter   *LoginLimiter
	now             func() time.Time
}

func NewPublicPageService(
	repo *repository.PublicPageRepository,
	spaceRepo *repository.SpaceRepository,
	pageService *PageService,
	databaseService *DatabaseService,
	secret string,
) *PublicPageService {
	return &PublicPageService{
		repo:            repo,
		spaceRepo:       spaceRepo,
		pageService:     pageService,
		databaseService: databaseService,
		secret:          []byte(secret),
		unlockLimiter:   NewLoginLimiter(),
		now:             time.Now,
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

func (s *PublicPageService) EnrichPageTree(spaceSlug string, tree []*model.PageNode) error {
	publishedPageIDs, err := s.PublishedPageIDs(spaceSlug)
	if err != nil {
		return err
	}
	var markPublished func(nodes []*model.PageNode)
	markPublished = func(nodes []*model.PageNode) {
		for _, node := range nodes {
			node.IsPublished = publishedPageIDs[node.ID]
			if len(node.Children) > 0 {
				markPublished(node.Children)
			}
		}
	}
	markPublished(tree)
	return nil
}

func (s *PublicPageService) EnrichPages(spaceSlug string, pages []*model.Page) error {
	publishedPageIDs, err := s.PublishedPageIDs(spaceSlug)
	if err != nil {
		return err
	}
	for _, page := range pages {
		if page != nil {
			page.IsPublished = publishedPageIDs[page.ID]
		}
	}
	return nil
}

func (s *PublicPageService) PublishedPageIDs(spaceSlug string) (map[string]bool, error) {
	space, err := s.spaceRepo.GetBySlug(spaceSlug)
	if err != nil {
		return nil, err
	}
	return s.repo.ListPublishedPageIDs(space.ID)
}

func (s *PublicPageService) ListPublishedPages(spaceSlug string) ([]*model.Page, error) {
	space, err := s.spaceRepo.GetBySlug(spaceSlug)
	if err != nil {
		return nil, err
	}
	pageIDs, err := s.repo.ListPublishedPageIDsOrdered(space.ID)
	if err != nil {
		return nil, err
	}
	pages := make([]*model.Page, 0, len(pageIDs))
	for _, pageID := range pageIDs {
		page, err := s.pageService.GetReadOnlyByID(space.Slug, pageID)
		if err != nil {
			continue
		}
		page.IsPublished = true
		pages = append(pages, page)
	}
	return pages, nil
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

	content, databases, err := s.sanitizePublicContent(publicPage, space, root, target.Content)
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
		Databases:     databases,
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
) (string, map[string]model.PublicDatabase, error) {
	// Escape directives that may already exist in user-authored content before
	// emitting the server-generated public directives below.
	for _, directive := range []string{"public-link", "public-unavailable", "public-database"} {
		content = strings.ReplaceAll(content, "<"+directive, "&lt;"+directive)
	}

	databases := map[string]model.PublicDatabase{}
	content = publicDatabasePattern.ReplaceAllStringFunc(content, func(match string) string {
		parts := publicDatabasePattern.FindStringSubmatch(match)
		if len(parts) != 3 {
			return "<public-unavailable data-kind=\"content\"></public-unavailable>"
		}
		database, ok := s.resolvePublicDatabase(space.Slug, parts[1], parts[2])
		if !ok {
			return "<public-unavailable data-kind=\"content\"></public-unavailable>"
		}
		key := fmt.Sprintf("database-%d", len(databases)+1)
		databases[key] = database
		return "<public-database data-key=\"" + key + "\"></public-database>"
	})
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
	return s.rewriteContentAssetURLs(publicPage, space, root, content), databases, nil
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

func (s *PublicPageService) resolvePublicDatabase(
	spaceSlug string,
	blockAttrsText string,
	viewsMarkdown string,
) (model.PublicDatabase, bool) {
	if s.databaseService == nil {
		return model.PublicDatabase{}, false
	}
	blockAttrs := parsePublicTagAttributes(blockAttrsText)
	fallbackSource := blockAttrs["src"]
	if fallbackSource == "" {
		fallbackSource = blockAttrs["source"]
	}
	detailCache := map[string]*model.DatabaseDetail{}
	rowsCache := map[string]*model.DatabaseRowsResponse{}
	publicViews := make([]model.PublicDatabaseView, 0)
	var firstDetail *model.DatabaseDetail
	for _, match := range publicViewPattern.FindAllStringSubmatch(viewsMarkdown, -1) {
		if len(match) != 3 {
			continue
		}
		attrs := parsePublicTagAttributes(match[1])
		source := attrs["source"]
		if source == "" {
			source = attrs["src"]
		}
		if source == "" {
			source = fallbackSource
		}
		if source == "" {
			continue
		}
		detail := detailCache[source]
		if detail == nil {
			loadedDetail, err := s.databaseService.Get(spaceSlug, source)
			if err != nil {
				continue
			}
			detail = loadedDetail
			detailCache[source] = detail
			if firstDetail == nil {
				firstDetail = detail
			}
		}
		rows := rowsCache[source]
		if rows == nil {
			loadedRows, err := s.databaseService.ListRows(spaceSlug, source, 0, 0)
			if err != nil {
				continue
			}
			rows = loadedRows
			rowsCache[source] = rows
		}
		publicView, ok := buildPublicDatabaseView(match[0], detail, rows)
		if ok {
			publicViews = append(publicViews, publicView)
		}
	}
	if len(publicViews) == 0 {
		return model.PublicDatabase{}, false
	}
	defaultViewID := blockAttrs["view"]
	if defaultViewID == "" {
		defaultViewID = publicViews[0].ID
	} else {
		matched := false
		for _, view := range publicViews {
			if view.ID == defaultViewID {
				matched = true
				break
			}
		}
		if !matched {
			defaultViewID = publicViews[0].ID
		}
	}

	title := blockAttrs["title"]
	if title == "" && firstDetail != nil {
		title = firstDetail.Name
	}
	icon := blockAttrs["icon"]
	if icon == "" && firstDetail != nil {
		icon = firstDetail.Icon
	}
	return model.PublicDatabase{
		Title:         title,
		Icon:          icon,
		DefaultViewID: defaultViewID,
		Views:         publicViews,
	}, true
}

func buildPublicDatabaseView(
	viewMarkdown string,
	detail *model.DatabaseDetail,
	rows *model.DatabaseRowsResponse,
) (model.PublicDatabaseView, bool) {
	viewMatch := publicViewPattern.FindStringSubmatch(viewMarkdown)
	if len(viewMatch) != 3 {
		return model.PublicDatabaseView{}, false
	}
	view := parsePublicDatabaseView(viewMatch[1], viewMatch[2])

	columns := make([]model.DatabaseColumn, 0, len(detail.Columns))
	secretColumns := make(map[string]bool)
	columnByID := make(map[string]model.DatabaseColumn, len(detail.Columns))
	sanitizedColumnByID := make(map[string]model.DatabaseColumn, len(detail.Columns))
	for _, column := range detail.Columns {
		sanitized := column
		sanitized.Default = nil
		if column.Config != nil {
			sanitized.Config = make(map[string]any)
			for key, value := range column.Config {
				if _, allowed := publicDatabaseConfigKeys[key]; allowed {
					sanitized.Config[key] = value
				}
			}
		}
		if column.Type == "text" && boolConfigValue(column.Config, "secret") {
			secretColumns[column.ID] = true
		}
		columns = append(columns, sanitized)
		columnByID[column.ID] = column
		sanitizedColumnByID[column.ID] = sanitized
	}

	visibleColumns := make([]model.DatabaseColumn, 0, len(view.visiblePropertyIDs))
	visibleColumnSet := make(map[string]bool)
	for _, columnID := range view.visiblePropertyIDs {
		if column, ok := sanitizedColumnByID[columnID]; ok && !visibleColumnSet[columnID] {
			visibleColumns = append(visibleColumns, column)
			visibleColumnSet[columnID] = true
		}
	}
	if len(visibleColumns) == 0 {
		visibleColumns = append(visibleColumns, columns...)
		for _, column := range visibleColumns {
			visibleColumnSet[column.ID] = true
		}
	}
	outputColumns := append([]model.DatabaseColumn(nil), visibleColumns...)
	outputColumnSet := make(map[string]bool, len(outputColumns)+len(view.dependencyPropertyIDs))
	for _, column := range outputColumns {
		outputColumnSet[column.ID] = true
	}
	for _, columnID := range view.dependencyPropertyIDs {
		if column, ok := sanitizedColumnByID[columnID]; ok && !outputColumnSet[columnID] {
			outputColumns = append(outputColumns, column)
			outputColumnSet[columnID] = true
		}
	}
	hasSecretColumns := len(secretColumns) > 0

	projected := make([]publicDatabaseProjectedRow, 0, len(rows.Rows))
	for _, row := range rows.Rows {
		props := make(map[string]any, len(columns)*2)
		for _, column := range columns {
			value := row.Values[column.ID]
			props[column.ID] = value
			if column.Name != "" {
				props[column.Name] = value
			}
		}
		for _, column := range columns {
			if column.Type != "formula" {
				continue
			}
			var value any
			if hasSecretColumns {
				value = "••••••"
			} else {
				expr := fmt.Sprint(column.Config["formula"])
				evaluated, evalErr := formula.Eval(expr, props)
				if evalErr != nil {
					value = ""
				} else {
					value = evaluated
				}
			}
			props[column.ID] = value
			if column.Name != "" {
				props[column.Name] = value
			}
		}
		projected = append(projected, publicDatabaseProjectedRow{
			row:   row,
			props: props,
		})
	}
	projected = filterPublicDatabaseRows(projected, view, columnByID)
	sortPublicDatabaseRows(projected, view, columnByID)
	if view.limit > 0 && len(projected) > view.limit {
		projected = projected[:view.limit]
	}

	publicRows := make([]model.PublicDatabaseRow, 0, len(projected))
	for index, item := range projected {
		values := make(map[string]string, len(outputColumns))
		for _, column := range outputColumns {
			if secretColumns[column.ID] || (column.Type == "formula" && hasSecretColumns) {
				values[column.ID] = "••••••"
				continue
			}
			value := item.props[column.ID]
			if value == nil {
				values[column.ID] = ""
			} else {
				values[column.ID] = fmt.Sprint(value)
			}
		}
		publicRows = append(publicRows, model.PublicDatabaseRow{
			ID:     fmt.Sprintf("row-%d", index+1),
			Values: values,
		})
	}
	publicColumns := make([]model.DatabaseColumn, 0, len(outputColumns))
	for _, column := range outputColumns {
		sanitized := column
		if column.Config != nil {
			sanitized.Config = make(map[string]any, len(column.Config))
			for key, value := range column.Config {
				sanitized.Config[key] = value
			}
		}
		if sanitized.Type == "formula" {
			sanitized.Config["formula"] = fmt.Sprintf(`prop(%q)`, column.ID)
		}
		publicColumns = append(publicColumns, sanitized)
	}

	viewAttrs := parsePublicTagAttributes(viewMatch[1])
	return model.PublicDatabaseView{
		ID:           viewAttrs["id"],
		Type:         viewAttrs["type"],
		Name:         viewAttrs["name"],
		Icon:         viewAttrs["icon"],
		ViewMarkdown: sanitizePublicDatabaseView(viewMarkdown, view.visibleRules),
		Columns:      publicColumns,
		Rows:         publicRows,
	}, true
}

var publicDatabaseConfigKeys = map[string]struct{}{
	"align":             {},
	"checkbox_style":    {},
	"display_as":        {},
	"display_style":     {},
	"format":            {},
	"formula":           {},
	"groups":            {},
	"max_length":        {},
	"multiple":          {},
	"number_color":      {},
	"number_divide_by":  {},
	"number_show_value": {},
	"options":           {},
	"precision":         {},
	"required":          {},
	"secret":            {},
	"unit":              {},
}

func parsePublicTagAttributes(text string) map[string]string {
	attrs := make(map[string]string)
	for _, match := range publicTagAttrPattern.FindAllStringSubmatch(text, -1) {
		if len(match) != 3 {
			continue
		}
		attrs[match[1]] = html.UnescapeString(match[2])
	}
	return attrs
}

func boolConfigValue(config map[string]any, key string) bool {
	if config == nil {
		return false
	}
	value, ok := config[key].(bool)
	return ok && value
}

type publicDatabaseColumnRule struct {
	property string
	rawRule  string
	hidden   bool
}

type publicDatabaseFilterRule struct {
	property string
	op       string
	value    any
}

type publicDatabaseSortRule struct {
	property string
	desc     bool
}

type publicDatabaseViewConfig struct {
	viewType              string
	visibleRules          []string
	visiblePropertyIDs    []string
	dependencyPropertyIDs []string
	filters               []publicDatabaseFilterRule
	advancedFilter        map[string]any
	sorts                 []publicDatabaseSortRule
	limit                 int
}

type publicDatabaseProjectedRow struct {
	row   model.DatabaseRow
	props map[string]any
}

func parsePublicDatabaseView(attrsText, body string) publicDatabaseViewConfig {
	attrs := parsePublicTagAttributes(attrsText)
	view := publicDatabaseViewConfig{viewType: attrs["type"]}
	columnBlock := publicViewColumnPattern.FindString(body)
	for _, match := range publicViewRulePattern.FindAllString(columnBlock, -1) {
		attrs := parsePublicTagAttributes(match)
		property := attrs["property"]
		if property == "" {
			continue
		}
		hidden := strings.EqualFold(attrs["hidden"], "true")
		if !hidden {
			view.visibleRules = append(view.visibleRules, match)
			view.visiblePropertyIDs = append(view.visiblePropertyIDs, property)
		}
	}

	if filterBlock := publicViewFilterPattern.FindString(body); filterBlock != "" {
		for _, match := range publicViewRulePattern.FindAllString(filterBlock, -1) {
			attrs := parsePublicTagAttributes(match)
			if attrs["property"] == "" {
				continue
			}
			view.filters = append(view.filters, publicDatabaseFilterRule{
				property: attrs["property"],
				op:       attrs["op"],
				value:    decodePublicFilterValue(attrs["value"]),
			})
		}
	}
	if advanced := publicViewAdvancedPattern.FindString(body); advanced != "" {
		attrs := parsePublicTagAttributes(advanced)
		if raw := attrs["value"]; raw != "" {
			var decoded map[string]any
			if err := json.Unmarshal([]byte(raw), &decoded); err == nil {
				view.advancedFilter = decoded
			}
		}
	}
	if sortBlock := publicViewSortPattern.FindString(body); sortBlock != "" {
		for _, match := range publicViewRulePattern.FindAllString(sortBlock, -1) {
			attrs := parsePublicTagAttributes(match)
			if attrs["property"] == "" {
				continue
			}
			view.sorts = append(view.sorts, publicDatabaseSortRule{
				property: attrs["property"],
				desc:     attrs["dir"] == "desc",
			})
		}
	}
	if limitMatch := publicViewLimitPattern.FindStringSubmatch(body); len(limitMatch) == 2 {
		view.limit, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(limitMatch[0], "<limit>"), "</limit>"))
	}
	propertyForTag := func(tag string) string {
		match := regexp.MustCompile(`(?s)<` + regexp.QuoteMeta(tag) + `\b[^>]*?/?>`).FindString(body)
		return parsePublicTagAttributes(match)["property"]
	}
	if property := propertyForTag("group-by"); property != "" {
		view.dependencyPropertyIDs = append(view.dependencyPropertyIDs, property)
	}
	switch view.viewType {
	case "gallery":
		if property := propertyForTag("cover"); property != "" {
			view.dependencyPropertyIDs = append(view.dependencyPropertyIDs, property)
		}
	case "calendar":
		if property := propertyForTag("date"); property != "" {
			view.dependencyPropertyIDs = append(view.dependencyPropertyIDs, property)
		}
	case "timeline":
		if property := propertyForTag("start-date"); property != "" {
			view.dependencyPropertyIDs = append(view.dependencyPropertyIDs, property)
		}
		if property := propertyForTag("end-date"); property != "" {
			view.dependencyPropertyIDs = append(view.dependencyPropertyIDs, property)
		}
	}
	return view
}

func sanitizePublicDatabaseView(markdown string, visibleRules []string) string {
	columnBlock := "<column>\n" + strings.Join(visibleRules, "\n") + "\n</column>"
	if len(visibleRules) == 0 {
		columnBlock = ""
	}
	markdown = publicViewColumnPattern.ReplaceAllString(markdown, columnBlock)
	markdown = publicViewFilterPattern.ReplaceAllString(markdown, "")
	markdown = publicViewAdvancedPattern.ReplaceAllString(markdown, "")
	markdown = publicViewSortPattern.ReplaceAllString(markdown, "")
	markdown = publicViewLimitPattern.ReplaceAllString(markdown, "")
	return publicViewSourcePattern.ReplaceAllString(markdown, `$1$2`)
}

func decodePublicFilterValue(raw string) any {
	if raw == "" {
		return ""
	}
	if raw == "true" {
		return true
	}
	if raw == "false" {
		return false
	}
	if strings.HasPrefix(raw, "[") {
		var values []any
		if err := json.Unmarshal([]byte(raw), &values); err == nil {
			return values
		}
	}
	return raw
}

func filterPublicDatabaseRows(
	rows []publicDatabaseProjectedRow,
	view publicDatabaseViewConfig,
	columns map[string]model.DatabaseColumn,
) []publicDatabaseProjectedRow {
	if len(view.filters) == 0 && view.advancedFilter == nil {
		return rows
	}
	result := make([]publicDatabaseProjectedRow, 0, len(rows))
	for _, row := range rows {
		matchesFlat := true
		for _, filter := range view.filters {
			if !matchesPublicDatabaseFilter(row, filter, columns[filter.property]) {
				matchesFlat = false
				break
			}
		}
		if !matchesFlat {
			continue
		}
		if view.advancedFilter != nil && !matchesPublicAdvancedFilter(row, view.advancedFilter, columns) {
			continue
		}
		result = append(result, row)
	}
	return result
}

func matchesPublicAdvancedFilter(
	row publicDatabaseProjectedRow,
	group map[string]any,
	columns map[string]model.DatabaseColumn,
) bool {
	children, _ := group["children"].([]any)
	if len(children) == 0 {
		return true
	}
	op := fmt.Sprint(group["op"])
	for _, child := range children {
		node, _ := child.(map[string]any)
		matches := false
		if fmt.Sprint(node["type"]) == "group" {
			matches = matchesPublicAdvancedFilter(row, node, columns)
		} else if rule, ok := node["rule"].(map[string]any); ok {
			matches = matchesPublicDatabaseFilter(row, publicDatabaseFilterRule{
				property: fmt.Sprint(rule["property"]),
				op:       fmt.Sprint(rule["op"]),
				value:    rule["value"],
			}, columns[fmt.Sprint(rule["property"])])
		}
		if op == "or" && matches {
			return true
		}
		if op != "or" && !matches {
			return false
		}
	}
	return op != "or"
}

func matchesPublicDatabaseFilter(
	item publicDatabaseProjectedRow,
	filter publicDatabaseFilterRule,
	column model.DatabaseColumn,
) bool {
	raw := strings.TrimSpace(fmt.Sprint(item.props[filter.property]))
	if raw == "<nil>" {
		raw = ""
	}
	empty := raw == ""
	if column.Type == "multi_select" || column.Type == "linked" {
		empty = len(publicMultiValues(raw)) == 0
	}
	if filter.op == "is_empty" {
		return empty
	}
	if filter.op == "is_not_empty" {
		return !empty
	}
	if column.Type == "checkbox" {
		matched := raw == "true"
		if strings.EqualFold(fmt.Sprint(filter.value), "false") {
			matched = !matched
		}
		if filter.op == "not_equals" {
			return !matched
		}
		return matched
	}
	if column.Type == "select" || column.Type == "status" || column.Type == "multi_select" || column.Type == "person" {
		selected := publicFilterValues(filter.value)
		if len(selected) == 0 {
			return true
		}
		values := publicMultiValues(raw)
		matched := false
		for _, candidate := range selected {
			for _, value := range values {
				if value == candidate {
					matched = true
				}
			}
		}
		if filter.op == "not_equals" || filter.op == "not_contains" {
			return !matched
		}
		return matched
	}
	if column.Type == "date" || column.Type == "created_time" || column.Type == "last_edited_time" {
		return matchesPublicDateFilter(raw, filter.op, filter.value)
	}

	text := strings.ToLower(raw)
	needle := strings.ToLower(strings.TrimSpace(fmt.Sprint(filter.value)))
	if needle == "" || needle == "<nil>" {
		return true
	}
	switch filter.op {
	case "equals":
		return text == needle
	case "not_equals":
		return text != needle
	case "not_contains":
		return !strings.Contains(text, needle)
	case "starts_with":
		return strings.HasPrefix(text, needle)
	case "ends_with":
		return strings.HasSuffix(text, needle)
	default:
		return strings.Contains(text, needle)
	}
}

func publicFilterValues(value any) []string {
	switch typed := value.(type) {
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			out = append(out, fmt.Sprint(item))
		}
		return out
	case []string:
		return typed
	case string:
		if typed == "" {
			return nil
		}
		if strings.HasPrefix(typed, "[") {
			var decoded []any
			if err := json.Unmarshal([]byte(typed), &decoded); err == nil {
				return publicFilterValues(decoded)
			}
		}
		return strings.Split(typed, ",")
	default:
		if value == nil {
			return nil
		}
		return []string{fmt.Sprint(value)}
	}
}

func publicMultiValues(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "[") {
		var values []any
		if err := json.Unmarshal([]byte(raw), &values); err == nil {
			return publicFilterValues(values)
		}
	}
	if strings.Contains(raw, ",") {
		return strings.Split(raw, ",")
	}
	return []string{raw}
}

func matchesPublicDateFilter(raw, op string, value any) bool {
	date, ok := parsePublicFilterDate(raw)
	if !ok {
		return false
	}
	if op == "relative_to_today" {
		start, end := publicRelativeDateRange(fmt.Sprint(value))
		return !date.Before(start) && !date.After(end)
	}
	values := publicFilterValues(value)
	if op == "between" {
		if len(values) < 2 {
			return true
		}
		start, startOK := parsePublicFilterDate(values[0])
		end, endOK := parsePublicFilterDate(values[1])
		if !startOK || !endOK {
			return true
		}
		if end.Before(start) {
			start, end = end, start
		}
		return !date.Before(start) && !date.After(end)
	}
	targetRaw := ""
	if len(values) > 0 {
		targetRaw = values[0]
	}
	target, ok := parsePublicFilterDate(targetRaw)
	if !ok {
		return true
	}
	switch op {
	case "before":
		return date.Before(target)
	case "after":
		return date.After(target)
	case "on_or_before":
		return !date.After(target)
	case "on_or_after":
		return !date.Before(target)
	case "not_equals":
		return !date.Equal(target)
	default:
		return date.Equal(target)
	}
}

func parsePublicFilterDate(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch raw {
	case "date_shortcut:today":
		return today, true
	case "date_shortcut:tomorrow":
		return today.AddDate(0, 0, 1), true
	case "date_shortcut:yesterday":
		return today.AddDate(0, 0, -1), true
	case "date_shortcut:last_week":
		return today.AddDate(0, 0, -7), true
	case "date_shortcut:next_week":
		return today.AddDate(0, 0, 7), true
	case "date_shortcut:last_month":
		return addPublicCalendarMonths(today, -1), true
	case "date_shortcut:next_month":
		return addPublicCalendarMonths(today, 1), true
	}
	if seconds, err := strconv.ParseFloat(raw, 64); err == nil {
		whole := int64(seconds)
		parsed := time.Unix(whole, int64((seconds-float64(whole))*1e9))
		return time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, parsed.Location()), true
	}
	for _, layout := range []string{"2006-01-02", time.RFC3339Nano, "2006-01-02 15:04:05", time.RFC1123} {
		if parsed, err := time.ParseInLocation(layout, raw, now.Location()); err == nil {
			return time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, now.Location()), true
		}
	}
	return time.Time{}, false
}

func publicRelativeDateRange(value string) (time.Time, time.Time) {
	parts := strings.Split(value, "_")
	rawPrefix := ""
	if len(parts) > 0 {
		rawPrefix = parts[0]
	}
	count := 1
	unit := "week"
	if len(parts) > 1 {
		if parsed, err := strconv.Atoi(parts[1]); err == nil {
			count = max(1, parsed)
			if len(parts) > 2 {
				unit = parts[2]
			}
		} else {
			unit = parts[1]
		}
	}
	prefix := "this"
	if rawPrefix == "last" || rawPrefix == "next" || rawPrefix == "past" || rawPrefix == "future" {
		prefix = rawPrefix
	}
	switch unit {
	case "day", "month", "year":
	default:
		unit = "week"
	}

	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	end := start
	if prefix == "past" || prefix == "future" {
		days := count
		switch unit {
		case "month":
			days = 31 * count
		case "year":
			days = 366 * count
		case "week":
			days = 7 * count
		}
		if prefix == "past" {
			return start.AddDate(0, 0, -days), start
		}
		return start, start.AddDate(0, 0, days)
	}

	switch unit {
	case "week":
		weekday := (int(start.Weekday()) + 6) % 7
		start = start.AddDate(0, 0, -weekday)
		end = start.AddDate(0, 0, 6)
	case "month":
		start = time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, start.Location())
		end = start.AddDate(0, 1, -1)
	case "year":
		start = time.Date(start.Year(), time.January, 1, 0, 0, 0, 0, start.Location())
		end = time.Date(start.Year(), time.December, 31, 0, 0, 0, 0, start.Location())
	}
	shift := 0
	if prefix == "last" {
		shift = -1
	} else if prefix == "next" {
		shift = 1
	}
	if shift != 0 {
		switch unit {
		case "day":
			start = start.AddDate(0, 0, shift)
			end = start
		case "week":
			start = start.AddDate(0, 0, 7*shift)
			end = end.AddDate(0, 0, 7*shift)
		case "month":
			start = start.AddDate(0, shift, 0)
			end = start.AddDate(0, 1, -1)
		case "year":
			start = start.AddDate(shift, 0, 0)
			end = start.AddDate(1, 0, -1)
		}
	}
	return start, end
}

func addPublicCalendarMonths(date time.Time, months int) time.Time {
	target := time.Date(date.Year(), date.Month()+time.Month(months), 1, 0, 0, 0, 0, date.Location())
	lastDay := time.Date(target.Year(), target.Month()+1, 0, 0, 0, 0, 0, date.Location()).Day()
	day := date.Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(target.Year(), target.Month(), day, 0, 0, 0, 0, date.Location())
}

func sortPublicDatabaseRows(
	rows []publicDatabaseProjectedRow,
	view publicDatabaseViewConfig,
	columns map[string]model.DatabaseColumn,
) {
	if len(view.sorts) == 0 {
		return
	}
	sort.SliceStable(rows, func(i, j int) bool {
		for _, rule := range view.sorts {
			column := columns[rule.property]
			left := rows[i].props[rule.property]
			right := rows[j].props[rule.property]
			comparison := comparePublicDatabaseValues(left, right, column.Type)
			if comparison == 0 {
				continue
			}
			if rule.desc {
				return comparison > 0
			}
			return comparison < 0
		}
		return false
	})
}

func comparePublicDatabaseValues(left, right any, columnType string) int {
	leftText := fmt.Sprint(left)
	rightText := fmt.Sprint(right)
	if columnType == "number" {
		leftNumber, leftErr := strconv.ParseFloat(leftText, 64)
		rightNumber, rightErr := strconv.ParseFloat(rightText, 64)
		if leftErr == nil && rightErr == nil {
			switch {
			case leftNumber < rightNumber:
				return -1
			case leftNumber > rightNumber:
				return 1
			default:
				return 0
			}
		}
	}
	leftText = strings.ToLower(leftText)
	rightText = strings.ToLower(rightText)
	return strings.Compare(leftText, rightText)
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
