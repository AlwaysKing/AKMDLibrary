package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alwaysking/akmdlibrary/internal/model"
)

func TestAssetServiceDatabaseRowUploadAndRead(t *testing.T) {
	docsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(docsDir, "test-space"), 0755); err != nil {
		t.Fatal(err)
	}
	databaseService := NewDatabaseService(docsDir)
	database, err := databaseService.Create("test-space", model.CreateDatabaseRequest{Name: "tasks"})
	if err != nil {
		t.Fatal(err)
	}
	row, err := databaseService.CreateRow("test-space", database.ID, "tester", map[string]string{"title": "任务"})
	if err != nil {
		t.Fatal(err)
	}

	assetService := NewAssetService(nil, databaseService)
	rowPageID := database.ID + ":" + row.UUID
	relativePath, err := assetService.UploadAsset("test-space", rowPageID, "report.txt", strings.NewReader("row asset"))
	if err != nil {
		t.Fatal(err)
	}
	assetPath, err := assetService.GetAssetPath("test-space", rowPageID, relativePath)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(assetPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "row asset" {
		t.Fatalf("asset content = %q, want %q", content, "row asset")
	}
	expectedRoot := filepath.Join(docsDir, "test-space", "_database", "tasks", "subpages", row.UUID, "_assets")
	if !isWithinDir(expectedRoot, assetPath) {
		t.Fatalf("asset path %q is outside %q", assetPath, expectedRoot)
	}
}

func TestAssetServiceRejectsDatabaseRowPathTraversal(t *testing.T) {
	docsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(docsDir, "test-space"), 0755); err != nil {
		t.Fatal(err)
	}
	databaseService := NewDatabaseService(docsDir)
	database, err := databaseService.Create("test-space", model.CreateDatabaseRequest{Name: "tasks"})
	if err != nil {
		t.Fatal(err)
	}
	row, err := databaseService.CreateRow("test-space", database.ID, "tester", nil)
	if err != nil {
		t.Fatal(err)
	}

	assetService := NewAssetService(nil, databaseService)
	if _, err := assetService.GetAssetPath("test-space", database.ID+":"+row.UUID, "../data.csv"); err == nil {
		t.Fatal("expected path traversal to be rejected")
	}
}

func TestSplitDatabaseRowPageID(t *testing.T) {
	dbID, rowID, ok := splitDatabaseRowPageID("database:row")
	if !ok || dbID != "database" || rowID != "row" {
		t.Fatalf("splitDatabaseRowPageID() = %q, %q, %v", dbID, rowID, ok)
	}
	for _, pageID := range []string{"", "plain-page", "database:", ":row", "database:row:extra"} {
		if _, _, ok := splitDatabaseRowPageID(pageID); ok {
			t.Fatalf("splitDatabaseRowPageID(%q) unexpectedly matched", pageID)
		}
	}
}
