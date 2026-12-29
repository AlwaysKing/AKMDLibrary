package service

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alwaysking/akmdlibrary/internal/model"
	"github.com/alwaysking/akmdlibrary/internal/repository"
)

func newPublicPageServiceTest(t *testing.T) (*PublicPageService, *PageService, string) {
	t.Helper()
	root := t.TempDir()
	docsDir := filepath.Join(root, "docs")
	if err := os.MkdirAll(filepath.Join(docsDir, "docs"), 0755); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		t.Fatal(err)
	}
	db, err := repository.NewDB(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	spaceRepo := repository.NewSpaceRepository(db)
	if _, err := spaceRepo.Create(&model.CreateSpaceRequest{Name: "Docs"}, "docs"); err != nil {
		t.Fatal(err)
	}
	publicRepo := repository.NewPublicPageRepository(db.DB)
	pageService := NewPageService(docsDir)
	publicService := NewPublicPageService(publicRepo, spaceRepo, pageService, "test-secret")
	return publicService, pageService, docsDir
}

func createPublicPageTest(t *testing.T, pageService *PageService, title, parentID string) *model.Page {
	t.Helper()
	req := &model.CreatePageRequest{Title: title}
	if parentID != "" {
		req.ParentID = &parentID
	}
	page, err := pageService.Create("docs", req, 1)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestPublicPageSanitizesSubpagesAndUnsupportedBlocks(t *testing.T) {
	publicService, pageService, _ := newPublicPageServiceTest(t)
	root := createPublicPageTest(t, pageService, "公开根页面", "")
	child := createPublicPageTest(t, pageService, "子页面", root.ID)
	unrelated := createPublicPageTest(t, pageService, "非公开页面", "")

	content := strings.Join([]string{
		"# 正文",
		"<sub-page data-id=\"" + child.ID + "\"></sub-page>",
		"正文中的[子页面链接](/s/docs/p/" + child.ID + ")",
		"<page-ref data-id=\"" + unrelated.ID + "\"></page-ref>",
		"<database src=\"/api/spaces/docs/databases/private\">",
		"secret rows",
		"</database>",
	}, "\n")
	if _, err := pageService.Update("docs", root.ID, &model.UpdatePageRequest{Content: content}); err != nil {
		t.Fatal(err)
	}
	fullPage := true
	if _, err := pageService.UpdateMeta("docs", root.ID, &model.UpdatePageMetaRequest{FullPage: &fullPage}); err != nil {
		t.Fatal(err)
	}

	settings, err := publicService.Publish("docs", root.ID, &model.UpdatePublicPageRequest{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	view, err := publicService.GetContent(settings.AccessKey, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !view.FullPage {
		t.Fatal("public page did not preserve full_page metadata")
	}
	if strings.Contains(view.Content, child.ID) || strings.Contains(view.Content, unrelated.ID) {
		t.Fatalf("public content leaked internal page ids: %q", view.Content)
	}
	if strings.Contains(view.Content, "](/s/") || strings.Contains(view.Content, "#public-page-link-unavailable") {
		t.Fatalf("blocked inline page link was retained: %q", view.Content)
	}
	if strings.Contains(view.Content, "secret rows") || strings.Contains(view.Content, "<database") {
		t.Fatalf("public content leaked database block: %q", view.Content)
	}
	if got := strings.Count(view.Content, "<public-unavailable data-kind=\"subpage\"></public-unavailable>"); got != 1 {
		t.Fatalf("blocked subpage count = %d, content = %q", got, view.Content)
	}
	if _, err := publicService.GetContent(settings.AccessKey, child.ID, ""); !errors.Is(err, ErrPublicPageNotFound) {
		t.Fatalf("child access error = %v, want ErrPublicPageNotFound", err)
	}

	allow := true
	settings, err = publicService.Publish("docs", root.ID, &model.UpdatePublicPageRequest{AllowSubpages: &allow}, 1)
	if err != nil {
		t.Fatal(err)
	}
	view, err = publicService.GetContent(settings.AccessKey, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(view.Content, `<public-link data-kind="subpage" data-page-id="`+child.ID+`"`) {
		t.Fatalf("allowed subpage was not linked: %q", view.Content)
	}
	if !strings.Contains(view.Content, "[子页面链接](/public/"+settings.AccessKey+"/"+child.ID+")") {
		t.Fatalf("allowed inline page link was not rewritten: %q", view.Content)
	}
	if strings.Contains(view.Content, unrelated.ID) {
		t.Fatalf("unrelated page leaked while subpages are allowed: %q", view.Content)
	}
	childView, err := publicService.GetContent(settings.AccessKey, child.ID, "")
	if err != nil {
		t.Fatalf("allowed child was denied: %v", err)
	}
	if len(childView.Breadcrumb) != 2 ||
		childView.Breadcrumb[0].Title != "公开根页面" ||
		childView.Breadcrumb[1].Title != "子页面" {
		t.Fatalf("unexpected child breadcrumb: %#v", childView.Breadcrumb)
	}
	if _, err := publicService.GetContent(settings.AccessKey, unrelated.ID, ""); !errors.Is(err, ErrPublicPageNotFound) {
		t.Fatalf("unrelated page access error = %v, want ErrPublicPageNotFound", err)
	}
}

func TestPublicPagePasswordSessionsAndRepublish(t *testing.T) {
	publicService, pageService, _ := newPublicPageServiceTest(t)
	root := createPublicPageTest(t, pageService, "密码页面", "")
	password := "secret-1"
	settings, err := publicService.Publish("docs", root.ID, &model.UpdatePublicPageRequest{
		Password: &password,
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !settings.HasPassword {
		t.Fatal("published page should have a password")
	}
	if _, err := publicService.GetContent(settings.AccessKey, "", ""); !errors.Is(err, ErrPublicPasswordRequired) {
		t.Fatalf("locked content error = %v, want ErrPublicPasswordRequired", err)
	}
	if _, _, err := publicService.Unlock(settings.AccessKey, "wrong", "client-1"); !errors.Is(err, ErrPublicInvalidPassword) {
		t.Fatalf("wrong password error = %v, want ErrPublicInvalidPassword", err)
	}
	token, _, err := publicService.Unlock(settings.AccessKey, password, "client-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := publicService.GetContent(settings.AccessKey, "", token); err != nil {
		t.Fatalf("unlocked content failed: %v", err)
	}

	newPassword := "secret-2"
	if _, err := publicService.Publish("docs", root.ID, &model.UpdatePublicPageRequest{
		Password: &newPassword,
	}, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := publicService.GetContent(settings.AccessKey, "", token); !errors.Is(err, ErrPublicPasswordRequired) {
		t.Fatalf("old session remained valid after password change: %v", err)
	}

	oldAccessKey := settings.AccessKey
	if err := publicService.Unpublish("docs", root.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := publicService.Info(oldAccessKey, ""); !errors.Is(err, ErrPublicPageNotFound) {
		t.Fatalf("old address error = %v, want ErrPublicPageNotFound", err)
	}
	replacement, err := publicService.Publish("docs", root.ID, &model.UpdatePublicPageRequest{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if replacement.AccessKey == oldAccessKey {
		t.Fatal("republish reused the invalidated access key")
	}
}

func TestPublicPageEscapesUserAuthoredDirectives(t *testing.T) {
	publicService, pageService, docsDir := newPublicPageServiceTest(t)
	root := createPublicPageTest(t, pageService, "根页面", "")
	externalAssetURL := "HTTPS://CDN.EXAMPLE.COM/api/spaces/docs/pages/" + root.ID + "/assets/image.png"
	content := "<public-link data-page-id=\"0123456789abcdef0123456789abcdef\"></public-link>\n" +
		externalAssetURL
	if _, err := pageService.Update("docs", root.ID, &model.UpdatePageRequest{Content: content}); err != nil {
		t.Fatal(err)
	}
	settings, err := publicService.Publish("docs", root.ID, &model.UpdatePublicPageRequest{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	view, err := publicService.GetContent(settings.AccessKey, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(view.Content, "<public-link") {
		t.Fatalf("user-authored public directive was not escaped: %q", view.Content)
	}
	if !strings.Contains(view.Content, externalAssetURL) {
		t.Fatalf("external asset URL was rewritten: %q", view.Content)
	}

	assetsDir := filepath.Join(docsDir, "docs", "_assets")
	if err := os.MkdirAll(assetsDir, 0755); err != nil {
		t.Fatal(err)
	}
	secretPath := filepath.Join(docsDir, "docs", "secret.txt")
	if err := os.WriteFile(secretPath, []byte("outside assets"), 0644); err != nil {
		t.Fatal(err)
	}
	validAssetPath := filepath.Join(assetsDir, "allowed.txt")
	if err := os.WriteFile(validAssetPath, []byte("allowed asset"), 0644); err != nil {
		t.Fatal(err)
	}
	if resolved, err := pageService.GetAssetPath("docs", root.ID, "allowed.txt"); err != nil || filepath.Base(resolved) != "allowed.txt" {
		t.Fatalf("valid asset path = %q, err = %v", resolved, err)
	}
	if _, err := pageService.GetAssetPath("docs", root.ID, "../secret.txt"); err == nil {
		t.Fatal("public page asset path traversal was accepted")
	}
	if err := os.Symlink(secretPath, filepath.Join(assetsDir, "linked-secret.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := pageService.GetAssetPath("docs", root.ID, "linked-secret.txt"); err == nil {
		t.Fatal("public page asset symlink escape was accepted")
	}
}
