package httpapi

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestHTTPAPINoDirectStoreWriteTransactions enforces Section 3.2 Hard Ban #4:
// internal/httpapi is a thin HTTP/SSE transport layer and must never open
// direct SQLite write transactions (.Write / .WriteTx). All state mutations
// must flow through internal/app/* services.
func TestHTTPAPINoDirectStoreWriteTransactions(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := gotoken.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if sel.Sel.Name != "Write" && sel.Sel.Name != "WriteTx" {
				return true
			}
			// Only flag store receiver calls (e.g., s.store.Write or db.Write),
			// never http.ResponseWriter.Write / io.Writer.Write.
			recv, ok := sel.X.(*ast.SelectorExpr)
			if ok && recv.Sel.Name == "store" {
				pos := fset.Position(call.Pos())
				t.Errorf("%s:%d: httpapi must not call store.%s directly; route mutations through internal/app/*", file, pos.Line, sel.Sel.Name)
			}
			if id, ok := sel.X.(*ast.Ident); ok && (id.Name == "db" || id.Name == "store") {
				pos := fset.Position(call.Pos())
				t.Errorf("%s:%d: httpapi must not call %s.%s directly; route mutations through internal/app/*", file, pos.Line, id.Name, sel.Sel.Name)
			}
			return true
		})
	}
}
