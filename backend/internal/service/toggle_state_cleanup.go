package service

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/alwaysking/akmdlibrary/pkg/frontmatter"
)

// collectPageIDsFromMarkdownTree returns every page UUID stored in a markdown
// file and its sibling child directory. It is used only when content is
// permanently removed, after the soft-delete/restore lifecycle is over.
func collectPageIDsFromMarkdownTree(rootPath string) []string {
	seen := make(map[string]struct{})
	addFile := func(path string) {
		if strings.ToLower(filepath.Ext(path)) != ".md" {
			return
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return
		}
		fm, _, _ := frontmatter.Parse(raw)
		if fm.ID != "" {
			seen[fm.ID] = struct{}{}
		}
	}
	addDir := func(dir string) {
		_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if !entry.IsDir() {
				addFile(path)
			}
			return nil
		})
	}

	info, err := os.Stat(rootPath)
	if err == nil && info.IsDir() {
		addDir(rootPath)
	} else {
		addFile(rootPath)
		childDir := strings.TrimSuffix(rootPath, ".md")
		if childInfo, childErr := os.Stat(childDir); childErr == nil && childInfo.IsDir() {
			addDir(childDir)
		}
	}

	pageIDs := make([]string, 0, len(seen))
	for pageID := range seen {
		pageIDs = append(pageIDs, pageID)
	}
	sort.Strings(pageIDs)
	return pageIDs
}
