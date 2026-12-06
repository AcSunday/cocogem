//go:build !darwin

package sandbox

import (
	"path/filepath"
	"testing"
)

func TestUnsupportedNativeSandboxFailsClosed(t *testing.T) {
	sb, err := NewNative(filepath.Join(t.TempDir(), "private"))
	if err == nil || sb != nil {
		t.Fatalf("unsupported native sandbox = %v, %v; want nil and error", sb, err)
	}
	if err := Executable(); err == nil {
		t.Fatal("unsupported platform claimed sandbox executable is available")
	}
}
