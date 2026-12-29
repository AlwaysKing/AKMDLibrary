package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	databaseService := NewDatabaseService(docsDir)
	publicService := NewPublicPageService(publicRepo, spaceRepo, pageService, databaseService, "test-secret")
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

func TestPublicPageIncludesSanitizedDatabaseView(t *testing.T) {
	publicService, pageService, docsDir := newPublicPageServiceTest(t)
	databaseService := NewDatabaseService(docsDir)
	root := createPublicPageTest(t, pageService, "数据库公开页", "")

	database, err := databaseService.Create("docs", model.CreateDatabaseRequest{
		Name: "任务数据库",
		Icon: "📋",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(database.Columns) == 0 {
		t.Fatal("created database has no columns")
	}
	secretColumn, err := databaseService.AddColumn("docs", database.ID, model.CreateDatabaseColumnRequest{
		Name:   "密钥",
		Type:   "text",
		Config: map[string]any{"secret": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	titleColumnID := database.Columns[0].ID
	secretColumnID := ""
	for _, column := range secretColumn.Columns {
		if column.Name == "密钥" {
			secretColumnID = column.ID
			break
		}
	}
	if secretColumnID == "" {
		t.Fatal("secret column was not created")
	}
	hiddenDetail, err := databaseService.AddColumn("docs", database.ID, model.CreateDatabaseColumnRequest{
		Name: "隐藏列",
		Type: "text",
	})
	if err != nil {
		t.Fatal(err)
	}
	hiddenColumnID := hiddenDetail.Columns[len(hiddenDetail.Columns)-1].ID
	formulaDetail, err := databaseService.AddColumn("docs", database.ID, model.CreateDatabaseColumnRequest{
		Name:   "标题副本",
		Type:   "formula",
		Config: map[string]any{"formula": `concat("任务:", prop("` + titleColumnID + `"))`},
	})
	if err != nil {
		t.Fatal(err)
	}
	formulaColumnID := formulaDetail.Columns[len(formulaDetail.Columns)-1].ID
	createdRow, err := databaseService.CreateRow("docs", database.ID, "tester", map[string]string{
		titleColumnID:  "公开任务",
		secretColumnID: "private-value",
		hiddenColumnID: "hidden-value",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := databaseService.CreateRow("docs", database.ID, "tester", map[string]string{
		titleColumnID:  "被筛选任务",
		secretColumnID: "another-private",
		hiddenColumnID: "another-hidden",
	}); err != nil {
		t.Fatal(err)
	}

	content := strings.Join([]string{
		"# 数据库页面",
		`<database src="` + database.ID + `" view="public-view" title="公开任务视图" icon="📋">`,
		`<view id="public-view" type="table" name="公开视图" source="` + database.ID + `" show-source-title="true">`,
		"<column>",
		`<rule property="` + titleColumnID + `" width="180"/>`,
		`<rule property="` + secretColumnID + `" width="140"/>`,
		`<rule property="` + hiddenColumnID + `" hidden="true"/>`,
		`<rule property="` + formulaColumnID + `" width="180"/>`,
		"</column>",
		`<source-filter op="and"><rule id="public-filter" property="` + titleColumnID + `" op="equals" value="公开任务"/></source-filter>`,
		`<sort><rule id="public-sort" property="` + titleColumnID + `" dir="asc"/></sort>`,
		"<limit>50</limit>",
		"</view>",
		`<view id="second-view" type="list" name="标题列表" source="` + database.ID + `">`,
		"<column>",
		`<rule property="` + titleColumnID + `" width="180"/>`,
		"</column>",
		"</view>",
		"</database>",
	}, "\n")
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
	if !strings.Contains(view.Content, `<public-database data-key="database-1"></public-database>`) {
		t.Fatalf("database block was not converted: %q", view.Content)
	}
	if strings.Contains(view.Content, database.ID) || strings.Contains(view.Content, createdRow.UUID) {
		t.Fatalf("public content leaked database or row id: %q", view.Content)
	}
	publicDatabase, ok := view.Databases["database-1"]
	if !ok {
		t.Fatalf("public database payload missing: %#v", view.Databases)
	}
	if publicDatabase.Title != "公开任务视图" || publicDatabase.DefaultViewID != "public-view" {
		t.Fatalf("unexpected public database: %#v", publicDatabase)
	}
	if len(publicDatabase.Views) != 2 {
		t.Fatalf("public database view count = %d, want 2", len(publicDatabase.Views))
	}
	publicView := publicDatabase.Views[0]
	if publicView.ViewMarkdown == "" {
		t.Fatal("public database view markdown is empty")
	}
	if strings.Contains(publicView.ViewMarkdown, database.ID) {
		t.Fatalf("view config leaked database id: %q", publicView.ViewMarkdown)
	}
	if strings.Contains(publicView.ViewMarkdown, "<source-filter") ||
		strings.Contains(publicView.ViewMarkdown, "<sort>") ||
		strings.Contains(publicView.ViewMarkdown, hiddenColumnID) {
		t.Fatalf("view config retained server-applied or hidden rules: %q", publicView.ViewMarkdown)
	}
	if len(publicView.Rows) != 1 {
		t.Fatalf("public database row count = %d, want 1", len(publicView.Rows))
	}
	if publicView.Rows[0].ID == createdRow.UUID {
		t.Fatal("public database exposed the internal row id")
	}
	if publicView.Rows[0].Values[titleColumnID] != "公开任务" {
		t.Fatalf("public database lost visible value: %#v", publicView.Rows[0].Values)
	}
	if publicView.Rows[0].Values[secretColumnID] != "••••••" {
		t.Fatalf("public database exposed secret value: %#v", publicView.Rows[0].Values)
	}
	if publicView.Rows[0].Values[formulaColumnID] != "••••••" {
		t.Fatalf("public database exposed a formula while secret columns exist: %#v", publicView.Rows[0].Values)
	}
	if _, leaked := publicView.Rows[0].Values[hiddenColumnID]; leaked {
		t.Fatalf("public database included hidden column value: %#v", publicView.Rows[0].Values)
	}
	if strings.Contains(view.Content+publicView.ViewMarkdown, "private-value") {
		t.Fatal("public database response contains a secret value")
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

func TestPublicDatabaseFilterEdgeCases(t *testing.T) {
	multiColumn := model.DatabaseColumn{ID: "tags", Type: "multi_select"}
	row := publicDatabaseProjectedRow{
		row:   model.DatabaseRow{Values: map[string]string{"tags": "[]"}},
		props: map[string]any{"tags": "[]"},
	}
	if !matchesPublicDatabaseFilter(row, publicDatabaseFilterRule{
		property: "tags",
		op:       "is_empty",
	}, multiColumn) {
		t.Fatal("empty JSON multi-select value was not treated as empty")
	}
	if matchesPublicDatabaseFilter(row, publicDatabaseFilterRule{
		property: "tags",
		op:       "is_not_empty",
	}, multiColumn) {
		t.Fatal("empty JSON multi-select value was treated as non-empty")
	}

	now := time.Now()
	today := fmt.Sprintf("%04d-%02d-%02d", now.Year(), now.Month(), now.Day())
	dateColumn := model.DatabaseColumn{ID: "date", Type: "date"}
	dateRow := publicDatabaseProjectedRow{
		row:   model.DatabaseRow{Values: map[string]string{"date": today}},
		props: map[string]any{"date": today},
	}
	if !matchesPublicDatabaseFilter(dateRow, publicDatabaseFilterRule{
		property: "date",
		op:       "relative_to_today",
		value:    "this_month",
	}, dateColumn) {
		t.Fatal("this_month did not include today")
	}
	if matchesPublicDatabaseFilter(dateRow, publicDatabaseFilterRule{
		property: "date",
		op:       "relative_to_today",
		value:    "last_month",
	}, dateColumn) {
		t.Fatal("last_month unexpectedly included today")
	}
	timestampRow := publicDatabaseProjectedRow{
		row:   model.DatabaseRow{Values: map[string]string{"date": fmt.Sprint(now.Unix())}},
		props: map[string]any{"date": fmt.Sprint(now.Unix())},
	}
	if !matchesPublicDatabaseFilter(timestampRow, publicDatabaseFilterRule{
		property: "date",
		op:       "equals",
		value:    today,
	}, dateColumn) {
		t.Fatal("epoch timestamp was not normalized to the local calendar day")
	}
	if !matchesPublicDatabaseFilter(timestampRow, publicDatabaseFilterRule{
		property: "date",
		op:       "relative_to_today",
		value:    "this_week",
	}, dateColumn) {
		t.Fatal("epoch timestamp was not included in this_week")
	}
}
