package app

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/alwaysking/akmdlibrary/internal/middleware"
	"github.com/alwaysking/akmdlibrary/internal/model"
)

func TestSpaceAdministrationAuthorization(t *testing.T) {
	application := newTestApplication(t)
	adminToken := loginForAuthorizationTest(t, application, "admin", "admin123")

	outsider := createUserForAuthorizationTest(t, application, adminToken, "outsider")
	viewer := createUserForAuthorizationTest(t, application, adminToken, "viewer")
	editor := createUserForAuthorizationTest(t, application, adminToken, "editor")
	outsiderToken, outsiderAssetCookie := loginSessionForAuthorizationTest(t, application, "outsider", "test-password")
	viewerToken, viewerAssetCookie := loginSessionForAuthorizationTest(t, application, "viewer", "test-password")
	editorToken := loginForAuthorizationTest(t, application, "editor", "test-password")

	space := createSpaceForAuthorizationTest(t, application, adminToken, "PrivateSpace")
	viewerMember := addMemberForAuthorizationTest(t, application, adminToken, space.Slug, viewer.ID, "viewer")
	editorMember := addMemberForAuthorizationTest(t, application, adminToken, space.Slug, editor.ID, "editor")
	if status := doTestRequest(t, application, http.MethodPut, "/api/spaces/"+space.Slug+"/feature-flags", adminToken, model.FeatureFlags{Git: true}); status != http.StatusOK {
		t.Fatalf("enable git status = %d, want %d", status, http.StatusOK)
	}

	if status := doTestRequest(t, application, http.MethodGet, "/api/spaces/"+space.Slug, outsiderToken, nil); status != http.StatusForbidden {
		t.Fatalf("outsider GET space status = %d, want %d", status, http.StatusForbidden)
	}
	if status := doTestRequest(t, application, http.MethodGet, "/api/spaces/"+space.Slug+"/members", outsiderToken, nil); status != http.StatusForbidden {
		t.Fatalf("outsider GET members status = %d, want %d", status, http.StatusForbidden)
	}

	for _, token := range []string{viewerToken, editorToken} {
		if status := doTestRequest(t, application, http.MethodGet, "/api/spaces/"+space.Slug, token, nil); status != http.StatusOK {
			t.Fatalf("member GET space status = %d, want %d", status, http.StatusOK)
		}
		if status := doTestRequest(t, application, http.MethodGet, "/api/spaces/"+space.Slug+"/members", token, nil); status != http.StatusOK {
			t.Fatalf("member GET members status = %d, want %d", status, http.StatusOK)
		}
	}

	memberCredentials := []struct {
		name     string
		token    string
		memberID int
	}{
		{name: "viewer", token: viewerToken, memberID: viewerMember.ID},
		{name: "editor", token: editorToken, memberID: editorMember.ID},
	}
	managementRequests := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{name: "create space", method: http.MethodPost, path: "/api/spaces", body: map[string]any{"name": "Unauthorized Space"}},
		{name: "update space", method: http.MethodPut, path: "/api/spaces/" + space.Slug, body: map[string]any{"description": "changed"}},
		{name: "delete space", method: http.MethodDelete, path: "/api/spaces/" + space.Slug},
		{name: "refresh space", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/refresh"},
		{name: "update feature flags", method: http.MethodPut, path: "/api/spaces/" + space.Slug + "/feature-flags", body: model.FeatureFlags{}},
		{name: "add member", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/members", body: model.AddMemberRequest{UserID: outsider.ID, Role: "viewer"}},
		{name: "update self role", method: http.MethodPut, path: "/api/spaces/" + space.Slug + "/members/1", body: model.UpdateMemberRequest{Role: "viewer"}},
		{name: "delete self membership", method: http.MethodDelete, path: "/api/spaces/" + space.Slug + "/members/1"},
	}

	for _, credentials := range memberCredentials {
		for _, request := range managementRequests {
			path := request.path
			if request.name == "update self role" || request.name == "delete self membership" {
				path = "/api/spaces/" + space.Slug + "/members/" + strconv.Itoa(credentials.memberID)
			}
			status := doTestRequest(t, application, request.method, path, credentials.token, request.body)
			if status != http.StatusForbidden {
				t.Fatalf("%s %s status = %d, want %d", credentials.name, request.name, status, http.StatusForbidden)
			}
		}
	}

	page := createPageForAuthorizationTest(t, application, editorToken, space.Slug, "Editor Page")
	contentWriteRequests := []struct {
		name   string
		method string
		path   string
	}{
		{name: "create page", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/pages"},
		{name: "update page", method: http.MethodPut, path: "/api/spaces/" + space.Slug + "/pages/" + page.ID},
		{name: "update page meta", method: http.MethodPut, path: "/api/spaces/" + space.Slug + "/pages/" + page.ID + "/meta"},
		{name: "duplicate page", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/pages/" + page.ID + "/duplicate"},
		{name: "restore page", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/pages/" + page.ID + "/restore"},
		{name: "move page", method: http.MethodPut, path: "/api/spaces/" + space.Slug + "/pages/" + page.ID + "/move"},
		{name: "delete page", method: http.MethodDelete, path: "/api/spaces/" + space.Slug + "/pages/" + page.ID},
		{name: "update synced block", method: http.MethodPut, path: "/api/spaces/" + space.Slug + "/synced-block/source"},
		{name: "wrap synced block", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/synced-block/wrap-source"},
		{name: "delete synced block", method: http.MethodDelete, path: "/api/spaces/" + space.Slug + "/synced-block/source"},
		{name: "restore trash", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/trash/restore"},
		{name: "permanent delete trash", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/trash/delete"},
		{name: "git commit", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/git/commit"},
		{name: "git restore", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/git/restore"},
		{name: "git push", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/git/push"},
		{name: "git pull", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/git/pull"},
		{name: "update git config", method: http.MethodPut, path: "/api/spaces/" + space.Slug + "/git/config"},
		{name: "update git credential", method: http.MethodPut, path: "/api/spaces/" + space.Slug + "/git/credentials"},
		{name: "delete git credential", method: http.MethodDelete, path: "/api/spaces/" + space.Slug + "/git/credentials"},
		{name: "update shared file", method: http.MethodPut, path: "/api/spaces/" + space.Slug + "/files/content?path=_files/viewer.txt"},
		{name: "upload shared file", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/files/upload"},
		{name: "rename shared file", method: http.MethodPut, path: "/api/spaces/" + space.Slug + "/files/rename"},
		{name: "delete shared file", method: http.MethodDelete, path: "/api/spaces/" + space.Slug + "/files?path=_files/viewer.txt"},
		{name: "create database", method: http.MethodPost, path: "/api/spaces/" + space.Slug + "/databases"},
	}
	for _, request := range contentWriteRequests {
		if status := doTestRequest(t, application, request.method, request.path, viewerToken, map[string]any{}); status != http.StatusForbidden {
			t.Fatalf("viewer %s status = %d, want %d", request.name, status, http.StatusForbidden)
		}
	}
	if status := doTestRequest(t, application, http.MethodGet, "/api/spaces/"+space.Slug+"/files", viewerToken, nil); status != http.StatusOK {
		t.Fatalf("viewer list files status = %d, want %d", status, http.StatusOK)
	}
	if status := doMultipartTestRequest(t, application, "/api/upload", viewerToken, map[string]string{
		"page_id":    page.ID,
		"space_slug": space.Slug,
	}); status != http.StatusForbidden {
		t.Fatalf("viewer page upload status = %d, want %d", status, http.StatusForbidden)
	}
	status, uploadResponse := doMultipartAuthorizationTestRequest(t, application, "/api/upload", editorToken, map[string]string{
		"page_id":    page.ID,
		"space_slug": space.Slug,
	})
	if status != http.StatusOK {
		t.Fatalf("editor page upload status = %d, want %d", status, http.StatusOK)
	}
	var uploadResult struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(uploadResponse, &uploadResult); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}
	if uploadResult.Path == "" {
		t.Fatal("editor page upload returned an empty asset path")
	}
	if status := doTestRequest(t, application, http.MethodGet, uploadResult.Path, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated asset GET status = %d, want %d", status, http.StatusUnauthorized)
	}
	if status := doCookieTestRequest(t, application, http.MethodGet, uploadResult.Path, outsiderAssetCookie); status != http.StatusForbidden {
		t.Fatalf("outsider asset GET status = %d, want %d", status, http.StatusForbidden)
	}
	if status := doCookieTestRequest(t, application, http.MethodGet, uploadResult.Path, viewerAssetCookie); status != http.StatusOK {
		t.Fatalf("viewer asset GET status = %d, want %d", status, http.StatusOK)
	}
	if status := doTestRequest(t, application, http.MethodGet, uploadResult.Path, editorToken, nil); status != http.StatusOK {
		t.Fatalf("editor Bearer asset GET status = %d, want %d", status, http.StatusOK)
	}
	if status := doCookieTestRequest(t, application, http.MethodGet, "/api/spaces/"+space.Slug, viewerAssetCookie); status != http.StatusUnauthorized {
		t.Fatalf("asset cookie on regular API status = %d, want %d", status, http.StatusUnauthorized)
	}

	status, genericUploadOne := doMultipartAuthorizationTestRequest(t, application, "/api/upload", editorToken, nil)
	if status != http.StatusOK {
		t.Fatalf("generic upload status = %d, want %d", status, http.StatusOK)
	}
	_, genericUploadTwo := doMultipartAuthorizationTestRequest(t, application, "/api/upload", editorToken, nil)
	var genericOne, genericTwo struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(genericUploadOne, &genericOne); err != nil {
		t.Fatalf("decode first generic upload: %v", err)
	}
	if err := json.Unmarshal(genericUploadTwo, &genericTwo); err != nil {
		t.Fatalf("decode second generic upload: %v", err)
	}
	if genericOne.Path == genericTwo.Path {
		t.Fatalf("same-name uploads used the same storage path: %s", genericOne.Path)
	}
	if status := doTestRequest(t, application, http.MethodGet, genericOne.Path, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated generic asset status = %d, want %d", status, http.StatusUnauthorized)
	}
	genericRecorder := doCookieRecorder(t, application, http.MethodGet, genericOne.Path, viewerAssetCookie)
	if genericRecorder.Code != http.StatusOK {
		t.Fatalf("authenticated generic asset status = %d, want %d", genericRecorder.Code, http.StatusOK)
	}
	if genericRecorder.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("generic text asset Content-Type = %q", genericRecorder.Header().Get("Content-Type"))
	}
	if disposition := genericRecorder.Header().Get("Content-Disposition"); !strings.HasPrefix(disposition, "attachment;") {
		t.Fatalf("generic text asset Content-Disposition = %q", disposition)
	}
	if status := doTestRequest(t, application, http.MethodGet, "/api/icons/1/test.png", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated icon status = %d, want %d", status, http.StatusUnauthorized)
	}
	if status := doTestRequest(t, application, http.MethodPost, "/api/icons/use", viewerToken, map[string]string{
		"icon_name":  "test.png",
		"page_id":    page.ID,
		"space_slug": space.Slug,
	}); status != http.StatusForbidden {
		t.Fatalf("viewer use icon status = %d, want %d", status, http.StatusForbidden)
	}
	if status := doTestRequest(t, application, http.MethodPost, "/api/covers/use", viewerToken, map[string]string{
		"cover_name": "test.png",
		"page_id":    page.ID,
		"space_slug": space.Slug,
	}); status != http.StatusForbidden {
		t.Fatalf("viewer use cover status = %d, want %d", status, http.StatusForbidden)
	}

	if status := doTestRequest(t, application, http.MethodGet, "/api/spaces/"+space.Slug, adminToken, nil); status != http.StatusOK {
		t.Fatalf("global admin GET space status = %d, want %d", status, http.StatusOK)
	}
	if status := doTestRequest(t, application, http.MethodPut, "/api/spaces/"+space.Slug, adminToken, map[string]any{"description": "managed by admin"}); status != http.StatusOK {
		t.Fatalf("global admin update space status = %d, want %d", status, http.StatusOK)
	}

	disposable := createSpaceForAuthorizationTest(t, application, adminToken, "DisposableSpace")
	if status := doTestRequest(t, application, http.MethodDelete, "/api/spaces/"+disposable.Slug, adminToken, nil); status != http.StatusNoContent {
		t.Fatalf("global admin delete space status = %d, want %d", status, http.StatusNoContent)
	}
}

func newTestApplication(t *testing.T) *App {
	t.Helper()
	root := t.TempDir()
	application, err := New(Config{
		DocsDir:      filepath.Join(root, "docs"),
		DataDir:      filepath.Join(root, "data"),
		FrontendDist: filepath.Join(root, "html"),
		JWTSecret:    "authorization-test-secret",
	})
	if err != nil {
		t.Fatalf("create application: %v", err)
	}
	t.Cleanup(func() {
		if err := application.Close(); err != nil {
			t.Errorf("close application: %v", err)
		}
	})
	return application
}

func loginForAuthorizationTest(t *testing.T, application *App, username, password string) string {
	t.Helper()
	token, _ := loginSessionForAuthorizationTest(t, application, username, password)
	return token
}

func loginSessionForAuthorizationTest(t *testing.T, application *App, username, password string) (string, *http.Cookie) {
	t.Helper()
	body, err := json.Marshal(model.LoginRequest{Username: username, Password: password})
	if err != nil {
		t.Fatalf("marshal login request: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	application.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("login %s status = %d, body = %s", username, recorder.Code, recorder.Body.String())
	}
	var result struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	var assetCookie *http.Cookie
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == middleware.AssetTokenCookieName && cookie.Value != "" {
			assetCookie = cookie
			break
		}
	}
	if assetCookie == nil {
		t.Fatalf("login %s did not set %s", username, middleware.AssetTokenCookieName)
	}
	return result.Token, assetCookie
}

func createUserForAuthorizationTest(t *testing.T, application *App, adminToken, username string) model.User {
	t.Helper()
	body, err := json.Marshal(model.CreateUserRequest{
		Username:    username,
		Password:    "test-password",
		DisplayName: username,
		Role:        "user",
	})
	if err != nil {
		t.Fatalf("marshal create user request: %v", err)
	}
	status, response := doAuthorizationTestRequest(t, application, http.MethodPost, "/api/users", adminToken, bytes.NewReader(body))
	if status != http.StatusCreated {
		t.Fatalf("create user %s status = %d, body = %s", username, status, response)
	}
	var user model.User
	if err := json.Unmarshal(response, &user); err != nil {
		t.Fatalf("decode create user response: %v", err)
	}
	return user
}

func createSpaceForAuthorizationTest(t *testing.T, application *App, adminToken, name string) model.Space {
	t.Helper()
	body, err := json.Marshal(model.CreateSpaceRequest{Name: name})
	if err != nil {
		t.Fatalf("marshal create space request: %v", err)
	}
	status, response := doAuthorizationTestRequest(t, application, http.MethodPost, "/api/spaces", adminToken, bytes.NewReader(body))
	if status != http.StatusCreated {
		t.Fatalf("create space %s status = %d, body = %s", name, status, response)
	}
	var space model.Space
	if err := json.Unmarshal(response, &space); err != nil {
		t.Fatalf("decode create space response: %v", err)
	}
	return space
}

func createPageForAuthorizationTest(t *testing.T, application *App, token, slug, title string) model.Page {
	t.Helper()
	body, err := json.Marshal(model.CreatePageRequest{Title: title})
	if err != nil {
		t.Fatalf("marshal create page request: %v", err)
	}
	status, response := doAuthorizationTestRequest(t, application, http.MethodPost, "/api/spaces/"+slug+"/pages", token, bytes.NewReader(body))
	if status != http.StatusCreated {
		t.Fatalf("create page status = %d, body = %s", status, response)
	}
	var page model.Page
	if err := json.Unmarshal(response, &page); err != nil {
		t.Fatalf("decode create page response: %v", err)
	}
	return page
}

func addMemberForAuthorizationTest(t *testing.T, application *App, adminToken, slug string, userID int, role string) model.SpaceMember {
	t.Helper()
	body, err := json.Marshal(model.AddMemberRequest{UserID: userID, Role: role})
	if err != nil {
		t.Fatalf("marshal add member request: %v", err)
	}
	status, response := doAuthorizationTestRequest(t, application, http.MethodPost, "/api/spaces/"+slug+"/members", adminToken, bytes.NewReader(body))
	if status != http.StatusCreated {
		t.Fatalf("add member status = %d, body = %s", status, response)
	}
	var member model.SpaceMember
	if err := json.Unmarshal(response, &member); err != nil {
		t.Fatalf("decode add member response: %v", err)
	}
	return member
}

func doTestRequest(t *testing.T, application *App, method, path, token string, body any) int {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(data)
	}
	status, _ := doAuthorizationTestRequest(t, application, method, path, token, reader)
	return status
}

func doMultipartTestRequest(t *testing.T, application *App, path, token string, fields map[string]string) int {
	t.Helper()
	status, _ := doMultipartAuthorizationTestRequest(t, application, path, token, fields)
	return status
}

func doMultipartAuthorizationTestRequest(t *testing.T, application *App, path, token string, fields map[string]string) (int, []byte) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatalf("write multipart field: %v", err)
		}
	}
	file, err := writer.CreateFormFile("file", "test.txt")
	if err != nil {
		t.Fatalf("create multipart file: %v", err)
	}
	if _, err := file.Write([]byte("test attachment")); err != nil {
		t.Fatalf("write multipart file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, path, &body)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	application.Handler().ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.Bytes()
}

func doCookieTestRequest(t *testing.T, application *App, method, path string, cookie *http.Cookie) int {
	t.Helper()
	return doCookieRecorder(t, application, method, path, cookie).Code
}

func doCookieRecorder(t *testing.T, application *App, method, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, nil)
	request.AddCookie(cookie)
	recorder := httptest.NewRecorder()
	application.Handler().ServeHTTP(recorder, request)
	return recorder
}

func doAuthorizationTestRequest(t *testing.T, application *App, method, path, token string, body io.Reader) (int, []byte) {
	t.Helper()
	request := httptest.NewRequest(method, path, body)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	application.Handler().ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.Bytes()
}
