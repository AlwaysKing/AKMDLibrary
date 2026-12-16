package service

import (
	"io"
	"strings"
)

// AssetService 统一处理普通页面与 database 行页面的附件。
type AssetService struct {
	pageService     *PageService
	databaseService *DatabaseService
}

func NewAssetService(pageService *PageService, databaseService *DatabaseService) *AssetService {
	return &AssetService{pageService: pageService, databaseService: databaseService}
}

func (s *AssetService) UploadAsset(spaceSlug, pageID, filename string, source io.Reader) (string, error) {
	if dbID, rowID, ok := splitDatabaseRowPageID(pageID); ok {
		return s.databaseService.UploadRowAsset(spaceSlug, dbID, rowID, filename, source)
	}
	return s.pageService.UploadAsset(spaceSlug, pageID, filename, source)
}

func (s *AssetService) GetAssetPath(spaceSlug, pageID, assetPath string) (string, error) {
	if dbID, rowID, ok := splitDatabaseRowPageID(pageID); ok {
		return s.databaseService.GetRowAssetPath(spaceSlug, dbID, rowID, assetPath)
	}
	return s.pageService.GetAssetPath(spaceSlug, pageID, assetPath)
}

// splitDatabaseRowPageID 解析前端为 database 行页面生成的 dbID:rowID 标识。
func splitDatabaseRowPageID(pageID string) (string, string, bool) {
	dbID, rowID, ok := strings.Cut(pageID, ":")
	if !ok || dbID == "" || rowID == "" || strings.Contains(rowID, ":") {
		return "", "", false
	}
	return dbID, rowID, true
}
