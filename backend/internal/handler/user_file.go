package handler

import (
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/webp"
)

type userFilePolicy int

const (
	userFilesDownloadOnly userFilePolicy = iota
	userFilesInlineImages
	userFilesInlineMedia
)

const userFileCSP = "sandbox; default-src 'none'"

func serveUserFile(w http.ResponseWriter, r *http.Request, filePath string, policy userFilePolicy) {
	file, err := os.Open(filePath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	contentType, inline := detectInlineUserFile(file, policy)
	disposition := "attachment"
	responseType := "application/octet-stream"
	if inline {
		disposition = "inline"
		responseType = contentType
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		http.Error(w, "Failed to read file", http.StatusInternalServerError)
		return
	}

	filename := sanitizeDownloadFilename(info.Name())
	header := w.Header()
	header.Set("Content-Type", responseType)
	header.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": filename}))
	header.Set("Content-Security-Policy", userFileCSP)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, filename, info.ModTime(), file)
}

func detectInlineUserFile(file *os.File, policy userFilePolicy) (string, bool) {
	if policy == userFilesDownloadOnly {
		return "", false
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", false
	}
	if _, format, err := image.DecodeConfig(file); err == nil {
		switch format {
		case "png":
			return "image/png", true
		case "jpeg":
			return "image/jpeg", true
		case "gif":
			return "image/gif", true
		case "webp":
			return "image/webp", true
		}
	}
	if policy != userFilesInlineMedia {
		return "", false
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", false
	}
	buffer := make([]byte, 512)
	n, _ := io.ReadFull(file, buffer)
	contentType := http.DetectContentType(buffer[:n])
	switch contentType {
	case "video/mp4", "video/webm", "video/ogg",
		"audio/mpeg", "audio/mp4", "audio/wav", "audio/webm", "audio/ogg", "application/ogg":
		return contentType, true
	default:
		return "", false
	}
}

func sanitizeDownloadFilename(filename string) string {
	filename = filepath.Base(strings.TrimSpace(filename))
	filename = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return -1
		}
		return r
	}, filename)
	if filename == "" || filename == "." {
		return "download"
	}
	return filename
}
