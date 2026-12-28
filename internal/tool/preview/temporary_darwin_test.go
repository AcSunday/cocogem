package preview

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// Run the test binary itself as a small, disposable loopback server.
func TestManagedPreviewUsesOnlyPrivateTemporarySpace(t *testing.T) {
	if len(os.Args) > 2 && os.Args[len(os.Args)-2] == "--source-probe" {
		if err := os.WriteFile(filepath.Join(os.TempDir(), "probe"), []byte("ok"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(os.Args[len(os.Args)-1], []byte("outside"), 0600); err == nil {
			t.Fatal("preview wrote into the original")
		}
		t.Fatal(http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), http.NotFoundHandler()))
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.MkdirTemp("/tmp", "cocogem-preview-source-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(source)
	target := filepath.Join(source, "original")
	_, cmd, cleanup, err := startPreviewCommand(t.Context(), t.TempDir(), PreviewInput{
		Argv: []string{program, "-test.run=^TestManagedPreviewUsesOnlyPrivateTemporarySpace$", "--", "--source-probe", target}, privateTemp: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	stopPreviewCommand(cmd)
	cleanup()
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("managed preview wrote into a sibling project")
	}
}
