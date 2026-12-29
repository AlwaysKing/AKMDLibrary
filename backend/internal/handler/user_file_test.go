package handler

import (
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeUserFileForcesActiveContentToDownload(t *testing.T) {
	dir := t.TempDir()
	for _, filename := range []string{"payload.html", "payload.svg", "payload.js", "fake.png"} {
		path := filepath.Join(dir, filename)
		content := "<html><script>alert(1)</script></html>"
		if filename == "payload.svg" {
			content = `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, filename := range []string{"payload.html", "payload.svg", "payload.js", "fake.png"} {
		path := filepath.Join(dir, filename)
		recorder := httptest.NewRecorder()
		serveUserFile(recorder, httptest.NewRequest(http.MethodGet, "/", nil), path, userFilesInlineMedia)
		if recorder.Header().Get("Content-Type") != "application/octet-stream" {
			t.Errorf("%s Content-Type = %q", filename, recorder.Header().Get("Content-Type"))
		}
		if disposition := recorder.Header().Get("Content-Disposition"); !strings.HasPrefix(disposition, "attachment;") {
			t.Errorf("%s Content-Disposition = %q", filename, disposition)
		}
		if !strings.Contains(recorder.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("%s is missing sandbox CSP", filename)
		}
	}
}

func TestServeUserFileAllowsVerifiedRasterImageInline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.White)
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	serveUserFile(recorder, httptest.NewRequest(http.MethodGet, "/", nil), path, userFilesInlineImages)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if recorder.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("Content-Type = %q", recorder.Header().Get("Content-Type"))
	}
	if disposition := recorder.Header().Get("Content-Disposition"); !strings.HasPrefix(disposition, "inline;") {
		t.Fatalf("Content-Disposition = %q", disposition)
	}
}

func TestServeUserFileAllowsDetectedMediaOnlyWithMediaPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "video.mp4")
	data := make([]byte, 32)
	binary.BigEndian.PutUint32(data[:4], uint32(len(data)))
	copy(data[4:8], "ftyp")
	copy(data[8:12], "mp42")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	imagePolicy := httptest.NewRecorder()
	serveUserFile(imagePolicy, httptest.NewRequest(http.MethodGet, "/", nil), path, userFilesInlineImages)
	if imagePolicy.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("image-only policy returned %q for video", imagePolicy.Header().Get("Content-Type"))
	}

	mediaPolicy := httptest.NewRecorder()
	serveUserFile(mediaPolicy, httptest.NewRequest(http.MethodGet, "/", nil), path, userFilesInlineMedia)
	if mediaPolicy.Header().Get("Content-Type") != "video/mp4" {
		t.Fatalf("media policy returned %q for video", mediaPolicy.Header().Get("Content-Type"))
	}
}
