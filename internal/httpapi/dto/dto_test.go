package dto_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestDTOAndContractBoundaries enforces Rule 3.2 #4:
// - internal/httpapi/dto depends only on stdlib and internal/domain/*
// - cmd/contract imports exclusively stdlib and internal/httpapi/dto.
func TestDTOAndContractBoundaries(t *testing.T) {
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, imp := range file.Imports {
			pkg, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasPrefix(pkg, "github.com/AcSunday/cocogem/") &&
				!strings.HasPrefix(pkg, "github.com/AcSunday/cocogem/internal/domain/") {
				t.Errorf("dto file %s imports non-domain internal package %q", path, pkg)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	contractPath := filepath.Join("..", "..", "..", "cmd", "contract", "main.go")
	contractFile, err := parser.ParseFile(fset, contractPath, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse %s: %v", contractPath, err)
	}
	for _, imp := range contractFile.Imports {
		pkg, _ := strconv.Unquote(imp.Path.Value)
		if strings.HasPrefix(pkg, "github.com/AcSunday/cocogem/") &&
			pkg != "github.com/AcSunday/cocogem/internal/httpapi/dto" {
			t.Errorf("cmd/contract imports forbidden internal package %q (must reflect only internal/httpapi/dto)", pkg)
		}
	}
}
