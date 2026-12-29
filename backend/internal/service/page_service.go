package service

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alwaysking/akmdlibrary/internal/model"
	"github.com/alwaysking/akmdlibrary/internal/repository"
	"github.com/alwaysking/akmdlibrary/pkg/filesystem"
	"github.com/alwaysking/akmdlibrary/pkg/frontmatter"
	"github.com/alwaysking/akmdlibrary/pkg/uuidutil"
)

type PageService struct {
	docsDir string
	repos   map[string]*repository.PageRepository
	dbs     map[string]interface{ Close() error }
	mu      sync.RWMutex

	// pageLocks serializes read-modify-write sequences on a single page file.
	// Key: pageID (frontmatter id). Value: *sync.Mutex dedicated to that page.
	// Different pageIDs run fully in parallel; same pageID operations are
	// serialized to prevent racing reads from observing a half-written file
	// (which previously caused GetByID's repair branch to overwrite valid
	// content with empty frontmatter).
	pageLocks sync.Map

	// gitSync is optional; when set, file writes notify the worker so auto-commit
	// can pick them up. Safe to leave nil (default) — the hook becomes a no-op.
	gitSync *GitSyncWorker

	databaseTrashRestorer func(spaceSlug, trashRelPath string, trash frontmatter.DatabaseTrashData, spaceID int) (*model.Page, error)
	toggleStateRepo       *repository.ToggleStateRepository
}

// lockPage returns a deferred-call that unlocks the per-page mutex.
// Usage: defer s.lockPage(pageID)()
//
// All read-modify-write sequences on a page file MUST be wrapped with this
// to prevent concurrent writers from racing. The lock is process-local
// (sync.Mutex), keyed by pageID. Lock table grows lazily; entries are cheap
// (a *sync.Mutex pointer each) and can be ignored on page deletion.
func (s *PageService) lockPage(pageID string) func() {
	v, _ := s.pageLocks.LoadOrStore(pageID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return func() { mu.Unlock() }
}

// SetGitSyncWorker wires the auto-commit worker. Optional; call once at startup.
func (s *PageService) SetGitSyncWorker(w *GitSyncWorker) {
	s.gitSync = w
}

func (s *PageService) SetDatabaseTrashRestorer(restorer func(spaceSlug, trashRelPath string, trash frontmatter.DatabaseTrashData, spaceID int) (*model.Page, error)) {
	s.databaseTrashRestorer = restorer
}

func (s *PageService) SetToggleStateRepository(repo *repository.ToggleStateRepository) {
	s.toggleStateRepo = repo
}

// markGitDirty notifies the auto-commit worker (if configured) that this space
// has pending writes. Non-blocking and best-effort.
func (s *PageService) markGitDirty(spaceSlug string) {
	if s.gitSync == nil || spaceSlug == "" {
		return
	}
	s.gitSync.MarkDirty(spaceSlug)
}

func (s *PageService) MarkGitDirty(spaceSlug string) {
	s.markGitDirty(spaceSlug)
}

// diagReadFile reads a page file. The label argument is retained for log
// correlation but currently unused — kept so diagnostic logging can be
// re-enabled quickly if a future regression needs investigation.
func diagReadFile(label, filePath string) ([]byte, error) {
	return os.ReadFile(filePath)
}

// diagWriteFile writes a page file. The label argument is retained for log
// correlation but currently unused — kept so diagnostic logging can be
// re-enabled quickly if a future regression needs investigation.
func diagWriteFile(label, filePath string, content []byte) error {
	return os.WriteFile(filePath, content, 0644)
}

// resolveSpaceDir finds the actual directory for a space slug.
// Returns the full path and the actual directory name.
func (s *PageService) resolveSpaceDir(spaceSlug string) (string, string) {
	if spaceDir, ok := filesystem.PersonalWorkspacePath(s.docsDir, spaceSlug); ok {
		if info, err := os.Stat(spaceDir); err == nil && info.IsDir() {
			relDir, _ := filesystem.PersonalWorkspaceRelDir(spaceSlug)
			return spaceDir, relDir
		}
	}

	// Try exact slug match first
	exactPath := filepath.Join(s.docsDir, spaceSlug)
	if info, err := os.Stat(exactPath); err == nil && info.IsDir() {
		return exactPath, spaceSlug
	}

	// Scan directories and match by generated slug
	entries, err := os.ReadDir(s.docsDir)
	if err != nil {
		return "", ""
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		dirName := entry.Name()
		slug := strings.ToLower(dirName)
		slug = strings.ReplaceAll(slug, " ", "-")
		re := regexp.MustCompile("[^a-z0-9-]")
		slug = re.ReplaceAllString(slug, "")
		re2 := regexp.MustCompile("-+")
		slug = re2.ReplaceAllString(slug, "-")
		slug = strings.Trim(slug, "-")
		if slug == spaceSlug {
			return filepath.Join(s.docsDir, dirName), dirName
		}
	}
	return "", ""
}

func NewPageService(docsDir string) *PageService {
	return &PageService{
		docsDir: docsDir,
		repos:   make(map[string]*repository.PageRepository),
		dbs:     make(map[string]interface{ Close() error }),
	}
}

// getRepo returns the PageRepository for the given space slug.
// Opens the space's .cache.db if not already open.
func (s *PageService) getRepo(spaceSlug string) (*repository.PageRepository, error) {
	s.mu.RLock()
	repo, ok := s.repos[spaceSlug]
	s.mu.RUnlock()
	if ok {
		return repo, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// Double-check after acquiring write lock
	if repo, ok := s.repos[spaceSlug]; ok {
		return repo, nil
	}

	// Resolve actual directory name (slug may differ from dir name)
	spaceDir, _ := s.resolveSpaceDir(spaceSlug)
	if spaceDir == "" {
		return nil, fmt.Errorf("space directory not found for slug: %s", spaceSlug)
	}

	db, err := repository.OpenSpaceDB(spaceDir)
	if err != nil {
		return nil, fmt.Errorf("failed to open space database: %w", err)
	}

	repo = repository.NewPageRepository(db)
	s.repos[spaceSlug] = repo
	s.dbs[spaceSlug] = db
	return repo, nil
}

// GetRepo 公开 getRepo，给 claude manager 用来按 spaceSlug 取 pageRepo（每个 space 一个 db）。
func (s *PageService) GetRepo(spaceSlug string) (*repository.PageRepository, error) {
	return s.getRepo(spaceSlug)
}

// CloseAll closes all open space database connections.
func (s *PageService) CloseAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, db := range s.dbs {
		db.Close()
	}
	s.repos = make(map[string]*repository.PageRepository)
	s.dbs = make(map[string]interface{ Close() error })
}

// RebuildCache closes the space's cache DB, deletes it, and rebuilds from filesystem.
func (s *PageService) RebuildCache(spaceSlug string) error {
	spaceDir, _ := s.resolveSpaceDir(spaceSlug)
	if spaceDir == "" {
		return fmt.Errorf("space directory not found for slug: %s", spaceSlug)
	}

	// Close existing connection and remove from memory
	s.mu.Lock()
	if db, ok := s.dbs[spaceSlug]; ok {
		db.Close()
		delete(s.dbs, spaceSlug)
		delete(s.repos, spaceSlug)
	}
	s.mu.Unlock()

	// Delete the cache DB file
	cachePath := filepath.Join(spaceDir, ".cache.db")
	os.Remove(cachePath)

	// Re-scan and rebuild: open new DB, scan tree, enrich
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return err
	}

	scanner := filesystem.NewScanner(s.docsDir)
	nodes, err := scanner.ScanPageTree(spaceSlug)
	if err != nil {
		return err
	}

	// Create cache entries for all pages
	s.rebuildNodes(nodes, repo)
	return nil
}

func (s *PageService) rebuildNodes(nodes []*model.PageNode, repo *repository.PageRepository) {
	for _, node := range nodes {
		if node.FilePath != "" {
			// Read frontmatter to get or assign UUID
			pageID := s.ensurePageUUID(node.FilePath)

			created, err := repo.Create(&model.Page{
				ID:        pageID,
				Title:     node.Title,
				FilePath:  node.FilePath,
				Icon:      node.Icon,
				FullPage:  boolValue(node.FullPage),
				IsLocked:  boolValue(node.IsLocked),
				IsStarred: boolValue(node.IsStarred),
				SortOrder: float64(time.Now().UnixNano()),
			})
			if err == nil {
				node.ID = created.ID
			}
		}
		if len(node.Children) > 0 {
			s.rebuildNodes(node.Children, repo)
		}
	}
}

// ensurePageUUID reads a .md file's frontmatter and ensures it has a UUID.
// If the frontmatter already has an `id`, returns it.
// If not, generates a new UUID, writes it into the frontmatter, and returns it.
func (s *PageService) ensurePageUUID(relPath string) string {
	absPath := filepath.Join(s.docsDir, relPath)
	raw, err := diagReadFile("ensurePageUUID", absPath)
	if err != nil {
		return uuidutil.NewPageID()
	}

	fm, body, _ := frontmatter.Parse(raw)
	if fm.ID != "" {
		return fm.ID
	}

	// Generate and write UUID into frontmatter
	fm.ID = uuidutil.NewPageID()
	assembled := frontmatter.Render(fm, body)
	diagWriteFile("ensurePageUUID", absPath, assembled)
	return fm.ID
}

// --- Helper methods ---

func (s *PageService) resolveCoverURL(spaceSlug string, pageID string, coverPath string) string {
	if coverPath == "" {
		return ""
	}
	if strings.HasPrefix(coverPath, "./_assets/") {
		assetPart := strings.TrimPrefix(coverPath, "./_assets/")
		return fmt.Sprintf("/api/spaces/%s/pages/%s/assets/%s", spaceSlug, pageID, assetPart)
	}
	return coverPath
}

func (s *PageService) toRelativeCover(coverURL string) string {
	if coverURL == "" {
		return ""
	}
	idx := strings.Index(coverURL, "/assets/")
	if idx != -1 {
		assetPart := coverURL[idx+len("/assets/"):]
		return "./_assets/" + assetPart
	}
	return coverURL
}

// cleanupLocalAsset removes a local asset file (icon image) from a page's _assets directory.
func (s *PageService) cleanupLocalAsset(spaceSlug string, pageFilePath string, iconURL string) {
	var assetPart string
	if strings.HasPrefix(iconURL, "/api/spaces/") {
		idx := strings.Index(iconURL, "/assets/")
		if idx == -1 {
			return
		}
		assetPart = iconURL[idx+len("/assets/"):]
	} else if strings.HasPrefix(iconURL, "./_assets/") {
		assetPart = strings.TrimPrefix(iconURL, "./_assets/")
	} else {
		return // not a local asset
	}

	pageDir := filepath.Dir(pageFilePath)
	absAssetPath := filepath.Join(s.docsDir, pageDir, "_assets", assetPart)

	// Safety: ensure path is under docs dir
	absDocsDir, err := filepath.Abs(s.docsDir)
	if err != nil {
		return
	}
	absResolved, err := filepath.Abs(absAssetPath)
	if err != nil {
		return
	}
	if !strings.HasPrefix(absResolved, absDocsDir) {
		return
	}

	// Remove the file and its parent uuid directory if empty
	os.Remove(absResolved)
	parentDir := filepath.Dir(absResolved)
	if entries, err := os.ReadDir(parentDir); err == nil && len(entries) == 0 {
		os.Remove(parentDir)
	}
}

func (s *PageService) resolveUniqueTitle(dir string, title string, skipDir string) string {
	baseTitle := title
	counter := 2
	for {
		candidateFile := filepath.Join(dir, title+".md")
		candidateDir := filepath.Join(dir, title)
		if candidateDir == skipDir {
			title = fmt.Sprintf("%s %d", baseTitle, counter)
			counter++
			continue
		}
		if _, err := os.Stat(candidateFile); os.IsNotExist(err) {
			if _, err := os.Stat(candidateDir); os.IsNotExist(err) {
				break
			}
		}
		title = fmt.Sprintf("%s %d", baseTitle, counter)
		counter++
	}
	return title
}

// --- Core methods ---

func (s *PageService) GetTree(spaceSlug string) ([]*model.PageNode, error) {
	scanner := filesystem.NewScanner(s.docsDir)
	return scanner.ScanPageTree(spaceSlug)
}

func (s *PageService) EnrichTreeWithDB(spaceSlug string, nodes []*model.PageNode) {
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return
	}

	dbPages, err := repo.ListAll()
	if err != nil {
		return
	}

	pathMap := make(map[string]*model.Page)
	for _, p := range dbPages {
		pathMap[p.FilePath] = p
	}

	s.enrichNodes(spaceSlug, nodes, pathMap, repo)
	sortNodesByOrder(nodes)
}

func (s *PageService) enrichNodes(spaceSlug string, nodes []*model.PageNode, pathMap map[string]*model.Page, repo *repository.PageRepository) {
	for _, node := range nodes {
		if node.FilePath != "" {
			if page, ok := pathMap[node.FilePath]; ok {
				// frontmatter 是元数据的真相源，扫描时已经读到，这里把差异回填到缓存行
				page = s.syncPageMetaFromNode(repo, page, node)
				pathMap[node.FilePath] = page
				node.ID = page.ID
				if page.Icon != "" {
					node.Icon = page.Icon
				}
				if page.SortOrder != 0 {
					node.SortOrder = page.SortOrder
				}
				if page.Title != "" {
					node.Title = page.Title
				}
				applyPageMetaToNode(node, page)
			} else {
				// Ensure the .md file has a UUID in frontmatter
				pageID := s.ensurePageUUID(node.FilePath)

				if stale, err := repo.GetByID(pageID); err == nil {
					// 缓存行还在但路径对不上：文件被外部改名/移动了（git 同步、Finder 改名）。
					// 旧路径的文件已不在磁盘上，就把行修正到真实文件上，否则该页读到不存在的
					// 文件会一直 404；旧路径的文件仍在，说明这是另一份同 ID 的副本，保持原行不动。
					if _, statErr := os.Stat(filepath.Join(s.docsDir, stale.FilePath)); os.IsNotExist(statErr) {
						oldPath := stale.FilePath
						title := node.Title
						if err := repo.UpdateFilePath(pageID, node.FilePath); err != nil {
							log.Printf("warning: failed to heal page path %s (%s -> %s): %v", pageID, oldPath, node.FilePath, err)
						} else {
							if updated, err := repo.UpdateMeta(pageID, &model.UpdatePageMetaRequest{Title: &title}); err == nil {
								stale = updated
							} else {
								// UpdateMeta 失败时只改内存态路径，元数据等下次拉树回填
								stale.FilePath = node.FilePath
							}
							node.ID = pageID
							if stale.Icon != "" {
								node.Icon = stale.Icon
							}
							if stale.SortOrder != 0 {
								node.SortOrder = stale.SortOrder
							}
							pathMap[node.FilePath] = stale
							applyPageMetaToNode(node, stale)
							log.Printf("healed stale page path %s: %s -> %s", pageID, oldPath, node.FilePath)
						}
					} else {
						// 两份文件带同一个 frontmatter id（应用外复制），保留已有行，不抢占
						node.ID = pageID
						log.Printf("warning: duplicate page id %s: cache row keeps %s, file %s shares the same id", pageID, stale.FilePath, node.FilePath)
					}
				} else if created, err := repo.Create(&model.Page{
					ID:        pageID,
					Title:     node.Title,
					FilePath:  node.FilePath,
					Icon:      node.Icon,
					FullPage:  boolValue(node.FullPage),
					IsLocked:  boolValue(node.IsLocked),
					IsStarred: boolValue(node.IsStarred),
					SortOrder: float64(time.Now().UnixNano()),
				}); err == nil {
					node.ID = created.ID
					pathMap[node.FilePath] = created
					applyPageMetaToNode(node, created)
				}
			}
		}

		if len(node.Children) > 0 {
			s.enrichNodes(spaceSlug, node.Children, pathMap, repo)
		}
	}
}

// syncPageMetaFromNode pushes the frontmatter values that the file explicitly
// declares onto the cached page row, and returns the refreshed row. Only fields
// present in the file are applied, so a row whose value has no frontmatter
// counterpart is left untouched; when nothing differs no write happens.
func (s *PageService) syncPageMetaFromNode(repo *repository.PageRepository, page *model.Page, node *model.PageNode) *model.Page {
	req := &model.UpdatePageMetaRequest{}
	changed := false
	if node.Icon != "" && node.Icon != page.Icon {
		icon := node.Icon
		req.Icon = &icon
		changed = true
	}
	if node.FullPage != nil && *node.FullPage != page.FullPage {
		req.FullPage = node.FullPage
		changed = true
	}
	if node.IsLocked != nil && *node.IsLocked != page.IsLocked {
		req.IsLocked = node.IsLocked
		changed = true
	}
	if node.IsStarred != nil && *node.IsStarred != page.IsStarred {
		req.IsStarred = node.IsStarred
		changed = true
	}
	if !changed {
		return page
	}

	updated, err := repo.UpdateMeta(page.ID, req)
	if err != nil {
		log.Printf("Warning: failed to sync page meta from frontmatter: %v", err)
		return page
	}
	return updated
}

// applyPageMetaToNode writes the cached page row's metadata onto a tree node, so
// the tree carries the same flags (star / lock / full page) as the row.
func applyPageMetaToNode(node *model.PageNode, page *model.Page) {
	fullPage := page.FullPage
	node.FullPage = &fullPage
	isLocked := page.IsLocked
	node.IsLocked = &isLocked
	isStarred := page.IsStarred
	node.IsStarred = &isStarred
}

// boolValue dereferences an optional frontmatter flag.
func boolValue(v *bool) bool {
	return v != nil && *v
}

// seedPageMetaFromFile fills a cache row with the metadata its page file
// declares. frontmatter is the source of truth and the cache row is a derived
// copy, so every insert path backed by a file (重建缓存、恢复回收站、复制文档)
// must fill these the same way — otherwise the rebuilt cache silently drops the
// flags and the star list goes empty.
func (s *PageService) seedPageMetaFromFile(page *model.Page, relPath string) {
	raw, err := diagReadFile("seedPageMetaFromFile", filepath.Join(s.docsDir, relPath))
	if err != nil {
		return
	}
	fm, _, _ := frontmatter.Parse(raw)
	page.Icon = fm.Icon
	page.FullPage = boolValue(fm.FullPage)
	page.IsLocked = boolValue(fm.Locked)
	page.IsStarred = boolValue(fm.Starred)
}

// sortNodesByOrder recursively sorts page nodes by sort_order ASC.
func sortNodesByOrder(nodes []*model.PageNode) {
	sort.Slice(nodes, func(i, j int) bool {
		return nodes[i].SortOrder < nodes[j].SortOrder
	})
	for _, node := range nodes {
		if len(node.Children) > 0 {
			sortNodesByOrder(node.Children)
		}
	}
}

func (s *PageService) GetByID(spaceSlug string, pageID string) (*model.Page, error) {
	return s.getByID(spaceSlug, pageID, true)
}

// GetReadOnlyByID reads a page without updating recent access or repairing cached
// file state. Public page requests must not mutate private workspace metadata.
func (s *PageService) GetReadOnlyByID(spaceSlug string, pageID string) (*model.Page, error) {
	return s.getByID(spaceSlug, pageID, false)
}

// GetDescendantPath returns root followed by each intermediate page up to target.
// It only reads cached page metadata and does not mutate page files or recent access.
func (s *PageService) GetDescendantPath(
	spaceSlug string,
	root *model.Page,
	target *model.Page,
) ([]*model.Page, error) {
	if root == nil || target == nil {
		return nil, errors.New("page path endpoints are required")
	}
	if root.ID == target.ID {
		return []*model.Page{root}, nil
	}

	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return nil, err
	}
	pages, err := repo.ListAll()
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]*model.Page, len(pages))
	for _, page := range pages {
		byPath[filepath.ToSlash(page.FilePath)] = page
	}

	rootPath := filepath.ToSlash(root.FilePath)
	targetPath := filepath.ToSlash(target.FilePath)
	rootDir := strings.TrimSuffix(rootPath, ".md")
	prefix := rootDir + "/"
	if !strings.HasPrefix(targetPath, prefix) || !strings.HasSuffix(targetPath, ".md") {
		return nil, errors.New("target page is not a descendant")
	}

	path := []*model.Page{root}
	relativePath := strings.TrimPrefix(targetPath, prefix)
	currentDir := rootDir
	for _, segment := range strings.Split(relativePath, "/") {
		if segment == "" {
			return nil, errors.New("invalid descendant path")
		}
		name := strings.TrimSuffix(segment, ".md")
		currentDir += "/" + name
		page, ok := byPath[currentDir+".md"]
		if !ok {
			return nil, fmt.Errorf("page path is incomplete at %s", segment)
		}
		path = append(path, page)
	}
	if path[len(path)-1].ID != target.ID {
		return nil, errors.New("target page path does not match page id")
	}
	return path, nil
}

func (s *PageService) getByID(spaceSlug string, pageID string, sideEffects bool) (*model.Page, error) {
	start := time.Now()
	log.Printf("[page-debug] service.GetByID waiting-page-lock slug=%s pageID=%s", spaceSlug, pageID)
	unlock := s.lockPage(pageID)
	defer unlock()
	log.Printf("[page-debug] service.GetByID page-lock-acquired slug=%s pageID=%s elapsed=%s", spaceSlug, pageID, time.Since(start))

	log.Printf("[page-debug] service.GetByID before-getRepo slug=%s pageID=%s elapsed=%s", spaceSlug, pageID, time.Since(start))
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		log.Printf("[page-debug] service.GetByID getRepo-error slug=%s pageID=%s err=%v elapsed=%s", spaceSlug, pageID, err, time.Since(start))
		return nil, err
	}
	log.Printf("[page-debug] service.GetByID after-getRepo slug=%s pageID=%s elapsed=%s", spaceSlug, pageID, time.Since(start))

	log.Printf("[page-debug] service.GetByID before-repo.GetByID slug=%s pageID=%s elapsed=%s", spaceSlug, pageID, time.Since(start))
	page, err := repo.GetByID(pageID)
	if err != nil {
		log.Printf("[page-debug] service.GetByID repo.GetByID-error slug=%s pageID=%s err=%v elapsed=%s", spaceSlug, pageID, err, time.Since(start))
		return nil, err
	}
	log.Printf("[page-debug] service.GetByID after-repo.GetByID slug=%s pageID=%s filePath=%s elapsed=%s", spaceSlug, pageID, page.FilePath, time.Since(start))

	filePath := filepath.Join(s.docsDir, page.FilePath)
	log.Printf("[page-debug] service.GetByID before-read-file slug=%s pageID=%s file=%s elapsed=%s", spaceSlug, pageID, filePath, time.Since(start))
	raw, err := diagReadFile("GetByID", filePath)
	if err != nil {
		if os.IsNotExist(err) {
			// 缓存行指向的文件已经不在磁盘上（历史删除遗留的孤儿行）。只清这一行，
			// 子页面目录的缓存行不跟着删——它们的文件可能还在，下次拉树会按 ID 重建。
			if sideEffects {
				if cleanupErr := repo.Delete(pageID); cleanupErr != nil {
					log.Printf("warning: failed to clean orphan page row %s (%s): %v", pageID, page.FilePath, cleanupErr)
				}
			}
			return nil, fmt.Errorf("page not found")
		}
		log.Printf("[page-debug] service.GetByID read-file-error slug=%s pageID=%s file=%s err=%v elapsed=%s", spaceSlug, pageID, filePath, err, time.Since(start))
		return nil, fmt.Errorf("failed to read page content: %w", err)
	}
	log.Printf("[page-debug] service.GetByID after-read-file slug=%s pageID=%s bytes=%d elapsed=%s", spaceSlug, pageID, len(raw), time.Since(start))

	log.Printf("[page-debug] service.GetByID before-frontmatter.Parse slug=%s pageID=%s elapsed=%s", spaceSlug, pageID, time.Since(start))
	fm, body, _ := frontmatter.Parse(raw)
	log.Printf("[page-debug] service.GetByID after-frontmatter.Parse slug=%s pageID=%s bodyBytes=%d fmID=%s elapsed=%s", spaceSlug, pageID, len(body), fm.ID, time.Since(start))

	// Ensure frontmatter has the page ID (repair if missing)
	if fm.ID == "" && sideEffects {
		fm.ID = pageID
		assembled := frontmatter.Render(fm, body)
		log.Printf("[page-debug] service.GetByID before-repair-write slug=%s pageID=%s file=%s elapsed=%s", spaceSlug, pageID, filePath, time.Since(start))
		diagWriteFile("GetByID.repairID", filePath, assembled)
		log.Printf("[page-debug] service.GetByID after-repair-write slug=%s pageID=%s elapsed=%s", spaceSlug, pageID, time.Since(start))
	}

	if fm.Icon != "" {
		page.Icon = fm.Icon
	}
	if fm.Cover != "" {
		page.CoverURL = s.resolveCoverURL(spaceSlug, pageID, fm.Cover)
	}
	if fm.FullPage != nil {
		page.FullPage = *fm.FullPage
	}
	if fm.Locked != nil {
		page.IsLocked = *fm.Locked
	}
	if fm.IconLarge != nil {
		page.IconLarge = *fm.IconLarge
	}
	if fm.CoverOffset != nil {
		page.CoverOffset = *fm.CoverOffset
	}
	if fm.Starred != nil {
		page.IsStarred = *fm.Starred
	}
	page.Content = body

	// Track page access for "recent" feature
	log.Printf("[page-debug] service.GetByID before-TouchAccess slug=%s pageID=%s elapsed=%s", spaceSlug, pageID, time.Since(start))
	if sideEffects {
		if err := repo.TouchAccess(pageID); err != nil {
			log.Printf("[page-debug] service.GetByID TouchAccess-error slug=%s pageID=%s err=%v elapsed=%s", spaceSlug, pageID, err, time.Since(start))
		} else {
			log.Printf("[page-debug] service.GetByID after-TouchAccess slug=%s pageID=%s elapsed=%s", spaceSlug, pageID, time.Since(start))
		}
	}

	// Maintain subpage blocks: add missing, remove stale
	log.Printf("[page-debug] service.GetByID before-maintainSubpageBlocks slug=%s pageID=%s filePath=%s contentBytes=%d elapsed=%s", spaceSlug, pageID, page.FilePath, len(page.Content), time.Since(start))
	if sideEffects {
		maintained := s.maintainSubpageBlocks(page.Content, repo, page.FilePath)
		log.Printf("[page-debug] service.GetByID after-maintainSubpageBlocks slug=%s pageID=%s changed=%t maintainedBytes=%d elapsed=%s", spaceSlug, pageID, maintained != page.Content, len(maintained), time.Since(start))
		if maintained != page.Content {
			assembled := frontmatter.Render(fm, maintained)
			log.Printf("[page-debug] service.GetByID before-maintain-write slug=%s pageID=%s file=%s elapsed=%s", spaceSlug, pageID, filePath, time.Since(start))
			diagWriteFile("GetByID.rewriteMaintain", filePath, assembled)
			page.Content = maintained
			log.Printf("[page-debug] service.GetByID after-maintain-write slug=%s pageID=%s elapsed=%s", spaceSlug, pageID, time.Since(start))
		}
	}

	// fileContent blocks hydrate their content client-side via the files
	// API (see frontend FileContentBlock.tsx + writeSpaceFile). The on-disk
	// page body only stores the <content file="..." lang="..." /> marker.

	log.Printf("[page-debug] service.GetByID done slug=%s pageID=%s elapsed=%s", spaceSlug, pageID, time.Since(start))
	return page, nil
}

func (s *PageService) Create(spaceSlug string, req *model.CreatePageRequest, spaceID int) (*model.Page, error) {
	s.markGitDirty(spaceSlug)
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return nil, err
	}

	// Resolve actual directory name
	spaceDir, dirName := s.resolveSpaceDir(spaceSlug)
	if spaceDir == "" {
		return nil, fmt.Errorf("space not found: %s", spaceSlug)
	}

	title := req.Title
	pageID := uuidutil.NewPageID()

	maxSort, _ := repo.MaxSortOrder()
	sortOrder := maxSort + 1

	if req.ParentID != nil {
		parentPage, err := repo.GetByID(*req.ParentID)
		if err != nil {
			return nil, fmt.Errorf("parent page not found: %w", err)
		}

		parentFileName := filepath.Base(parentPage.FilePath)
		parentName := strings.TrimSuffix(parentFileName, ".md")
		parentRelDir := filepath.Dir(parentPage.FilePath)

		childDir := filepath.Join(parentRelDir, parentName)
		childAbsDir := filepath.Join(s.docsDir, childDir)

		if err := os.MkdirAll(childAbsDir, 0755); err != nil {
			return nil, fmt.Errorf("failed to create child directory: %w", err)
		}

		title = s.resolveUniqueTitle(childAbsDir, title, "")

		childRelPath := filepath.Join(childDir, title+".md")
		fm := frontmatter.FrontmatterData{ID: pageID}
		if req.Icon != "" {
			fm.Icon = req.Icon
		}
		fileBytes := frontmatter.Render(fm, "")
		if err := diagWriteFile("Create.child", filepath.Join(s.docsDir, childRelPath), fileBytes); err != nil {
			return nil, fmt.Errorf("failed to create child page: %w", err)
		}

		page := &model.Page{
			ID:        pageID,
			Title:     title,
			FilePath:  childRelPath,
			Icon:      req.Icon,
			SortOrder: sortOrder,
		}
		created, err := repo.Create(page)
		if err != nil {
			return nil, err
		}
		// Insert subpage block to parent (nil = append to end)
		s.insertSubpageInParent(repo, *req.ParentID, created.ID, nil)
		return created, nil
	}

	// Root level
	title = s.resolveUniqueTitle(spaceDir, title, "")
	relPath := filepath.Join(dirName, title+".md")

	rootFm := frontmatter.FrontmatterData{ID: pageID}
	if req.Icon != "" {
		rootFm.Icon = req.Icon
	}
	rootFileBytes := frontmatter.Render(rootFm, "")
	if err := diagWriteFile("Create.root", filepath.Join(s.docsDir, relPath), rootFileBytes); err != nil {
		return nil, fmt.Errorf("failed to create page: %w", err)
	}

	page := &model.Page{
		ID:        pageID,
		Title:     title,
		FilePath:  relPath,
		Icon:      req.Icon,
		SortOrder: sortOrder,
	}
	return repo.Create(page)
}

func (s *PageService) Update(spaceSlug string, pageID string, req *model.UpdatePageRequest) (*model.Page, error) {
	defer s.lockPage(pageID)()
	s.markGitDirty(spaceSlug)
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return nil, err
	}

	page, err := repo.GetByID(pageID)
	if err != nil {
		return nil, err
	}

	filePath := filepath.Join(s.docsDir, page.FilePath)
	raw, err := diagReadFile("Update", filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read page file: %w", err)
	}
	fm, _, _ := frontmatter.Parse(raw)

	// Maintain subpage blocks: ensure content matches actual children
	maintained := s.maintainSubpageBlocks(req.Content, repo, page.FilePath)

	// fileContent blocks persist their content directly to _files/ via the
	// files API (PUT /content) before the page is saved; the on-disk page
	// body only stores the <content file="..." lang="..." /> marker which
	// passes through untouched here.

	assembled := frontmatter.Render(fm, maintained)
	if err := diagWriteFile("Update", filePath, assembled); err != nil {
		return nil, fmt.Errorf("failed to update page content: %w", err)
	}

	return repo.Update(pageID, req)
}

func (s *PageService) UpdateMeta(spaceSlug string, pageID string, req *model.UpdatePageMetaRequest) (*model.Page, error) {
	unlock := s.lockPage(pageID)
	locked := true
	defer func() {
		if locked {
			unlock()
		}
	}()
	s.markGitDirty(spaceSlug)
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return nil, err
	}

	page, err := repo.GetByID(pageID)
	if err != nil {
		return nil, err
	}

	absPath := filepath.Join(s.docsDir, page.FilePath)
	raw, err := diagReadFile("UpdateMeta", absPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read page file: %w", err)
	}
	fm, body, _ := frontmatter.Parse(raw)

	if req.Icon != nil {
		// Clean up old local icon file when icon is being changed
		if fm.Icon != "" && fm.Icon != *req.Icon {
			s.cleanupLocalAsset(spaceSlug, page.FilePath, fm.Icon)
		}
		fm.Icon = *req.Icon
	}
	if req.CoverURL != nil {
		// Clean up old local cover file when cover is being changed or removed
		if fm.Cover != "" && fm.Cover != s.toRelativeCover(*req.CoverURL) {
			s.cleanupLocalAsset(spaceSlug, page.FilePath, fm.Cover)
		}
		fm.Cover = s.toRelativeCover(*req.CoverURL)
	}
	if req.FullPage != nil {
		fm.FullPage = req.FullPage
	}
	if req.IsLocked != nil {
		fm.Locked = req.IsLocked
	}
	if req.IconLarge != nil {
		fm.IconLarge = req.IconLarge
	}
	if req.CoverOffset != nil {
		fm.CoverOffset = req.CoverOffset
	}
	if req.IsStarred != nil {
		fm.Starred = req.IsStarred
	}

	if req.Title != nil && *req.Title != "" && *req.Title != page.Title {
		newTitle := *req.Title
		pageName := strings.TrimSuffix(filepath.Base(page.FilePath), ".md")
		parentDir := filepath.Dir(absPath)

		newTitle = s.resolveUniqueTitle(parentDir, newTitle, "")

		newMD := filepath.Join(parentDir, newTitle+".md")
		if err := os.Rename(absPath, newMD); err != nil {
			return nil, fmt.Errorf("failed to rename file: %w", err)
		}

		oldChildDir := filepath.Join(parentDir, pageName)
		newChildDir := filepath.Join(parentDir, newTitle)
		if _, err := os.Stat(oldChildDir); err == nil {
			os.Rename(oldChildDir, newChildDir)
		}

		parentRelDir := filepath.Dir(page.FilePath)
		newRelPath := filepath.Join(parentRelDir, newTitle+".md")
		if err := repo.UpdateFilePath(pageID, newRelPath); err != nil {
			return nil, err
		}
		// 更新子文档的 file_path 前缀（子目录已重命名，数据库路径需同步）
		oldRelPrefix := strings.TrimSuffix(page.FilePath, ".md")
		newRelPrefix := strings.TrimSuffix(newRelPath, ".md")
		if oldRelPrefix != newRelPrefix {
			if err := repo.UpdateFilePathPrefix(oldRelPrefix, newRelPrefix); err != nil {
				return nil, fmt.Errorf("failed to update child paths: %w", err)
			}
		}
		absPath = newMD

		req = &model.UpdatePageMetaRequest{
			Title:     &newTitle,
			Icon:      &fm.Icon,
			CoverURL:  req.CoverURL,
			FullPage:  fm.FullPage,
			IsLocked:  fm.Locked,
			SortOrder: req.SortOrder,
		}
	}

	assembled := frontmatter.Render(fm, body)
	if err := diagWriteFile("UpdateMeta", absPath, assembled); err != nil {
		return nil, fmt.Errorf("failed to write frontmatter: %w", err)
	}

	// Update SQL fields (title, icon, cover_url, etc.)
	if _, err := repo.UpdateMeta(pageID, req); err != nil {
		return nil, err
	}

	// Re-read the page to pick up frontmatter-only fields (icon_large, etc.)
	unlock()
	locked = false
	return s.GetByID(spaceSlug, pageID)
}

func (s *PageService) Delete(spaceSlug string, pageID string) error {
	s.markGitDirty(spaceSlug)
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return err
	}

	page, err := repo.GetByID(pageID)
	if err != nil {
		return err
	}

	// Resolve actual directory name (may differ from slug in case)
	spaceDir, dirName := s.resolveSpaceDir(spaceSlug)
	if spaceDir == "" {
		return fmt.Errorf("space not found: %s", spaceSlug)
	}

	absPath := filepath.Join(s.docsDir, page.FilePath)
	pageName := strings.TrimSuffix(filepath.Base(page.FilePath), ".md")
	parentDir := filepath.Dir(absPath)

	relPath := strings.TrimPrefix(page.FilePath, dirName+"/")
	fileName := filepath.Base(relPath)
	parentRel := strings.TrimSuffix(relPath, "/"+fileName)

	var trashSub string
	if parentRel == "" {
		trashSub = filepath.Join("_", fileName)
	} else {
		trashSub = filepath.Join(encodeTrashDirName(parentRel), fileName)
	}

	trashDir := filepath.Join(spaceDir, ".trash", filepath.Dir(trashSub))
	os.MkdirAll(trashDir, 0755)

	trashFile := filepath.Join(spaceDir, ".trash", trashSub)
	if err := os.Rename(absPath, trashFile); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to move page to trash: %w", err)
	}

	childDir := filepath.Join(parentDir, pageName)
	if _, err := os.Stat(childDir); err == nil {
		trashChild := strings.TrimSuffix(trashFile, ".md")
		os.Rename(childDir, trashChild)
	}

	// Remove subpage block from parent page
	parentID := s.findParentPageID(repo, page.FilePath)
	if parentID != nil {
		s.removeSubpageFromParent(repo, *parentID, pageID)
	}

	// 子页面目录整体进了回收站，缓存行必须跟着一起清掉；只删顶层那行会留下
	// 指向已不存在文件的孤儿行，之后任何按 ID 取页都会 404 "failed to read page content"。
	if _, err := repo.DeleteByPathPrefix(strings.TrimSuffix(page.FilePath, ".md")); err != nil {
		return err
	}
	return nil
}

func (s *PageService) GetAssetPath(spaceSlug string, pageID string, assetPath string) (string, error) {
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return "", err
	}

	page, err := repo.GetByID(pageID)
	if err != nil {
		return "", err
	}

	pageDir := filepath.Dir(page.FilePath)
	assetsDir, err := filepath.Abs(filepath.Join(s.docsDir, pageDir, "_assets"))
	if err != nil {
		return "", err
	}
	assetPath = filepath.FromSlash(assetPath)
	if filepath.IsAbs(assetPath) {
		return "", errors.New("invalid asset path")
	}
	candidate := filepath.Clean(filepath.Join(assetsDir, assetPath))
	relative, err := filepath.Rel(assetsDir, candidate)
	if err != nil {
		return "", err
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("invalid asset path")
	}

	resolvedAssetsDir, err := filepath.EvalSymlinks(assetsDir)
	if err != nil {
		return "", errors.New("asset not found")
	}
	resolvedPath, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", errors.New("asset not found")
	}
	resolvedRelative, err := filepath.Rel(resolvedAssetsDir, resolvedPath)
	if err != nil {
		return "", err
	}
	if resolvedRelative == ".." || strings.HasPrefix(resolvedRelative, ".."+string(filepath.Separator)) {
		return "", errors.New("invalid asset path")
	}

	return resolvedPath, nil
}

func (s *PageService) UploadAsset(spaceSlug string, pageID string, filename string, source io.Reader) (string, error) {
	s.markGitDirty(spaceSlug)
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return "", err
	}

	page, err := repo.GetByID(pageID)
	if err != nil {
		return "", err
	}

	pageDir := filepath.Dir(page.FilePath)
	id := uuidutil.NewPageID()

	assetsDir := filepath.Join(s.docsDir, pageDir, "_assets", id)
	if err := os.MkdirAll(assetsDir, 0755); err != nil {
		return "", fmt.Errorf("failed to create _assets directory: %w", err)
	}

	filePath := filepath.Join(assetsDir, filename)
	out, err := os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return "", fmt.Errorf("failed to save asset: %w", err)
	}
	if _, err := io.Copy(out, source); err != nil {
		out.Close()
		os.Remove(filePath)
		return "", fmt.Errorf("failed to save asset: %w", err)
	}
	if err := out.Close(); err != nil {
		os.Remove(filePath)
		return "", fmt.Errorf("failed to save asset: %w", err)
	}

	return filepath.Join(id, filename), nil
}

// --- Trash ---

type TrashedItem struct {
	Name                    string                    `json:"name"`
	SpaceSlug               string                    `json:"space_slug"`
	TrashPath               string                    `json:"trash_path"`
	ParentPath              string                    `json:"parent_path"`
	FileName                string                    `json:"file_name"`
	Type                    string                    `json:"type,omitempty"`
	DatabaseID              string                    `json:"database_id,omitempty"`
	DatabaseName            string                    `json:"database_name,omitempty"`
	RowID                   string                    `json:"row_id,omitempty"`
	PageExistedBeforeDelete bool                      `json:"page_existed_before_delete"`
	RowPreview              []TrashedDatabaseRowField `json:"row_preview,omitempty"`
}

type TrashedDatabaseRowField struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// isWithinDir 判断 absPath 是否落在 baseDir 内（含 baseDir 本身）。
func isWithinDir(baseDir, absPath string) bool {
	rel, err := filepath.Rel(baseDir, absPath)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolveTrashPath 把客户端传入的 trash_path 解析成绝对路径，并校验它确实落在
// 当前空间的 .trash 目录内。个人空间的物理目录名（.personal/<uuid>）与 slug
// （.personal-<uuid>）不同，所以这里用 resolveSpaceDir 返回的真实目录名判断。
func (s *PageService) resolveTrashPath(spaceSlug string, trashRelPath string) (string, string, string, error) {
	spaceDir, dirName := s.resolveSpaceDir(spaceSlug)
	if spaceDir == "" {
		return "", "", "", fmt.Errorf("space not found: %s", spaceSlug)
	}
	trashRelDir := filepath.Join(dirName, ".trash")
	cleaned := filepath.Clean(filepath.FromSlash(trashRelPath))
	if !strings.HasPrefix(cleaned, trashRelDir+string(filepath.Separator)) {
		return "", "", "", fmt.Errorf("invalid trash path")
	}
	absPath := filepath.Join(s.docsDir, cleaned)
	if !isWithinDir(filepath.Join(s.docsDir, trashRelDir), absPath) {
		return "", "", "", fmt.Errorf("invalid trash path")
	}
	return absPath, spaceDir, dirName, nil
}

// trashDirName 把页面相对父目录的路径编码成 .trash 下的单层目录名。
// 旧编码直接 "/" -> "_"，父目录名里带 "_" 或 ".." 时会和层级分隔符混淆，
// 还原时可能拼出越界路径；新编码只转义会破坏解析的字节（"_"、"~"、路径分隔符），
// 其余字节原样保留，避免中文/大写标题把目录名撑大而超过文件名长度上限。
func encodeTrashDirName(parentRel string) string {
	segments := strings.Split(filepath.ToSlash(parentRel), "/")
	for i, seg := range segments {
		segments[i] = encodeTrashSegment(seg)
	}
	return strings.Join(segments, "_")
}

func encodeTrashSegment(seg string) string {
	var b strings.Builder
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		switch c {
		case '_', '~', '/', '\\', '.':
			fmt.Fprintf(&b, "~%02x", c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func decodeTrashDirName(dirPart string) string {
	segments := strings.Split(dirPart, "_")
	for i, seg := range segments {
		segments[i] = decodeTrashSegment(seg)
	}
	return strings.Join(segments, "/")
}

func decodeTrashSegment(seg string) string {
	var b strings.Builder
	for i := 0; i < len(seg); i++ {
		if seg[i] == '~' && i+2 < len(seg) && isHexDigit(seg[i+1]) && isHexDigit(seg[i+2]) {
			if code, err := strconv.ParseUint(seg[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(code))
				i += 2
				continue
			}
		}
		b.WriteByte(seg[i])
	}
	return b.String()
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f'
}

func (s *PageService) ListTrash(spaceSlug string) ([]TrashedItem, error) {
	// 个人空间的物理目录是 docs/.personal/<uuid>，与 slug（.personal-<uuid>）不同，
	// 必须通过 resolveSpaceDir 拿到真实目录名，否则个人回收站永远读不到。
	spaceDir, dirName := s.resolveSpaceDir(spaceSlug)
	if spaceDir == "" {
		return []TrashedItem{}, nil
	}
	trashDir := filepath.Join(spaceDir, ".trash")
	if _, err := os.Stat(trashDir); os.IsNotExist(err) {
		return []TrashedItem{}, nil
	}

	var items []TrashedItem
	err := filepath.WalkDir(trashDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}

		relPath, _ := filepath.Rel(trashDir, path)
		fileName := filepath.Base(relPath)
		pageName := strings.TrimSuffix(fileName, ".md")
		dirPart := filepath.Dir(relPath)

		var parentPath string
		if dirPart == "_" {
			parentPath = ""
		} else {
			parentPath = decodeTrashDirName(dirPart)
		}

		trashRelPath := filepath.Join(dirName, ".trash", relPath)

		item := TrashedItem{
			Name:       pageName,
			SpaceSlug:  spaceSlug,
			TrashPath:  trashRelPath,
			ParentPath: parentPath,
			FileName:   fileName,
		}
		s.enrichDatabaseTrashItem(spaceSlug, path, &item)
		items = append(items, item)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []TrashedItem{}
	}
	return items, nil
}

func (s *PageService) enrichDatabaseTrashItem(spaceSlug, path string, item *TrashedItem) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	fm, _, err := frontmatter.Parse(raw)
	if err != nil || fm.DatabaseTrash == nil || fm.DatabaseTrash.Type != "database_row" {
		return
	}
	trash := fm.DatabaseTrash
	item.Type = trash.Type
	item.DatabaseID = trash.DatabaseID
	item.DatabaseName = trash.DatabaseName
	item.RowID = trash.RowID
	item.PageExistedBeforeDelete = trash.PageExistedBeforeDelete
	if title := strings.TrimSpace(fm.Title); title != "" {
		item.Name = title
	} else if title := trashTitleFromValues(trash.RowValues); title != "" {
		item.Name = title
	} else if trash.RowID != "" {
		item.Name = trash.RowID
	}
	item.RowPreview = s.databaseTrashRowPreview(spaceSlug, *trash)
}

func (s *PageService) databaseTrashRowPreview(spaceSlug string, trash frontmatter.DatabaseTrashData) []TrashedDatabaseRowField {
	values := trash.RowValues
	if len(values) == 0 {
		return nil
	}
	cfg := s.readDatabaseTrashConfig(spaceSlug, trash.DatabaseDir)
	displayValues := trash.RowDisplayValues
	preview := make([]TrashedDatabaseRowField, 0, 4)
	seen := map[string]bool{}
	if cfg != nil {
		for _, col := range cfg.Columns {
			if isSystemDatabaseTrashPreviewColumn(col) {
				continue
			}
			value := databaseTrashPreviewValue(col, values[col.ID], displayValues)
			if value == "" {
				continue
			}
			preview = append(preview, TrashedDatabaseRowField{ID: col.ID, Name: col.Name, Value: value})
			seen[col.ID] = true
			if len(preview) >= 4 {
				return preview
			}
		}
	}
	keys := make([]string, 0, len(values))
	for key, value := range values {
		if seen[key] || isSystemDatabaseTrashPreviewField(key) || strings.TrimSpace(value) == "" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := strings.TrimSpace(values[key])
		if displayValues != nil {
			if display := strings.TrimSpace(displayValues[key]); display != "" {
				value = display
			}
		}
		preview = append(preview, TrashedDatabaseRowField{ID: key, Name: key, Value: value})
		if len(preview) >= 4 {
			break
		}
	}
	return preview
}

func databaseTrashPreviewValue(col model.DatabaseColumn, raw string, displayValues map[string]string) string {
	if displayValues != nil {
		if display := strings.TrimSpace(displayValues[col.ID]); display != "" {
			return display
		}
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	return strings.TrimSpace(databaseColumnDisplayValue(col, raw))
}

func isSystemDatabaseTrashPreviewColumn(col model.DatabaseColumn) bool {
	return col.Readonly || col.Auto || isSystemDatabaseTrashPreviewField(col.ID) || isSystemDatabaseTrashPreviewField(col.Type)
}

func isSystemDatabaseTrashPreviewField(value string) bool {
	switch value {
	case "uuid", "created_time", "last_edited_time", "last_edited_user", "linked":
		return true
	default:
		return false
	}
}

func (s *PageService) readDatabaseTrashConfig(spaceSlug, databaseDir string) *model.DatabaseConfig {
	if strings.TrimSpace(databaseDir) == "" {
		return nil
	}
	spaceDir, _ := s.resolveSpaceDir(spaceSlug)
	if spaceDir == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(spaceDir, "_database", databaseDir, "config.json"))
	if err != nil {
		return nil
	}
	var cfg model.DatabaseConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil
	}
	return &cfg
}

func trashTitleFromValues(values map[string]string) string {
	if values == nil {
		return ""
	}
	if title := strings.TrimSpace(values["title"]); title != "" {
		return title
	}
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func (s *PageService) RestoreFromTrash(spaceSlug string, trashRelPath string, spaceID int) (*model.Page, error) {
	s.markGitDirty(spaceSlug)
	trashAbsPath, spaceDir, dirName, err := s.resolveTrashPath(spaceSlug, trashRelPath)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(trashAbsPath); os.IsNotExist(err) {
		return nil, fmt.Errorf("trashed item not found")
	}
	if s.databaseTrashRestorer != nil {
		if raw, err := os.ReadFile(trashAbsPath); err == nil {
			fm, _, _ := frontmatter.Parse(raw)
			if fm.DatabaseTrash != nil && fm.DatabaseTrash.Type == "database_row" {
				return s.databaseTrashRestorer(spaceSlug, trashRelPath, *fm.DatabaseTrash, spaceID)
			}
		}
	}

	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return nil, err
	}

	fileName := filepath.Base(trashAbsPath)
	pageName := strings.TrimSuffix(fileName, ".md")

	// 用 resolveTrashPath 清洗过的绝对路径反推相对位置，避免原始 trash_path 里
	// "./" 之类的冗余段让前缀匹配失效、把父目录误判成根目录。
	afterTrash, err := filepath.Rel(filepath.Join(spaceDir, ".trash"), trashAbsPath)
	if err != nil {
		return nil, fmt.Errorf("invalid trash path")
	}
	dirPart := filepath.Dir(afterTrash)

	var parentPath string
	if dirPart == "_" {
		parentPath = ""
	} else {
		parentPath = decodeTrashDirName(dirPart)
	}

	var targetRelPath string
	if parentPath == "" {
		targetRelPath = filepath.Join(dirName, fileName)
	} else {
		parentAbsDir := filepath.Join(spaceDir, parentPath)
		if isWithinDir(spaceDir, parentAbsDir) {
			if _, err := os.Stat(parentAbsDir); err == nil {
				targetRelPath = filepath.Join(dirName, parentPath, fileName)
			}
		}
		if targetRelPath == "" {
			targetRelPath = filepath.Join(dirName, fileName)
		}
	}

	targetAbsPath := filepath.Join(s.docsDir, targetRelPath)
	// 目录名解码后再拼绝对路径，必须再确认一次没有逃出当前空间。
	if !isWithinDir(spaceDir, targetAbsPath) {
		return nil, fmt.Errorf("invalid trash path")
	}

	title := pageName
	counter := 2
	for {
		if _, err := os.Stat(targetAbsPath); os.IsNotExist(err) {
			break
		}
		title = fmt.Sprintf("%s %d", pageName, counter)
		targetRelPath = filepath.Join(filepath.Dir(targetRelPath), title+".md")
		targetAbsPath = filepath.Join(s.docsDir, targetRelPath)
		counter++
	}

	if err := os.Rename(trashAbsPath, targetAbsPath); err != nil {
		return nil, fmt.Errorf("failed to restore file: %w", err)
	}

	trashChildDir := strings.TrimSuffix(trashAbsPath, ".md")
	if info, err := os.Stat(trashChildDir); err == nil && info.IsDir() {
		targetChildDir := filepath.Join(filepath.Dir(targetAbsPath), title)
		os.Rename(trashChildDir, targetChildDir)
	}

	// Ensure restored file has a UUID in frontmatter
	pageID := s.ensurePageUUID(targetRelPath)

	maxSort, _ := repo.MaxSortOrder()
	page := &model.Page{
		ID:        pageID,
		Title:     title,
		FilePath:  targetRelPath,
		SortOrder: maxSort + 1,
	}
	s.seedPageMetaFromFile(page, targetRelPath)
	return repo.Create(page)
}

// RestoreByPageID finds a trashed page by its frontmatter ID and restores it.
// Used by undo to recover subpage pages that were deleted.
func (s *PageService) RestoreByPageID(spaceSlug string, pageID string, spaceID int) (*model.Page, error) {
	s.markGitDirty(spaceSlug)
	spaceDir, _ := s.resolveSpaceDir(spaceSlug)
	if spaceDir == "" {
		return nil, fmt.Errorf("space not found: %s", spaceSlug)
	}

	trashDir := filepath.Join(spaceDir, ".trash")
	trashRelPath, err := s.findTrashPageByID(trashDir, spaceSlug, pageID)
	if err != nil {
		return nil, fmt.Errorf("trashed page not found for id %s: %w", pageID, err)
	}

	return s.RestoreFromTrash(spaceSlug, trashRelPath, spaceID)
}

// findTrashPageByID walks the .trash directory to find a .md file whose frontmatter ID matches.
// Returns the relative path from docsDir (e.g. "my-space/.trash/sub/pageName.md").
func (s *PageService) findTrashPageByID(trashDir string, spaceSlug string, pageID string) (string, error) {
	entries, err := os.ReadDir(trashDir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		childPath := filepath.Join(trashDir, entry.Name())
		if entry.IsDir() {
			// Recurse into subdirectory
			rel, err := s.findTrashPageByID(childPath, spaceSlug, pageID)
			if err == nil {
				return rel, nil
			}
			continue
		}
		if !strings.HasSuffix(strings.ToLower(entry.Name()), ".md") {
			continue
		}
		raw, err := os.ReadFile(childPath)
		if err != nil {
			continue
		}
		fm, _, _ := frontmatter.Parse(raw)
		if fm.ID == pageID {
			// Return path relative to docsDir
			rel := strings.TrimPrefix(childPath, s.docsDir+"/")
			return rel, nil
		}
	}
	return "", fmt.Errorf("not found")
}

func (s *PageService) PermanentDelete(spaceSlug string, trashRelPath string) error {
	s.markGitDirty(spaceSlug)
	trashAbsPath, _, _, err := s.resolveTrashPath(spaceSlug, trashRelPath)
	if err != nil {
		return err
	}
	pageIDs := collectPageIDsFromMarkdownTree(trashAbsPath)
	if raw, readErr := os.ReadFile(trashAbsPath); readErr == nil {
		fm, _, _ := frontmatter.Parse(raw)
		if fm.DatabaseTrash != nil && fm.DatabaseTrash.DatabaseID != "" && fm.DatabaseTrash.RowID != "" {
			pageIDs = append(pageIDs, fm.DatabaseTrash.DatabaseID+":"+fm.DatabaseTrash.RowID)
		}
	}
	if err := os.Remove(trashAbsPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to delete: %w", err)
	}
	trashChildDir := strings.TrimSuffix(trashAbsPath, ".md")
	if _, err := os.Stat(trashChildDir); err == nil {
		os.RemoveAll(trashChildDir)
	}
	if s.toggleStateRepo != nil {
		if err := s.toggleStateRepo.DeleteByPageIDs(pageIDs); err != nil {
			return err
		}
	}
	return nil
}

// Duplicate creates a copy of a page (and its entire subtree) under an optional target parent.
func (s *PageService) Duplicate(spaceSlug string, pageID string, targetParentID *string, spaceID int) (*model.Page, error) {
	s.markGitDirty(spaceSlug)
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return nil, err
	}

	// Read the original page
	origPage, err := repo.GetByID(pageID)
	if err != nil {
		return nil, fmt.Errorf("source page not found: %w", err)
	}

	// Read the original file content + frontmatter
	absPath := filepath.Join(s.docsDir, origPage.FilePath)
	raw, err := diagReadFile("Duplicate", absPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read source page: %w", err)
	}
	fm, body, _ := frontmatter.Parse(raw)

	// Determine target directory: 默认放在原文档同目录下
	var targetDir string // absolute path to directory where the new .md goes
	var targetRelDir string
	newTitle := origPage.Title + " 副本"

	if targetParentID != nil {
		// 指定了目标父文档，放在其子目录下
		parentPage, err := repo.GetByID(*targetParentID)
		if err != nil {
			return nil, fmt.Errorf("target parent not found: %w", err)
		}
		parentFileName := filepath.Base(parentPage.FilePath)
		parentName := strings.TrimSuffix(parentFileName, ".md")
		parentRelDir := filepath.Dir(parentPage.FilePath)
		childRelDir := filepath.Join(parentRelDir, parentName)
		targetDir = filepath.Join(s.docsDir, childRelDir)
		targetRelDir = childRelDir
	} else {
		// 未指定目标父文档：放在原文档所在的同一目录下
		targetDir = filepath.Dir(absPath)
		targetRelDir = filepath.Dir(origPage.FilePath)
		if targetRelDir == "." {
			spaceDir, _ := s.resolveSpaceDir(spaceSlug)
			targetDir = spaceDir
			targetRelDir = spaceSlug
		}
	}

	// Ensure target directory exists
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create target directory: %w", err)
	}

	// Resolve unique title in target directory
	newTitle = s.resolveUniqueTitle(targetDir, newTitle, "")

	// Write new .md file with NEW UUID + same content
	newPageID := uuidutil.NewPageID()
	newFm := frontmatter.FrontmatterData{
		ID:          newPageID,
		Icon:        fm.Icon,
		Cover:       fm.Cover,
		FullPage:    fm.FullPage,
		Locked:      fm.Locked,
		IconLarge:   fm.IconLarge,
		CoverOffset: fm.CoverOffset,
		Starred:     fm.Starred,
	}
	newRelPath := filepath.Join(targetRelDir, newTitle+".md")
	newAbsPath := filepath.Join(s.docsDir, newRelPath)
	fileBytes := frontmatter.Render(newFm, body)
	if err := diagWriteFile("Duplicate", newAbsPath, fileBytes); err != nil {
		return nil, fmt.Errorf("failed to write duplicate page: %w", err)
	}

	// Copy child directory tree if it exists
	origName := strings.TrimSuffix(filepath.Base(origPage.FilePath), ".md")
	origChildDir := filepath.Join(filepath.Dir(absPath), origName)
	if info, err := os.Stat(origChildDir); err == nil && info.IsDir() {
		newChildDir := filepath.Join(targetDir, newTitle)
		if err := copyDirRecursive(origChildDir, newChildDir); err != nil {
			return nil, fmt.Errorf("failed to copy child pages: %w", err)
		}
	}

	// Insert new page into cache directly (like Create does), no full RebuildCache
	maxSort, _ := repo.MaxSortOrder()
	duplicate := &model.Page{
		ID:        newPageID,
		Title:     newTitle,
		FilePath:  newRelPath,
		SortOrder: maxSort + 1,
	}
	s.seedPageMetaFromFile(duplicate, newRelPath)
	created, err := repo.Create(duplicate)
	if err != nil {
		return nil, fmt.Errorf("failed to create cache entry: %w", err)
	}

	// Register child pages in cache (if copied directory exists)
	newChildDir := filepath.Join(targetDir, newTitle)
	if info, err := os.Stat(newChildDir); err == nil && info.IsDir() {
		s.registerChildPages(repo, newChildDir, newRelPath)
	}

	return created, nil
}

// registerChildPages walks a directory and creates cache entries for all .md files.
// relBase is the relative path prefix (from docsDir) for constructing file_path values.
func (s *PageService) registerChildPages(repo *repository.PageRepository, absDir string, relBase string) {
	maxSort, _ := repo.MaxSortOrder()
	sortOrder := maxSort + 1

	entries, err := os.ReadDir(absDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			// Recurse into subdirectory (its parent is the .md file with the same name)
			childAbsDir := filepath.Join(absDir, entry.Name())
			childRelBase := filepath.Join(relBase, entry.Name())
			s.registerChildPages(repo, childAbsDir, childRelBase)
			continue
		}
		if !strings.HasSuffix(strings.ToLower(entry.Name()), ".md") {
			continue
		}
		childRelPath := filepath.Join(relBase, entry.Name())
		pageID := s.ensurePageUUID(childRelPath)
		title := strings.TrimSuffix(entry.Name(), ".md")
		childPage := &model.Page{
			ID:        pageID,
			Title:     title,
			FilePath:  childRelPath,
			SortOrder: float64(sortOrder),
		}
		s.seedPageMetaFromFile(childPage, childRelPath)
		repo.Create(childPage)
		sortOrder++
	}
}

// copyDirRecursive copies a directory tree from src to dst.
// For .md files, it replaces the frontmatter ID with a new UUID to avoid conflicts.
func copyDirRecursive(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relPath, _ := filepath.Rel(src, path)
		targetPath := filepath.Join(dst, relPath)

		if d.IsDir() {
			return os.MkdirAll(targetPath, 0755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// 为 .md 文件重新生成 UUID，避免与原文档冲突
		if strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			fm, body, _ := frontmatter.Parse(data)
			fm.ID = uuidutil.NewPageID()
			data = frontmatter.Render(fm, body)
		}
		return os.WriteFile(targetPath, data, 0644)
	})
}

// Move relocates a page (and its subtree) to a new parent.
func (s *PageService) Move(spaceSlug string, pageID string, targetParentID *string, afterID *string) (*model.Page, error) {
	s.markGitDirty(spaceSlug)
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return nil, err
	}

	// Get the page to move
	page, err := repo.GetByID(pageID)
	if err != nil {
		return nil, fmt.Errorf("page not found: %w", err)
	}

	absPath := filepath.Join(s.docsDir, page.FilePath)
	pageName := strings.TrimSuffix(filepath.Base(page.FilePath), ".md")
	parentDir := filepath.Dir(absPath)
	childDir := filepath.Join(parentDir, pageName)

	// Remember old parent before move (paths change after move)
	oldParentID := s.findParentPageID(repo, page.FilePath)

	// Determine target directory
	var targetDir string    // absolute
	var targetRelDir string // relative to docsDir

	if targetParentID != nil {
		// Validate: target parent cannot be self or a descendant
		if *targetParentID == pageID {
			return nil, fmt.Errorf("cannot move a page into itself")
		}
		targetParent, err := repo.GetByID(*targetParentID)
		if err != nil {
			return nil, fmt.Errorf("target parent not found: %w", err)
		}
		// Check if target is a descendant of the page being moved
		if strings.HasPrefix(targetParent.FilePath, strings.TrimSuffix(page.FilePath, ".md")+"/") {
			return nil, fmt.Errorf("cannot move a page into its own descendant")
		}

		tpFileName := filepath.Base(targetParent.FilePath)
		tpName := strings.TrimSuffix(tpFileName, ".md")
		tpRelDir := filepath.Dir(targetParent.FilePath)
		childRelDir := filepath.Join(tpRelDir, tpName)
		targetDir = filepath.Join(s.docsDir, childRelDir)
		targetRelDir = childRelDir
	} else {
		spaceDir, dirName := s.resolveSpaceDir(spaceSlug)
		targetDir = spaceDir
		targetRelDir = dirName
	}

	// Ensure target directory exists
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create target directory: %w", err)
	}

	// Check if this is a same-directory reorder (no file move needed)
	isSameDir := targetDir == parentDir
	var newRelPath string

	if isSameDir {
		// Same directory: just update sort_order, no file rename/move
		newRelPath = page.FilePath
	} else {
		// Cross-directory move: resolve unique title and move files
		newTitle := s.resolveUniqueTitle(targetDir, page.Title, childDir)

		// Move .md file
		newRelPath = filepath.Join(targetRelDir, newTitle+".md")
		newAbsPath := filepath.Join(s.docsDir, newRelPath)
		if err := os.Rename(absPath, newAbsPath); err != nil {
			return nil, fmt.Errorf("failed to move page file: %w", err)
		}

		// Move child directory if exists
		if info, err := os.Stat(childDir); err == nil && info.IsDir() {
			newChildDir := filepath.Join(targetDir, newTitle)
			if err := os.Rename(childDir, newChildDir); err != nil {
				return nil, fmt.Errorf("failed to move child directory: %w", err)
			}
		}
	}

	// Update cache DB: just fix file_path prefixes, no full rebuild needed
	if !isSameDir {
		// Update the moved page and all its children's file_path in cache
		oldRelPrefix := strings.TrimSuffix(page.FilePath, ".md")
		newRelPrefix := strings.TrimSuffix(newRelPath, ".md")
		if err := repo.UpdateFilePathPrefix(oldRelPrefix, newRelPrefix); err != nil {
			return nil, fmt.Errorf("failed to update cache paths: %w", err)
		}
	}

	// Maintain subpage blocks in parent content
	if targetParentID != nil {
		if !isSameDir {
			// Cross-directory: remove from old parent first
			if oldParentID != nil {
				s.removeSubpageFromParent(repo, *oldParentID, pageID)
			}
		} else {
			// Same-directory reorder: remove then re-insert at new position
			s.removeSubpageFromParent(repo, *targetParentID, pageID)
		}
		s.insertSubpageInParent(repo, *targetParentID, pageID, afterID)
	}

	// Recalculate sort_order for siblings in the target directory
	s.recalculateSortOrder(repo, targetRelDir, pageID, afterID)

	return repo.GetByPath(newRelPath)
}

// recalculateSortOrder reorders siblings so the moved page lands at the correct position.
// afterID = nil → first position; afterID = "some-id" → after that sibling.
func (s *PageService) recalculateSortOrder(repo *repository.PageRepository, parentRelDir string, movedPageID string, afterID *string) {
	siblings, err := repo.GetSiblings(parentRelDir)
	if err != nil || len(siblings) == 0 {
		return
	}

	// Remove moved page from list, find insertion index
	var sorted []*model.Page
	var movedPage *model.Page
	for _, p := range siblings {
		if p.ID == movedPageID {
			movedPage = p
			continue
		}
		sorted = append(sorted, p)
	}
	if movedPage == nil {
		return // shouldn't happen
	}

	// Find insertion index
	insertIdx := 0
	if afterID != nil {
		for i, p := range sorted {
			if p.ID == *afterID {
				insertIdx = i + 1
				break
			}
		}
	}

	// Insert moved page at the correct position
	tail := append([]*model.Page{movedPage}, sorted[insertIdx:]...)
	sorted = append(sorted[:insertIdx], tail...)

	// Assign sort_order with gap of 1000
	updates := make([]repository.SortOrderUpdate, len(sorted))
	for i, p := range sorted {
		updates[i] = repository.SortOrderUpdate{
			ID:        p.ID,
			SortOrder: float64((i + 1) * 1000),
		}
	}

	repo.UpdateSortOrders(updates)
}

// ListStarred returns all starred pages for a space
func (s *PageService) ListStarred(spaceSlug string) ([]*model.Page, error) {
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return nil, err
	}
	return repo.ListStarred()
}

// ListRecent returns recently accessed pages for a space
func (s *PageService) ListRecent(spaceSlug string, limit int) ([]*model.Page, error) {
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}
	return repo.ListRecent(limit)
}

// ClearRecent 把单个页面从该空间的「最近访问」中移除，不影响页面本身
func (s *PageService) ClearRecent(spaceSlug string, pageID string) error {
	repo, err := s.getRepo(spaceSlug)
	if err != nil {
		return err
	}
	return repo.ClearAccess(pageID)
}

// ==================== Subpage Block Maintenance ====================
//
// Subpage blocks are custom HTML tags in markdown: <sub-page data-id="uuid"></sub-page>
// For backward compatibility, the old comment format <!-- subpage:UUID --> is also read.
// All maintenance is done server-side so the frontend only needs to render them.

// subpageTagRe matches the new custom tag format.
var subpageTagRe = regexp.MustCompile(`^<sub-page\s+data-id="([a-f0-9]{32})"\s*></sub-page>$`)

// subpageCommentRe matches the legacy HTML comment format (for backward-compatible reading).
var subpageCommentRe = regexp.MustCompile(`^<!--\s*subpage:([a-f0-9]{32})\s*-->$`)

// parseSubpageID tries both tag and comment formats, returns the UUID or empty string.
func parseSubpageID(line string) string {
	trimmed := strings.TrimSpace(line)
	if m := subpageTagRe.FindStringSubmatch(trimmed); len(m) == 2 {
		return m[1]
	}
	if m := subpageCommentRe.FindStringSubmatch(trimmed); len(m) == 2 {
		return m[1]
	}
	return ""
}

// formatSubpageTag returns the custom tag for a subpage ID.
func formatSubpageTag(id string) string {
	return fmt.Sprintf(`<sub-page data-id="%s"></sub-page>`, id)
}

// getDirectChildIDs returns the database IDs of a page's direct child pages.
func (s *PageService) getDirectChildIDs(repo *repository.PageRepository, filePath string) ([]string, error) {
	pageName := strings.TrimSuffix(filepath.Base(filePath), ".md")
	parentDir := filepath.Dir(filePath)
	childDir := filepath.Join(parentDir, pageName)
	childAbsDir := filepath.Join(s.docsDir, childDir)

	entries, err := os.ReadDir(childAbsDir)
	if err != nil {
		return nil, nil
	}

	var ids []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		childRelPath := filepath.Join(childDir, entry.Name())
		childPage, err := repo.GetByPath(childRelPath)
		if err == nil && childPage != nil {
			ids = append(ids, childPage.ID)
		}
	}
	return ids, nil
}

// maintainSubpageBlocks ensures the markdown body has exactly one <sub-page data-id="UUID"></sub-page>
// for each direct child page. It removes stale subpage lines, appends missing ones,
// and updates database sort_order to match the order of subpage tags in the markdown.
// Reads both new tag format and legacy comment format; always writes new tag format.
func (s *PageService) maintainSubpageBlocks(body string, repo *repository.PageRepository, filePath string) string {
	start := time.Now()
	log.Printf("[page-debug] maintainSubpageBlocks start filePath=%s bodyBytes=%d", filePath, len(body))
	// Use GetSiblings for sorted child IDs (sort_order ASC)
	pageName := strings.TrimSuffix(filepath.Base(filePath), ".md")
	parentDir := filepath.Dir(filePath)
	childDir := filepath.Join(parentDir, pageName)
	log.Printf("[page-debug] maintainSubpageBlocks before-GetSiblings filePath=%s childDir=%s elapsed=%s", filePath, childDir, time.Since(start))
	siblings, err := repo.GetSiblings(childDir)
	if err != nil {
		log.Printf("[page-debug] maintainSubpageBlocks GetSiblings-error filePath=%s childDir=%s err=%v elapsed=%s", filePath, childDir, err, time.Since(start))
		return body
	}
	log.Printf("[page-debug] maintainSubpageBlocks after-GetSiblings filePath=%s childDir=%s siblingCount=%d elapsed=%s", filePath, childDir, len(siblings), time.Since(start))

	// Build child ID set
	childIDSet := make(map[string]bool)
	for _, p := range siblings {
		childIDSet[p.ID] = true
	}

	if len(childIDSet) == 0 {
		// No children — remove all subpage lines
		var lines []string
		changed := false
		for _, line := range strings.Split(body, "\n") {
			if parseSubpageID(line) != "" {
				changed = true
			} else {
				lines = append(lines, line)
			}
		}
		if !changed {
			log.Printf("[page-debug] maintainSubpageBlocks no-children-no-change filePath=%s elapsed=%s", filePath, time.Since(start))
			return body
		}
		result := strings.Join(lines, "\n")
		log.Printf("[page-debug] maintainSubpageBlocks no-children-changed filePath=%s resultBytes=%d elapsed=%s", filePath, len(result), time.Since(start))
		return strings.TrimRight(result, "\n")
	}

	// Scan body: collect existing subpage IDs in order, build cleaned lines
	existingSubpageSet := make(map[string]bool)
	var orderedIDs []string // subpage IDs in markdown order
	var cleanedLines []string
	changed := false

	for _, line := range strings.Split(body, "\n") {
		id := parseSubpageID(line)
		if id != "" {
			if childIDSet[id] {
				if !existingSubpageSet[id] {
					existingSubpageSet[id] = true
					orderedIDs = append(orderedIDs, id)
				}
				// Re-write in new tag format (migrates legacy comments)
				newTag := formatSubpageTag(id)
				if strings.TrimSpace(line) != newTag {
					cleanedLines = append(cleanedLines, newTag)
					changed = true
				} else {
					cleanedLines = append(cleanedLines, line)
				}
			} else {
				// Stale subpage line — drop
				changed = true
			}
		} else {
			cleanedLines = append(cleanedLines, line)
		}
	}

	// Find missing subpages (exist in filesystem but not in content)
	var missing []string
	for _, p := range siblings {
		if !existingSubpageSet[p.ID] {
			missing = append(missing, p.ID)
		}
	}

	// Append missing subpages at the end
	for _, id := range missing {
		cleanedLines = append(cleanedLines, formatSubpageTag(id))
		orderedIDs = append(orderedIDs, id)
	}

	// Update database sort_order to match markdown tag order
	if len(orderedIDs) > 0 {
		siblingMap := make(map[string]*model.Page)
		for _, p := range siblings {
			siblingMap[p.ID] = p
		}
		var sortUpdates []repository.SortOrderUpdate
		for i, id := range orderedIDs {
			if p, ok := siblingMap[id]; ok {
				newSort := float64(i)
				if p.SortOrder != newSort {
					sortUpdates = append(sortUpdates, repository.SortOrderUpdate{ID: id, SortOrder: newSort})
				}
			}
		}
		if len(sortUpdates) > 0 {
			log.Printf("[page-debug] maintainSubpageBlocks before-UpdateSortOrders filePath=%s updateCount=%d elapsed=%s", filePath, len(sortUpdates), time.Since(start))
			if err := repo.UpdateSortOrders(sortUpdates); err != nil {
				log.Printf("[maintainSubpageBlocks] failed to update sort_order: %v", err)
				log.Printf("[page-debug] maintainSubpageBlocks UpdateSortOrders-error filePath=%s err=%v elapsed=%s", filePath, err, time.Since(start))
			} else {
				log.Printf("[page-debug] maintainSubpageBlocks after-UpdateSortOrders filePath=%s updateCount=%d elapsed=%s", filePath, len(sortUpdates), time.Since(start))
			}
		}
	}

	// Nothing to change in content
	if len(missing) == 0 && !changed {
		log.Printf("[page-debug] maintainSubpageBlocks no-change filePath=%s orderedCount=%d elapsed=%s", filePath, len(orderedIDs), time.Since(start))
		return body
	}

	result := strings.Join(cleanedLines, "\n")
	log.Printf("[page-debug] maintainSubpageBlocks changed filePath=%s missingCount=%d orderedCount=%d resultBytes=%d elapsed=%s", filePath, len(missing), len(orderedIDs), len(result), time.Since(start))
	return strings.TrimRight(result, "\n")
}

// insertSubpageInParent inserts a <sub-page data-id="childID"></sub-page> tag into the parent page's content.
// Position is determined by afterID:
//   - afterID == nil: insert before the first existing <sub-page> line
//   - afterID != nil: insert after the <sub-page> line matching afterID
//   - no existing <sub-page> lines: append to end
func (s *PageService) insertSubpageInParent(repo *repository.PageRepository, parentID string, childID string, afterID *string) {
	defer s.lockPage(parentID)()
	parent, err := repo.GetByID(parentID)
	if err != nil {
		return
	}

	filePath := filepath.Join(s.docsDir, parent.FilePath)
	raw, err := diagReadFile("insertSubpage", filePath)
	if err != nil {
		return
	}

	fm, body, _ := frontmatter.Parse(raw)

	// Check if subpage line already exists (match both tag and comment format)
	lines := strings.Split(body, "\n")
	for _, line := range lines {
		id := parseSubpageID(line)
		if id == childID {
			return // Already exists
		}
	}

	target := formatSubpageTag(childID)

	// Scan for subpage lines to determine insertion position
	type subpageEntry struct {
		lineIdx int
		id      string
	}
	var subpages []subpageEntry
	for i, line := range lines {
		id := parseSubpageID(line)
		if id != "" {
			subpages = append(subpages, subpageEntry{i, id})
		}
	}

	// No existing subpage lines → append to end
	if len(subpages) == 0 {
		if body != "" && !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		body += target
		assembled := frontmatter.Render(fm, body)
		diagWriteFile("insertSubpage.append", filePath, assembled)
		return
	}

	// Determine insert index
	var insertIdx int
	if afterID != nil {
		// Find the afterID subpage line, insert after it
		insertIdx = subpages[len(subpages)-1].lineIdx + 1 // default: after last subpage
		for _, sp := range subpages {
			if sp.id == *afterID {
				insertIdx = sp.lineIdx + 1
				break
			}
		}
	} else {
		// Insert before the first subpage line
		insertIdx = subpages[0].lineIdx
	}

	// Insert the new line at insertIdx
	result := make([]string, 0, len(lines)+1)
	result = append(result, lines[:insertIdx]...)
	result = append(result, target)
	result = append(result, lines[insertIdx:]...)

	newBody := strings.Join(result, "\n")
	newBody = strings.TrimRight(newBody, "\n")

	assembled := frontmatter.Render(fm, newBody)
	diagWriteFile("insertSubpage.insert", filePath, assembled)
}

// removeSubpageFromParent removes the subpage tag/comment for childID from parent page's content.
func (s *PageService) removeSubpageFromParent(repo *repository.PageRepository, parentID string, childID string) {
	defer s.lockPage(parentID)()
	parent, err := repo.GetByID(parentID)
	if err != nil {
		return
	}

	filePath := filepath.Join(s.docsDir, parent.FilePath)
	raw, err := diagReadFile("removeSubpage", filePath)
	if err != nil {
		return
	}

	fm, body, _ := frontmatter.Parse(raw)

	var lines []string
	for _, line := range strings.Split(body, "\n") {
		id := parseSubpageID(line)
		if id == childID {
			continue // Remove this subpage line
		}
		lines = append(lines, line)
	}

	newBody := strings.Join(lines, "\n")
	newBody = strings.TrimRight(newBody, "\n")

	if newBody == strings.TrimRight(body, "\n") {
		return // Nothing changed
	}

	assembled := frontmatter.Render(fm, newBody)
	diagWriteFile("removeSubpage", filePath, assembled)
}

// findParentPageID determines the parent page ID from a child page's file_path.
// Returns nil if the page is at root level (no parent).
func (s *PageService) findParentPageID(repo *repository.PageRepository, filePath string) *string {
	dir := filepath.Dir(filePath)
	if !strings.Contains(dir, "/") && !strings.Contains(dir, string(filepath.Separator)) {
		return nil
	}

	parentDir := filepath.Dir(dir)
	parentName := filepath.Base(dir)
	parentPath := filepath.Join(parentDir, parentName+".md")

	parent, err := repo.GetByPath(parentPath)
	if err != nil || parent == nil {
		return nil
	}
	return &parent.ID
}

// ==================== UUID Migration ====================
//
// MigrateToUUIDs performs a one-time migration of all per-space .cache.db
// files from INTEGER primary keys to UUID (TEXT) primary keys.
// It also writes UUIDs into every .md file's frontmatter and rewrites
// subpage comments from integer to UUID format.

// oldSubpageRe matches the legacy integer-format subpage comments.
var oldSubpageRe = regexp.MustCompile(`<!--\s*subpage:(\d+)\s*-->`)

func (s *PageService) MigrateToUUIDs() error {
	entries, err := os.ReadDir(s.docsDir)
	if err != nil {
		return fmt.Errorf("failed to read docs directory: %w", err)
	}

	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if entry.Name() == "_assets" {
			continue
		}

		spaceDir := filepath.Join(s.docsDir, entry.Name())
		if err := s.migrateSpaceDB(spaceDir); err != nil {
			log.Printf("Warning: failed to migrate space %s: %v", entry.Name(), err)
		}
	}

	// Clear any cached repo connections so subsequent requests open the fresh (post-migration) DBs
	s.CloseAll()

	return nil
}

// migrateSpaceDB migrates a single space's .cache.db from integer to UUID primary keys.
func (s *PageService) migrateSpaceDB(spaceDir string) error {
	// Skip if already migrated
	markerPath := filepath.Join(spaceDir, ".uuid-migrated")
	if _, err := os.Stat(markerPath); err == nil {
		return nil
	}

	cachePath := filepath.Join(spaceDir, ".cache.db")
	if _, err := os.Stat(cachePath); os.IsNotExist(err) {
		// No cache DB yet — write marker and skip
		os.WriteFile(markerPath, []byte("migrated"), 0644)
		return nil
	}

	// Open old DB and check if migration is needed
	oldDB, err := sql.Open("sqlite3", cachePath)
	if err != nil {
		return fmt.Errorf("failed to open old cache db: %w", err)
	}

	needsMigration, err := s.checkCacheNeedsMigration(oldDB)
	if err != nil {
		return fmt.Errorf("failed to check migration status: %w", err)
	}
	if !needsMigration {
		oldDB.Close()
		os.WriteFile(markerPath, []byte("migrated"), 0644)
		return nil
	}

	log.Printf("Migrating space cache to UUID: %s", filepath.Base(spaceDir))

	// Ensure columns that may have been added later exist (safe no-op if already present)
	oldDB.Exec("ALTER TABLE pages ADD COLUMN is_locked BOOLEAN DEFAULT 0")
	oldDB.Exec("ALTER TABLE pages ADD COLUMN is_starred BOOLEAN DEFAULT 0")
	oldDB.Exec("ALTER TABLE pages ADD COLUMN last_accessed_at DATETIME")

	// Read all old rows with integer IDs
	type oldPageRow struct {
		ID           int
		Title        string
		FilePath     string
		Icon         string
		CoverURL     string
		FullPage     bool
		IsLocked     bool
		SortOrder    float64
		IsStarred    bool
		LastAccessed *time.Time
	}

	rows, err := oldDB.Query(`SELECT id, title, file_path, icon, cover_url, full_page, COALESCE(is_locked, 0), sort_order, COALESCE(is_starred, 0), last_accessed_at FROM pages`)
	if err != nil {
		return fmt.Errorf("failed to read old pages: %w", err)
	}

	var oldPages []oldPageRow
	for rows.Next() {
		var p oldPageRow
		var icon, coverURL sql.NullString
		var lastAccessed sql.NullTime
		if err := rows.Scan(&p.ID, &p.Title, &p.FilePath, &icon, &coverURL, &p.FullPage, &p.IsLocked, &p.SortOrder, &p.IsStarred, &lastAccessed); err != nil {
			rows.Close()
			return fmt.Errorf("failed to scan old page: %w", err)
		}
		if icon.Valid {
			p.Icon = icon.String
		}
		if coverURL.Valid {
			p.CoverURL = coverURL.String
		}
		if lastAccessed.Valid {
			p.LastAccessed = &lastAccessed.Time
		}
		oldPages = append(oldPages, p)
	}
	rows.Close()

	// Build mapping: oldIntID → newUUID
	// Also write UUIDs into .md frontmatters
	idMap := make(map[int]string)
	for _, p := range oldPages {
		absPath := filepath.Join(s.docsDir, p.FilePath)
		raw, err := os.ReadFile(absPath)
		if err != nil {
			// File may have been deleted; generate UUID anyway
			idMap[p.ID] = uuidutil.NewPageID()
			continue
		}

		fm, body, _ := frontmatter.Parse(raw)
		if fm.ID != "" {
			// Already has UUID (maybe manually set or partial migration)
			idMap[p.ID] = fm.ID
		} else {
			newID := uuidutil.NewPageID()
			fm.ID = newID
			assembled := frontmatter.Render(fm, body)
			os.WriteFile(absPath, assembled, 0644)
			idMap[p.ID] = newID
		}
	}

	// Rewrite subpage comments in all .md files within the space
	filepath.WalkDir(spaceDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".md") {
			return nil
		}
		// Skip .trash directory
		if strings.Contains(path, string(filepath.Separator)+".trash") {
			return nil
		}

		raw, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		fm, body, _ := frontmatter.Parse(raw)

		changed := false
		newBody := oldSubpageRe.ReplaceAllStringFunc(body, func(match string) string {
			subMatch := oldSubpageRe.FindStringSubmatch(match)
			if len(subMatch) == 2 {
				var oldID int
				if _, err := fmt.Sscanf(subMatch[1], "%d", &oldID); err == nil {
					if newUUID, ok := idMap[oldID]; ok {
						changed = true
						return formatSubpageTag(newUUID)
					}
				}
			}
			return match
		})

		if changed {
			assembled := frontmatter.Render(fm, newBody)
			os.WriteFile(path, assembled, 0644)
		}
		return nil
	})

	// Close old DB before replacing it
	oldDB.Close()

	// Delete old .cache.db
	if err := os.Remove(cachePath); err != nil {
		return fmt.Errorf("failed to remove old cache db: %w", err)
	}

	// Create new .cache.db with TEXT primary key schema
	newDB, err := repository.OpenSpaceDB(spaceDir)
	if err != nil {
		return fmt.Errorf("failed to create new cache db: %w", err)
	}
	repo := repository.NewPageRepository(newDB)

	for _, p := range oldPages {
		newID, ok := idMap[p.ID]
		if !ok {
			newID = uuidutil.NewPageID()
		}
		page := &model.Page{
			ID:        newID,
			Title:     p.Title,
			FilePath:  p.FilePath,
			Icon:      p.Icon,
			CoverURL:  p.CoverURL,
			FullPage:  p.FullPage,
			IsLocked:  p.IsLocked,
			SortOrder: p.SortOrder,
			IsStarred: p.IsStarred,
		}
		if _, err := repo.Create(page); err != nil {
			log.Printf("Warning: failed to create page %s in new cache: %v", p.FilePath, err)
		}
	}

	newDB.Close()

	// Write migration marker
	os.WriteFile(markerPath, []byte("migrated"), 0644)
	log.Printf("Space migration complete: %s (%d pages)", filepath.Base(spaceDir), len(oldPages))
	return nil
}

// checkCacheNeedsMigration checks if the pages table uses INTEGER primary key.
func (s *PageService) checkCacheNeedsMigration(db *sql.DB) (bool, error) {
	rows, err := db.Query("PRAGMA table_info(pages)")
	if err != nil {
		return false, err
	}
	defer rows.Close()

	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dfltValue interface{}
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); err != nil {
			return false, err
		}
		if name == "id" && strings.Contains(strings.ToUpper(colType), "INTEGER") {
			return true, nil
		}
	}
	return false, nil
}
