package doc

import (
	"mime"
	"net/http"
	"path/filepath"
	"strings"
)

// FileMediaType infers an HTTP MIME type from extension, falling back to content sniffing.
func FileMediaType(name string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".ogv":
		return "video/ogg"
	}
	if media := mime.TypeByExtension(ext); media != "" {
		return media
	}
	return http.DetectContentType(data)
}
