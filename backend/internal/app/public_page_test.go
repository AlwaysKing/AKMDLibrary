package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alwaysking/akmdlibrary/internal/model"
)

func TestPublicPageHTTPLifecycle(t *testing.T) {
	application := newTestApplication(t)
	token := loginForAuthorizationTest(t, application, "admin", "admin123")
	space := createSpaceForAuthorizationTest(t, application, token, "PublicAPISpace")
	page := createPageForAuthorizationTest(t, application, token, space.Slug, "Public Page")

	publishBody := map[string]any{
		"password":       "secret-1",
		"allow_subpages": false,
	}
	status, response := doAuthorizationTestRequest(
		t,
		application,
		http.MethodPut,
		"/api/spaces/"+space.Slug+"/pages/"+page.ID+"/publication",
		token,
		bytes.NewReader(mustJSON(t, publishBody)),
	)
	if status != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s", status, response)
	}
	var settings model.PublicPageSettings
	if err := json.Unmarshal(response, &settings); err != nil {
		t.Fatal(err)
	}
	if !settings.Published || settings.AccessKey == "" || !settings.HasPassword {
		t.Fatalf("unexpected publication settings: %#v", settings)
	}
	assertTreePublished := func(want bool) {
		t.Helper()
		status, body := doAuthorizationTestRequest(
			t,
			application,
			http.MethodGet,
			"/api/spaces/"+space.Slug+"/pages",
			token,
			nil,
		)
		if status != http.StatusOK {
			t.Fatalf("page tree status = %d, body = %s", status, body)
		}
		var tree []*model.PageNode
		if err := json.Unmarshal(body, &tree); err != nil {
			t.Fatal(err)
		}
		var find func([]*model.PageNode) bool
		find = func(nodes []*model.PageNode) bool {
			for _, node := range nodes {
				if node.ID == page.ID {
					return node.IsPublished
				}
				if find(node.Children) {
					return true
				}
			}
			return false
		}
		if got := find(tree); got != want {
			t.Fatalf("page tree published = %t, want %t", got, want)
		}
	}
	assertTreePublished(true)
	publishedStatus, publishedBody := doAuthorizationTestRequest(
		t,
		application,
		http.MethodGet,
		"/api/spaces/"+space.Slug+"/pages/published",
		token,
		nil,
	)
	if publishedStatus != http.StatusOK {
		t.Fatalf("published pages status = %d, body = %s", publishedStatus, publishedBody)
	}
	var publishedPages []model.Page
	if err := json.Unmarshal(publishedBody, &publishedPages); err != nil {
		t.Fatal(err)
	}
	if len(publishedPages) != 1 || publishedPages[0].ID != page.ID || !publishedPages[0].IsPublished {
		t.Fatalf("unexpected published pages: %#v", publishedPages)
	}

	infoStatus, infoBody := doAuthorizationTestRequest(
		t,
		application,
		http.MethodGet,
		"/api/public-pages/"+settings.AccessKey,
		"",
		nil,
	)
	if infoStatus != http.StatusOK {
		t.Fatalf("public info status = %d, body = %s", infoStatus, infoBody)
	}
	var info model.PublicPageInfo
	if err := json.Unmarshal(infoBody, &info); err != nil {
		t.Fatal(err)
	}
	if !info.RequiresPassword || info.Unlocked {
		t.Fatalf("unexpected locked info: %#v", info)
	}

	contentStatus, _ := doAuthorizationTestRequest(
		t,
		application,
		http.MethodGet,
		"/api/public-pages/"+settings.AccessKey+"/content",
		"",
		nil,
	)
	if contentStatus != http.StatusUnauthorized {
		t.Fatalf("locked content status = %d, want %d", contentStatus, http.StatusUnauthorized)
	}

	unlockRequest := httptest.NewRequest(
		http.MethodPost,
		"/api/public-pages/"+settings.AccessKey+"/unlock",
		bytes.NewReader(mustJSON(t, map[string]string{"password": "secret-1"})),
	)
	unlockRequest.Header.Set("Content-Type", "application/json")
	unlockRecorder := httptest.NewRecorder()
	application.Handler().ServeHTTP(unlockRecorder, unlockRequest)
	if unlockRecorder.Code != http.StatusOK {
		t.Fatalf("unlock status = %d, body = %s", unlockRecorder.Code, unlockRecorder.Body.String())
	}
	var publicCookie *http.Cookie
	for _, cookie := range unlockRecorder.Result().Cookies() {
		if len(cookie.Name) > len("akmd_public_") && cookie.Name[:len("akmd_public_")] == "akmd_public_" {
			publicCookie = cookie
			break
		}
	}
	if publicCookie == nil {
		t.Fatal("unlock response did not set a public page cookie")
	}

	unlockedStatus, unlockedBody := doAuthorizationTestRequest(
		t,
		application,
		http.MethodGet,
		"/api/public-pages/"+settings.AccessKey+"/content",
		"",
		nil,
	)
	if unlockedStatus != http.StatusUnauthorized {
		t.Fatalf("cookie-less content status = %d, want %d", unlockedStatus, http.StatusUnauthorized)
	}
	_ = unlockedBody
	request := httptest.NewRequest(
		http.MethodGet,
		"/api/public-pages/"+settings.AccessKey+"/content",
		nil,
	)
	request.AddCookie(publicCookie)
	contentRecorder := httptest.NewRecorder()
	application.Handler().ServeHTTP(contentRecorder, request)
	if contentRecorder.Code != http.StatusOK {
		t.Fatalf("unlocked content status = %d, body = %s", contentRecorder.Code, contentRecorder.Body.String())
	}

	if status := doTestRequest(
		t,
		application,
		http.MethodDelete,
		"/api/spaces/"+space.Slug+"/pages/"+page.ID+"/publication",
		token,
		nil,
	); status != http.StatusNoContent {
		t.Fatalf("unpublish status = %d, want %d", status, http.StatusNoContent)
	}
	missingStatus, _ := doAuthorizationTestRequest(
		t,
		application,
		http.MethodGet,
		"/api/public-pages/"+settings.AccessKey,
		"",
		nil,
	)
	if missingStatus != http.StatusNotFound {
		t.Fatalf("unpublished info status = %d, want %d", missingStatus, http.StatusNotFound)
	}
	assertTreePublished(false)
	emptyPublishedStatus, emptyPublishedBody := doAuthorizationTestRequest(
		t,
		application,
		http.MethodGet,
		"/api/spaces/"+space.Slug+"/pages/published",
		token,
		nil,
	)
	if emptyPublishedStatus != http.StatusOK {
		t.Fatalf("empty published pages status = %d, body = %s", emptyPublishedStatus, emptyPublishedBody)
	}
	var emptyPublishedPages []model.Page
	if err := json.Unmarshal(emptyPublishedBody, &emptyPublishedPages); err != nil {
		t.Fatal(err)
	}
	if len(emptyPublishedPages) != 0 {
		t.Fatalf("unpublished pages still listed: %#v", emptyPublishedPages)
	}
	missingPageStatus, _ := doAuthorizationTestRequest(
		t,
		application,
		http.MethodPut,
		"/api/spaces/"+space.Slug+"/pages/00000000000000000000000000000000/publication",
		token,
		bytes.NewReader(mustJSON(t, map[string]any{"allow_subpages": false})),
	)
	if missingPageStatus != http.StatusNotFound {
		t.Fatalf("publish missing page status = %d, want %d", missingPageStatus, http.StatusNotFound)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
