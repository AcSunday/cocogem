package bridge

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEmptyCWDIsFixedReadOnlyAndEmpty(t *testing.T) {
	t.Parallel()
	first, err := EmptyCWD()
	if err != nil {
		t.Fatalf("EmptyCWD() error = %v", err)
	}
	second, err := EmptyCWD()
	if err != nil {
		t.Fatalf("second EmptyCWD() error = %v", err)
	}
	if first != second {
		t.Fatalf("EmptyCWD path changed across calls: %q vs %q", first, second)
	}
	info, err := os.Lstat(first)
	if err != nil {
		t.Fatalf("lstat(%q) error = %v", first, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		t.Fatalf("EmptyCWD is not a regular dir: mode=%v", info.Mode())
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0500 {
		t.Fatalf("EmptyCWD perm = %o, want 0500", info.Mode().Perm())
	}
	entries, err := os.ReadDir(first)
	if err != nil {
		t.Fatalf("ReadDir(%q) error = %v", first, err)
	}
	if len(entries) != 0 {
		t.Fatalf("EmptyCWD contains %d entries, want 0", len(entries))
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		if writeErr := os.WriteFile(filepath.Join(first, "probe.txt"), []byte("x"), 0600); writeErr == nil {
			_ = os.Remove(filepath.Join(first, "probe.txt"))
			t.Fatal("EmptyCWD unexpectedly allowed writing a file")
		}
	}
}
