package gateway

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var serialRE = regexp.MustCompile(`(?m)^Serial: \S`)

// The package has some 480 tests, and most of a test's time is waiting. One after another they
// outgrew the check's time budget, so each starts with t.Parallel(). A test that needs the process
// to itself says why in its comment, on a line that starts "Serial: ".
func TestEveryTestRunsInParallel(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	seen := 0
	for _, name := range files {
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") || fn.Name.Name == "TestMain" {
				continue
			}
			seen++
			parallel, serial := startsParallel(fn), serialRE.MatchString(fn.Doc.Text())
			switch at := fset.Position(fn.Pos()); {
			case !parallel && !serial:
				t.Errorf("%s: %s runs alone: start it with t.Parallel(), or give the reason in its comment on a line that starts \"Serial: \"", at, fn.Name.Name)
			case parallel && serial:
				t.Errorf("%s: %s calls t.Parallel(), and its comment says Serial", at, fn.Name.Name)
			}
		}
	}
	if seen < 400 {
		t.Errorf("found %d tests in %d files; this check has lost sight of the package", seen, len(files))
	}
}

// startsParallel reports whether a test's first statement is t.Parallel().
func startsParallel(fn *ast.FuncDecl) bool {
	if fn.Body == nil || len(fn.Body.List) == 0 {
		return false
	}
	stmt, ok := fn.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := stmt.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Parallel"
}
