package worktree

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	displayHelper = regexp.MustCompile(`^(format|display|render|wrap|shorten|label|truncate)[A-Z]`)
	namedTest     = regexp.MustCompile(`^Test[A-Z0-9_][a-zA-Z0-9_]*$`)
	primitiveType = regexp.MustCompile(`^(string|bool|int|int32|int64|uint|uint32|uint64|rune|byte)$`)
)

func simpleExpression(expr ast.Expr, params map[string]bool) bool {
	switch e := expr.(type) {
	case *ast.BasicLit:
		return e.Kind == token.STRING || e.Kind == token.INT || e.Kind == token.CHAR
	case *ast.Ident:
		return params[e.Name]
	case *ast.BinaryExpr:
		switch e.Op {
		case token.ADD, token.SUB, token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ, token.LAND, token.LOR:
			return simpleExpression(e.X, params) && simpleExpression(e.Y, params)
		}
	case *ast.ParenExpr:
		return simpleExpression(e.X, params)
	}
	return false
}

// Inspect the definition, not the name of the function being tested. No
// globals, pointer access, conversions, method calls or user-defined types.
func pureReturn(fn *ast.FuncDecl) (ast.Expr, bool) {
	if fn.Recv != nil || fn.Body == nil || len(fn.Body.List) != 1 || fn.Type.TypeParams != nil || fn.Type.Results == nil || len(fn.Type.Results.List) != 1 {
		return nil, false
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil, false
	}
	params := map[string]bool{}
	for _, p := range fn.Type.Params.List {
		id, ok := p.Type.(*ast.Ident)
		if !ok || !primitiveType.MatchString(id.Name) {
			return nil, false
		}
		for _, n := range p.Names {
			params[n.Name] = true
		}
	}
	output, ok := fn.Type.Results.List[0].Type.(*ast.Ident)
	return ret.Results[0], ok && primitiveType.MatchString(output.Name) && simpleExpression(ret.Results[0], params)
}

// Preserve all displayed values in their original order. A display-like
// function name is not evidence that a calculation or predicate is safe.
// Permit only changes in spacing and punctuation between unmodified words.
func displayShape(fn *ast.FuncDecl, expr ast.Expr) (string, bool) {
	if fn.Type.Results.List[0].Type.(*ast.Ident).Name != "string" {
		return "", false
	}
	for _, p := range fn.Type.Params.List {
		if p.Type.(*ast.Ident).Name != "string" {
			return "", false
		}
	}
	var shape strings.Builder
	var walk func(ast.Expr) bool
	walk = func(x ast.Expr) bool {
		switch e := x.(type) {
		case *ast.ParenExpr:
			return walk(e.X)
		case *ast.BinaryExpr:
			return e.Op == token.ADD && walk(e.X) && walk(e.Y)
		case *ast.Ident:
			shape.WriteString("\x00arg:" + e.Name)
			return true
		case *ast.BasicLit:
			value, err := strconv.Unquote(e.Value)
			if e.Kind != token.STRING || err != nil || strings.Contains(e.Value, "\\") || materialText.MatchString(value) ||
				activeText.MatchString(value) || protectedChange.MatchString(value) {
				return false
			}
			shape.WriteString("\x00text:")
			for _, ch := range value {
				switch {
				case unicode.IsLetter(ch):
					shape.WriteRune(ch)
				case !strings.ContainsRune(" .,!?;:()，。！？；：（）、…·", ch):
					return false
				}
			}
			return true
		}
		return false
	}
	ok := walk(expr)
	return shape.String(), ok
}

// A local defect fix can only replace one expression of a private, pure
// display helper in a UI package. The signature and every caller stay intact.
func safeDisplayFix(before, after string) bool {
	mask := func(src string) string {
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, "view.go", src, 0)
		if err != nil {
			return ""
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !displayHelper.MatchString(fn.Name.Name) || protectedChange.MatchString(fn.Name.Name) {
				continue
			}
			expr, ok := pureReturn(fn)
			if !ok {
				continue
			}
			a, b := fs.PositionFor(expr.Pos(), false).Offset, fs.PositionFor(expr.End(), false).Offset
			if len(src[a:b]) > 240 || strings.ContainsAny(src[a:b], "\n/") || protectedChange.MatchString(src[a:b]) {
				continue
			}
			if shape, ok := displayShape(fn, expr); ok {
				return src[:a] + shape + "\x00" + src[b:]
			}
		}
		return ""
	}
	a := mask(before)
	return a != "" && mask(after) == a
}

// Permit an appended comparison against an existing pure function only.
// Existing assertions, imports, harnesses and build tags are immutable.
func safeExtraTest(before, after, source string) string {
	extra, ok := strings.CutPrefix(after, before)
	if !ok || !strings.HasSuffix(before, "\n") || strings.Contains(extra, "//") || strings.Contains(extra, "/*") || strings.Count(extra, "\n") > 50 {
		return ""
	}
	original, err := parser.ParseFile(token.NewFileSet(), "before_test.go", before, 0)
	if err != nil {
		return ""
	}
	file, err := parser.ParseFile(token.NewFileSet(), "after_test.go", after, 0)
	if err != nil || len(file.Decls) != len(original.Decls)+1 {
		return ""
	}
	fn, ok := file.Decls[len(file.Decls)-1].(*ast.FuncDecl)
	if !ok || fn.Body == nil || fn.Recv != nil || fn.Name.Name == "TestMain" || !namedTest.MatchString(fn.Name.Name) || fn.Type.Results != nil || fn.Type.TypeParams != nil || len(fn.Type.Params.List) != 1 || len(fn.Body.List) == 0 {
		return ""
	}
	param := fn.Type.Params.List[0]
	star, ok := param.Type.(*ast.StarExpr)
	if !ok || len(param.Names) != 1 || param.Names[0].Name != "t" {
		return ""
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "T" {
		return ""
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != "testing" {
		return ""
	}
	impl, err := parser.ParseFile(token.NewFileSet(), "subject.go", source, 0)
	if err != nil || impl.Name.Name != file.Name.Name {
		return ""
	}
	allowed := map[string]bool{}
	for _, decl := range impl.Decls {
		if target, ok := decl.(*ast.FuncDecl); ok {
			if _, pure := pureReturn(target); pure {
				allowed[target.Name.Name] = true
			}
		}
	}
	for _, stmt := range fn.Body.List {
		if !simpleAssertion(stmt, allowed) {
			return ""
		}
	}
	return fn.Name.Name
}

func simpleAssertion(stmt ast.Stmt, allowed map[string]bool) bool {
	check, ok := stmt.(*ast.IfStmt)
	if !ok || check.Else != nil || len(check.Body.List) != 1 {
		return false
	}
	predicate, ok := check.Cond.(*ast.BinaryExpr)
	if !ok || predicate.Op != token.NEQ || !simpleExpression(predicate.Y, nil) {
		return false
	}
	actual := predicate.X
	vars := map[string]bool{}
	if check.Init != nil {
		assign, ok := check.Init.(*ast.AssignStmt)
		if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return false
		}
		n, ok := assign.Lhs[0].(*ast.Ident)
		lhs, isVar := actual.(*ast.Ident)
		if !ok || !isVar || n.Name != lhs.Name || n.Name == "t" {
			return false
		}
		vars[n.Name] = true
		actual = assign.Rhs[0]
	}
	call, ok := actual.(*ast.CallExpr)
	if !ok {
		return false
	}
	name, ok := call.Fun.(*ast.Ident)
	if !ok || !allowed[name.Name] {
		return false
	}
	for _, arg := range call.Args {
		if !simpleExpression(arg, nil) {
			return false
		}
	}
	exp, ok := check.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	fail, ok := exp.X.(*ast.CallExpr)
	if !ok || len(fail.Args) == 0 {
		return false
	}
	method, ok := fail.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "Error" && method.Sel.Name != "Fatal" && method.Sel.Name != "Errorf" && method.Sel.Name != "Fatalf" {
		return false
	}
	recv, ok := method.X.(*ast.Ident)
	if !ok || recv.Name != "t" {
		return false
	}
	for _, arg := range fail.Args {
		if !simpleExpression(arg, vars) {
			return false
		}
	}
	return true
}
