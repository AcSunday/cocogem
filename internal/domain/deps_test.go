package domain_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestDomainHasZeroForbiddenImports enforces the L5 pure-domain boundary:
// no os, os/exec, net/http, database/sql, image/*, or non-domain internal packages.
func TestDomainHasZeroForbiddenImports(t *testing.T) {
	forbiddenExact := map[string]bool{
		"os":           true,
		"os/exec":      true,
		"net/http":     true,
		"database/sql": true,
		"image":        true,
	}
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, imp := range file.Imports {
			pkg, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote %s in %s: %v", imp.Path.Value, path, err)
			}
			if forbiddenExact[pkg] || strings.HasPrefix(pkg, "image/") {
				t.Errorf("%s imports forbidden stdlib package %q", path, pkg)
			}
			if strings.HasPrefix(pkg, "github.com/AcSunday/cocogem/") &&
				!strings.HasPrefix(pkg, "github.com/AcSunday/cocogem/internal/domain/") {
				t.Errorf("%s imports forbidden internal package %q", path, pkg)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
