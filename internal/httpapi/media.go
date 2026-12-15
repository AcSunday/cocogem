package httpapi

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

func normalizeMediaType(mediaType string) string {
	base, _, _ := strings.Cut(mediaType, ";")
	return strings.ToLower(strings.TrimSpace(base))
}

func isPreviewableImageMedia(mediaType string) bool {
	switch normalizeMediaType(mediaType) {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/svg+xml":
		return true
	}
	return false
}

func isPreviewableVideoMedia(mediaType string) bool {
	switch normalizeMediaType(mediaType) {
	case "video/mp4", "video/webm", "video/quicktime", "video/ogg":
		return true
	}
	return false
}

func isPreviewableMedia(mediaType string) bool {
	return isPreviewableImageMedia(mediaType) || isPreviewableVideoMedia(mediaType)
}

func serveMediaContent(rw http.ResponseWriter, r *http.Request, name, mediaType, disposition string, content io.ReadSeeker) {
	if strings.TrimSpace(mediaType) == "" {
		mediaType = "application/octet-stream"
	}
	rw.Header().Set("Content-Type", mediaType)
	headerDisposition := disposition
	if name != "" {
		if formatted := mime.FormatMediaType(disposition, map[string]string{"filename": name}); formatted != "" {
			headerDisposition = formatted
		}
	}
	rw.Header().Set("Content-Disposition", headerDisposition)
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	rw.Header().Set("Cache-Control", "private, no-store")
	if disposition == "inline" && normalizeMediaType(mediaType) == "image/svg+xml" {
		rw.Header().Set("Content-Security-Policy", "sandbox")
	}
	http.ServeContent(rw, r, name, time.Time{}, content)
}

func serveMediaBytes(rw http.ResponseWriter, r *http.Request, name, mediaType, disposition string, data []byte) {
	serveMediaContent(rw, r, name, mediaType, disposition, bytes.NewReader(data))
}
