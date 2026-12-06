package fs

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestArbitraryFileSnapshot(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "result.unlisted"), []byte{0, 1, 2, 3, 255}, 0600); err != nil {
		t.Fatal(err)
	}
	source, file, err := TaskFile(t.Context(), root, "result.unlisted")
	if err != nil || file.Size != 5 || source.OriginalDigest == "" {
		t.Fatalf("file snapshot=%+v, %v", file, err)
	}
	if err := os.WriteFile(filepath.Join(root, "result.unlisted"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if source.OriginalContent != "AAECA/8=" {
		t.Fatal("captured bytes changed with the output file")
	}
	if _, _, err := TaskFile(t.Context(), root, "../outside"); err == nil {
		t.Fatal("published a path outside the task")
	}
	if err := os.Symlink(filepath.Join(root, "result.unlisted"), filepath.Join(root, "link")); err == nil {
		if _, _, err := TaskFile(t.Context(), root, "link"); err == nil {
			t.Fatal("published a symlink")
		}
	}
}

func TestImageContentCarriesPixels(t *testing.T) {
	pixels := image.NewRGBA(image.Rect(0, 0, 13, 7))
	pixels.Set(5, 3, color.RGBA{255, 0, 0, 255})
	var data bytes.Buffer
	if err := png.Encode(&data, pixels); err != nil {
		t.Fatal(err)
	}
	encoded, err := ImageContent(data.Bytes(), "image-source")
	if err != nil {
		t.Fatal(err)
	}
	var result ImageObservation
	if err := json.Unmarshal([]byte(encoded), &result); err != nil {
		t.Fatal(err)
	}
	if result.Width != 13 || result.Height != 7 || result.SourceID != "image-source" || result.Data == "" {
		t.Fatalf("image result=%+v", result)
	}
	if _, err := ImageContent([]byte("not pixels"), "bad"); err == nil {
		t.Fatal("accepted corrupt image")
	}
}
