package claude

import (
	"os"
	"path/filepath"
	"strings"
)

// PermissionInput 是权限判断的输入。
type PermissionInput struct {
	ToolName     string         // Read / Write / Bash / ...
	ToolInput    map[string]any // 工具参数原始 map
	UserCanWrite bool           // 用户对该 space 是否有写权限
	SpaceDir     string         // space 绝对路径（resolve 后）
	AttachDir    string         // 当前 session 附件目录（/tmp/.../session/<id>）—— Read 工具额外允许
	ToolConfig   ToolConfig     // 全局工具开关
}

// PermissionResult 是权限判断的输出。
type PermissionResult struct {
	Allowed bool
	Reason  string
	Path    string // 用于前端展示，可能为空
}

// Check 实施权限判断。
func Check(in PermissionInput) PermissionResult {
	switch in.ToolName {
	case "Read", "Glob", "Grep":
		rawPath, valid := extractReadPath(in.ToolName, in.ToolInput)
		if !valid {
			return PermissionResult{Allowed: false, Reason: "路径参数试图访问当前空间之外"}
		}
		// Read 工具额外允许访问当前 session 的附件目录（图片/文件附件存放在这里）
		if filepath.IsAbs(rawPath) && in.AttachDir != "" && isPathInsideResolved(rawPath, in.AttachDir) {
			return PermissionResult{Allowed: true, Path: rawPath}
		}
		if !isAllowedDocumentPath(rawPath, in.SpaceDir, in.ToolName != "Read") {
			return PermissionResult{Allowed: false, Reason: "路径不是允许访问的文档内容: " + rawPath, Path: rawPath}
		}
		return PermissionResult{Allowed: true, Path: rawPath}

	case "Write", "Edit", "MultiEdit":
		if !in.UserCanWrite {
			return PermissionResult{Allowed: false, Reason: "当前用户在该空间没有写权限"}
		}
		rawPath, _ := in.ToolInput["file_path"].(string)
		if rawPath == "" {
			return PermissionResult{Allowed: false, Reason: "缺少 file_path 参数"}
		}
		if !isAllowedDocumentPath(rawPath, in.SpaceDir, false) {
			return PermissionResult{Allowed: false, Reason: "路径不是允许写入的文档内容: " + rawPath, Path: rawPath}
		}
		return PermissionResult{Allowed: true, Path: rawPath}

	case "TodoWrite":
		return PermissionResult{Allowed: true}

	default:
		return PermissionResult{Allowed: false, Reason: "Claude 仅允许访问当前空间内的文档工具"}
	}
}

// extractReadPath 从 Read/Glob/Grep 的 input 里抽出要校验的路径字段。
func extractReadPath(toolName string, input map[string]any) (string, bool) {
	if input == nil {
		return "", false
	}
	// Read: file_path
	if toolName == "Read" {
		rawPath, _ := input["file_path"].(string)
		return rawPath, rawPath != ""
	}

	// Grep may include a separate file filter. It is resolved relative to the
	// search path, so reject traversal before that path is handed to the tool.
	if toolName == "Grep" {
		if glob, _ := input["glob"].(string); pathPatternEscapes(glob) {
			return "", false
		}
	}
	if pattern, _ := input["pattern"].(string); toolName == "Glob" && pathPatternEscapes(pattern) {
		return "", false
	}

	for _, key := range []string{"path", "cwd"} {
		if rawPath, _ := input[key].(string); rawPath != "" {
			return rawPath, true
		}
	}
	return ".", true
}

// isPathInsideResolved 解析所有已存在的路径组件和符号链接，再判断目标是否
// 仍在 base 内。目标尚不存在时解析最近的父目录，阻止经由符号链接创建越界文件。
func isPathInsideResolved(rawPath, base string) bool {
	_, _, ok := resolvePathInsideBase(rawPath, base)
	return ok
}

func resolvePathInsideBase(rawPath, base string) (string, string, bool) {
	if rawPath == "" || base == "" || strings.IndexByte(rawPath, 0) >= 0 {
		return "", "", false
	}
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", "", false
	}

	target := rawPath
	if !filepath.IsAbs(target) {
		target = filepath.Join(realBase, target)
	}
	target = filepath.Clean(target)

	existing := target
	tail := make([]string, 0)
	for {
		_, err := os.Lstat(existing)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) {
			return "", "", false
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", "", false
		}
		tail = append([]string{filepath.Base(existing)}, tail...)
		existing = parent
	}

	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", "", false
	}
	candidate := resolved
	for _, part := range tail {
		candidate = filepath.Join(candidate, part)
	}
	if !pathWithinResolved(candidate, realBase) {
		return "", "", false
	}
	return filepath.Clean(candidate), filepath.Clean(realBase), true
}

func isAllowedDocumentPath(rawPath, base string, allowRoot bool) bool {
	resolved, realBase, ok := resolvePathInsideBase(rawPath, base)
	if !ok {
		return false
	}
	relative, err := filepath.Rel(realBase, resolved)
	if err != nil {
		return false
	}
	if relative == "." {
		return allowRoot
	}

	normalized := filepath.ToSlash(relative)
	for _, part := range strings.Split(normalized, "/") {
		if part == "" || strings.HasPrefix(part, ".") {
			return false
		}
	}
	if strings.HasPrefix(normalized, "_files/") || strings.HasPrefix(normalized, "_database/") {
		return true
	}
	if strings.HasPrefix(normalized, "_assets/") && allowRoot {
		return true
	}
	return strings.EqualFold(filepath.Ext(relative), ".md")
}

func pathWithinResolved(path, base string) bool {
	path = filepath.Clean(path)
	base = filepath.Clean(base)
	if path == base {
		return true
	}
	return strings.HasPrefix(path, base+string(filepath.Separator))
}

func pathPatternEscapes(pattern string) bool {
	if pattern == "" {
		return false
	}
	normalized := strings.ReplaceAll(pattern, "\\", "/")
	if filepath.IsAbs(pattern) ||
		strings.HasPrefix(normalized, "/") ||
		strings.Contains(normalized, "..") {
		return true
	}
	for _, part := range strings.Split(normalized, "/") {
		if strings.HasPrefix(part, ".") && part != "." {
			return true
		}
	}
	return false
}
