package doc_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/tool/doc"
)

func TestFileMediaTypeMapsCommonImagesAndVideosDeterministically(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{name: "shot.png", want: "image/png"},
		{name: "SHOT.PNG", want: "image/png"},
		{name: "photo.jpg", want: "image/jpeg"},
		{name: "photo.JPEG", want: "image/jpeg"},
		{name: "anim.gif", want: "image/gif"},
		{name: "hero.webp", want: "image/webp"},
		{name: "diagram.svg", want: "image/svg+xml"},
		{name: "demo.mp4", want: "video/mp4"},
		{name: "CLIP.M4V", want: "video/mp4"},
		{name: "capture.webm", want: "video/webm"},
		{name: "screen.MOV", want: "video/quicktime"},
		{name: "clip.ogv", want: "video/ogg"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := doc.FileMediaType(tc.name, []byte{0x00, 0x01, 0x02, 0x03})
			if got != tc.want {
				t.Fatalf("FileMediaType(%q) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestFileMediaTypePreservesExtensionAndSniffingFallbacks(t *testing.T) {
	pngBytes, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.FileMediaType("unnamed", pngBytes); got != "image/png" {
		t.Fatalf("sniffed PNG = %q, want image/png", got)
	}
	if got := doc.FileMediaType("README", []byte("plain text note\n")); !strings.HasPrefix(got, "text/plain") {
		t.Fatalf("sniffed text = %q, want text/plain*", got)
	}
	if got := doc.FileMediaType("report.pdf", []byte("%PDF-1.4\n")); got != "application/pdf" {
		t.Fatalf("pdf media type = %q, want application/pdf", got)
	}
	if got := doc.FileMediaType("table.csv", []byte("a,b\n1,2\n")); !strings.HasPrefix(got, "text/csv") && !strings.HasPrefix(got, "text/plain") {
		t.Fatalf("csv media type = %q, want text/csv* or text/plain*", got)
	}
}
