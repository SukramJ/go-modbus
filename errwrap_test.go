// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package modbus

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestEveryErrorfWrapsASentinel is the standing guard for the error
// contract (CLAUDE.md, "Errors"): every error the module builds with
// fmt.Errorf wraps something with %w, so a caller can always match it
// with errors.Is or errors.As instead of reading its text, and every
// errors.New is a package-level sentinel. It parses the non-test sources
// of every package in the module (testdata and dot-directories skipped),
// so a new package is guarded without editing a list.
func TestEveryErrorfWrapsASentinel(t *testing.T) {
	files := moduleSources(t)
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
		sentinels := map[*ast.CallExpr]bool{}
		for _, decl := range f.Decls {
			if gd, ok := decl.(*ast.GenDecl); ok && gd.Tok == token.VAR {
				ast.Inspect(gd, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && isCall(call, "errors", "New") {
						sentinels[call] = true
					}
					return true
				})
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if isCall(call, "errors", "New") && !sentinels[call] {
				t.Errorf("%s: errors.New outside a package-level var; declare a sentinel", fset.Position(call.Pos()))
				return true
			}
			if !isCall(call, "fmt", "Errorf") {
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

// moduleSources lists every non-test .go file of the module.
func moduleSources(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// isCall reports whether call is pkg.name(...).
func isCall(call *ast.CallExpr, pkg, name string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}
