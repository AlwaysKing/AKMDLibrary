package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckReadAndWriteStayInsideSpace(t *testing.T) {
	spaceDir := t.TempDir()
	outsideDir := t.TempDir()
	insideFile := filepath.Join(spaceDir, "note.md")
	if err := os.WriteFile(insideFile, []byte("inside"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	if result := Check(PermissionInput{
		ToolName:  "Read",
		ToolInput: map[string]any{"file_path": insideFile},
		SpaceDir:  spaceDir,
	}); !result.Allowed {
		t.Fatalf("inside Read should be allowed: %s", result.Reason)
	}
	if result := Check(PermissionInput{
		ToolName:  "Read",
		ToolInput: map[string]any{"file_path": outsideFile},
		SpaceDir:  spaceDir,
	}); result.Allowed {
		t.Fatal("outside Read should be denied")
	}

	if result := Check(PermissionInput{
		ToolName:     "Write",
		ToolInput:    map[string]any{"file_path": filepath.Join(spaceDir, "new.md")},
		UserCanWrite: true,
		SpaceDir:     spaceDir,
	}); !result.Allowed {
		t.Fatalf("inside Write should be allowed: %s", result.Reason)
	}
	if result := Check(PermissionInput{
		ToolName:     "Write",
		ToolInput:    map[string]any{"file_path": filepath.Join(spaceDir, "new.md")},
		UserCanWrite: false,
		SpaceDir:     spaceDir,
	}); result.Allowed {
		t.Fatal("viewer Write should be denied")
	}
}

func TestCheckRejectsSymlinkEscape(t *testing.T) {
	spaceDir := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(spaceDir, "escape")
	if err := os.Symlink(outsideDir, linkPath); err != nil {
		t.Fatal(err)
	}

	for _, tool := range []string{"Read", "Write"} {
		result := Check(PermissionInput{
			ToolName:     tool,
			ToolInput:    map[string]any{"file_path": filepath.Join(linkPath, "created.txt")},
			UserCanWrite: tool == "Write",
			SpaceDir:     spaceDir,
		})
		if result.Allowed {
			t.Errorf("symlink escape through %s should be denied", tool)
		}
	}
}

func TestCheckDocumentToolAllowlist(t *testing.T) {
	spaceDir := t.TempDir()
	for _, toolName := range []string{
		"Bash",
		"WebSearch",
		"WebFetch",
		"NotebookEdit",
		"Task",
		"mcp__filesystem__write_file",
		"UnknownFutureTool",
	} {
		result := Check(PermissionInput{
			ToolName:     toolName,
			UserCanWrite: true,
			SpaceDir:     spaceDir,
			ToolConfig:   ToolConfig{AllowBash: true, AllowWeb: true},
		})
		if result.Allowed {
			t.Errorf("%s should always be denied", toolName)
		}
	}
	for _, toolName := range []string{"TodoWrite"} {
		result := Check(PermissionInput{ToolName: toolName, UserCanWrite: true, SpaceDir: spaceDir})
		if !result.Allowed {
			t.Errorf("%s should be allowed: %s", toolName, result.Reason)
		}
	}
}

func TestCheckGlobAndGrepCannotEscape(t *testing.T) {
	spaceDir := t.TempDir()
	for _, input := range []map[string]any{
		{"pattern": "../*"},
		{"pattern": "/etc/*"},
	} {
		result := Check(PermissionInput{ToolName: "Glob", ToolInput: input, SpaceDir: spaceDir})
		if result.Allowed {
			t.Errorf("escaping Glob input should be denied: %v", input)
		}
	}
	if result := Check(PermissionInput{
		ToolName:  "Glob",
		ToolInput: map[string]any{"pattern": "**/*.md", "path": spaceDir},
		SpaceDir:  spaceDir,
	}); !result.Allowed {
		t.Fatalf("normal Glob should be allowed: %s", result.Reason)
	}
	if result := Check(PermissionInput{
		ToolName:  "Grep",
		ToolInput: map[string]any{"pattern": "secret", "glob": "../../*"},
		SpaceDir:  spaceDir,
	}); result.Allowed {
		t.Fatal("escaping Grep glob should be denied")
	}
}

func TestCheckAttachmentDirectoryIsReadOnlyException(t *testing.T) {
	spaceDir := t.TempDir()
	attachDir := t.TempDir()
	attachment := filepath.Join(attachDir, "image.png")
	if err := os.WriteFile(attachment, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}

	if result := Check(PermissionInput{
		ToolName:  "Read",
		ToolInput: map[string]any{"file_path": attachment},
		SpaceDir:  spaceDir,
		AttachDir: attachDir,
	}); !result.Allowed {
		t.Fatalf("absolute attachment read should be allowed: %s", result.Reason)
	}
	if result := Check(PermissionInput{
		ToolName:     "Write",
		ToolInput:    map[string]any{"file_path": attachment},
		UserCanWrite: true,
		SpaceDir:     spaceDir,
		AttachDir:    attachDir,
	}); result.Allowed {
		t.Fatal("attachment directory must be read-only")
	}
}

func TestCheckOnlyDocumentContentIsAccessible(t *testing.T) {
	spaceDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(spaceDir, ".git", "hooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spaceDir, ".git", "config"), []byte("credential"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spaceDir, ".cache.db"), []byte("cache"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(spaceDir, "_files"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spaceDir, "_files", "notes.txt"), []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		filepath.Join(spaceDir, ".git", "config"),
		filepath.Join(spaceDir, ".cache.db"),
	} {
		if result := Check(PermissionInput{
			ToolName:  "Read",
			ToolInput: map[string]any{"file_path": path},
			SpaceDir:  spaceDir,
		}); result.Allowed {
			t.Errorf("hidden metadata path should be denied: %s", path)
		}
	}
	if result := Check(PermissionInput{
		ToolName:     "Write",
		ToolInput:    map[string]any{"file_path": filepath.Join(spaceDir, ".git", "hooks", "post-checkout")},
		UserCanWrite: true,
		SpaceDir:     spaceDir,
	}); result.Allowed {
		t.Fatal("Claude must not be able to create git hooks")
	}
	if result := Check(PermissionInput{
		ToolName:     "Write",
		ToolInput:    map[string]any{"file_path": filepath.Join(spaceDir, "_files", "notes.txt")},
		UserCanWrite: true,
		SpaceDir:     spaceDir,
	}); !result.Allowed {
		t.Fatalf("document file write should be allowed: %s", result.Reason)
	}
	if result := Check(PermissionInput{
		ToolName:  "Glob",
		ToolInput: map[string]any{"pattern": ".git/**", "path": spaceDir},
		SpaceDir:  spaceDir,
	}); result.Allowed {
		t.Fatal("hidden metadata glob should be denied")
	}
}

func TestClaudeProcessEnvStripsServerSecrets(t *testing.T) {
	sessionDir := t.TempDir()
	env := claudeProcessEnv(sessionDir, map[string]string{
		"ANTHROPIC_AUTH_TOKEN": "model-token",
		"JWT_SECRET":           "must-not-leak",
		"LD_PRELOAD":           "/tmp/evil.so",
	})
	values := make(map[string]string, len(env))
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			values[key] = value
		}
	}
	if values["JWT_SECRET"] != "" {
		t.Fatal("JWT_SECRET must not be passed to Claude")
	}
	if values["LD_PRELOAD"] != "" {
		t.Fatal("unsafe environment overrides must not be passed to Claude")
	}
	if values["ANTHROPIC_AUTH_TOKEN"] != "model-token" {
		t.Fatal("allowed model token was not passed to Claude")
	}
	if values["HOME"] != sessionDir || values["TMPDIR"] != sessionDir {
		t.Fatalf("home/temp must stay in session directory: HOME=%q TMPDIR=%q", values["HOME"], values["TMPDIR"])
	}
}

func TestClaudeProcessArgsUseRestrictedDocumentTools(t *testing.T) {
	viewerArgs := strings.Join(claudeProcessArgs("session", "prompt", "/tmp/session-attachments", "/app/CLAUDE.md", false), " ")
	for _, required := range []string{
		"--restricted",
		"--safe-mode",
		"--strict-mcp-config",
		"--tools Read,Glob,Grep,TodoWrite",
		"--append-system-prompt-file /app/CLAUDE.md",
	} {
		if !strings.Contains(viewerArgs, required) {
			t.Errorf("viewer args missing %q: %s", required, viewerArgs)
		}
	}
	for _, forbidden := range []string{"Bash", "WebFetch", "WebSearch", "Task", ",Write,", ",Edit,", "MultiEdit"} {
		if strings.Contains(viewerArgs, forbidden) {
			t.Errorf("viewer args unexpectedly include %q: %s", forbidden, viewerArgs)
		}
	}

	editorArgs := strings.Join(claudeProcessArgs("session", "prompt", "/tmp/session-attachments", "/app/CLAUDE.md", true), " ")
	if !strings.Contains(editorArgs, "Read,Glob,Grep,TodoWrite,Write,Edit,MultiEdit") {
		t.Fatalf("editor args do not contain the document tool allowlist: %s", editorArgs)
	}
	for _, forbidden := range []string{"Bash", "WebFetch", "WebSearch", "Task"} {
		if strings.Contains(editorArgs, forbidden) {
			t.Errorf("editor args unexpectedly include %q: %s", forbidden, editorArgs)
		}
	}
	if !strings.Contains(editorArgs, "--add-dir /tmp/session-attachments") {
		t.Fatalf("session attachments directory was not passed to restricted Claude: %s", editorArgs)
	}
}
