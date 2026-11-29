// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package modbus

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestEveryErrorfWrapsASentinel is the standing guard for the error
// contract (CLAUDE.md, "Errors"): every error the module builds with
// fmt.Errorf wraps something with %w, so a caller can always match it
// with errors.Is or errors.As instead of reading its text. It parses the
// non-test sources of every package.
func TestEveryErrorfWrapsASentinel(t *testing.T) {
	var files []string
	for _, dir := range []string{".", "protocol", "modbustest"} {
		m, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range m {
			if !strings.HasSuffix(f, "_test.go") {
				files = append(files, f)
			}
		}
	}
	if len(files) < 4 {
		t.Fatalf("found only %d source files: %v", len(files), files)
	}
	fset := token.NewFileSet()
	calls := 0
	for _, name := range files {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Errorf" {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "fmt" {
				return true
			}
			calls++
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok {
				t.Errorf("%s: fmt.Errorf with a non-literal format", fset.Position(call.Pos()))
				return true
			}
			format, err := strconv.Unquote(lit.Value)
			if err != nil || !strings.Contains(format, "%w") {
				t.Errorf("%s: fmt.Errorf(%s) wraps no error; add a sentinel", fset.Position(call.Pos()), lit.Value)
			}
			return true
		})
	}
	if calls == 0 {
		t.Fatal("no fmt.Errorf found; the guard reads nothing")
	}
}
