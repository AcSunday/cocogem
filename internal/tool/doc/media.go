package doc

import (
	"mime"
	"net/http"
	"path/filepath"
	"strings"
)

// FileMediaType infers an HTTP MIME type from extension, falling back to content sniffing.
func FileMediaType(name string, data []byte) string {
	if media := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); media != "" {
		return media
	}
	return http.DetectContentType(data)
}
