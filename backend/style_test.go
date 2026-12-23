package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	maxNesting   = 2
	maxBodyLines = 40
)

func TestEveryFunctionStaysWithinTheNestingAndLengthLimits(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() && path == "vendor" {
			return filepath.SkipDir // the Nix build puts the dependencies here
		}
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, problem := range functionLimitViolations(path, src) {
			t.Error(problem)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNestingCountsControlFlowLevels(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{"a loop holding a condition is two levels", "for { if a { } }", 2},
		{"an else-if chain is one level", "if a { } else if b { } else { }", 1},
		{"a case body sits inside its switch", "switch { case a: if b { } }", 2},
		{"a function literal starts its own count", "for { f := func() { if a { if b { } } }; _ = f }", 1},
		{"a condition in a condition in a loop is three levels", "for { if a { if b { } } }", 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := "package p\nfunc f() {\n" + c.body + "\n}\n"
			file, err := parser.ParseFile(token.NewFileSet(), "p.go", src, 0)
			if err != nil {
				t.Fatal(err)
			}
			if got := nestingBelow(file.Decls[0].(*ast.FuncDecl).Body, 0); got != c.want {
				t.Errorf("nesting of %q = %d, want %d", c.body, got, c.want)
			}
		})
	}
}

func TestBodyLinesCountEveryLineOfAMultiLineStringButNoCommentOrBlankLine(t *testing.T) {
	src := "package p\n\nfunc f() {\n\t// a comment\n\n\tq := `SELECT 1\n\tFROM t\n\tWHERE x`\n\t_ = q\n}\n"
	if got := codeLines("p.go", []byte(src)).between(3, 10); got != 4 {
		t.Errorf("code lines between the braces = %d, want 4 (three string lines and one statement)", got)
	}
}

func TestFunctionsBeyondTheLimitsAreReportedAndFunctionsAtTheLimitsAreNot(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		reported bool
	}{
		{"body at the line limit", strings.Repeat("_ = 0\n", maxBodyLines), false},
		{"body one line over the limit", strings.Repeat("_ = 0\n", maxBodyLines+1), true},
		{"nesting at the limit", "for { if a { } }", false},
		{"nesting one level over the limit", "for { if a { if b { } } }", true},
	}
	for _, c := range cases {
		src := "package p\nfunc f() {\n" + c.body + "\n}\n"
		problems := functionLimitViolations("p.go", []byte(src))
		if reported := len(problems) > 0; reported != c.reported {
			t.Errorf("%s: reported = %v, want %v (%q)", c.name, reported, c.reported, problems)
		}
	}
}

// functionLimitViolations lists every function or function literal in src that is nested or long beyond the limits.
func functionLimitViolations(path string, src []byte) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		return []string{err.Error()}
	}
	lines := codeLines(path, src)
	var problems []string
	ast.Inspect(file, func(node ast.Node) bool {
		body := functionBody(node)
		if body == nil {
			return true
		}
		where := fset.Position(node.Pos())
		if depth := nestingBelow(body, 0); depth > maxNesting {
			problems = append(problems, fmt.Sprintf("FUNCTION_TOO_DEEP: %s: nesting depth %d exceeds %d; "+
				"flatten it with guard clauses or extract a named step", where, depth, maxNesting))
		}
		count := lines.between(fset.Position(body.Lbrace).Line, fset.Position(body.Rbrace).Line)
		if count > maxBodyLines {
			problems = append(problems, fmt.Sprintf("FUNCTION_TOO_LONG: %s: %d code lines exceed %d; "+
				"split it into named steps", where, count, maxBodyLines))
		}
		return true
	})
	return problems
}

func functionBody(node ast.Node) *ast.BlockStmt {
	switch fn := node.(type) {
	case *ast.FuncDecl:
		return fn.Body
	case *ast.FuncLit:
		return fn.Body
	}
	return nil
}

// nestingBelow returns the deepest control-flow level inside node; a function literal starts its own count.
func nestingBelow(node ast.Node, depth int) int {
	deepest := depth
	ast.Inspect(node, func(child ast.Node) bool {
		if child == node {
			return true
		}
		if inner, isControl := controlFlowDepth(child, depth); isControl {
			deepest = max(deepest, inner)
			return false
		}
		_, isFuncLit := child.(*ast.FuncLit)
		return !isFuncLit
	})
	return deepest
}

func controlFlowDepth(node ast.Node, depth int) (int, bool) {
	switch stmt := node.(type) {
	case *ast.IfStmt:
		return ifChainDepth(stmt, depth+1), true
	case *ast.ForStmt:
		return nestingBelow(stmt.Body, depth+1), true
	case *ast.RangeStmt:
		return nestingBelow(stmt.Body, depth+1), true
	case *ast.SwitchStmt:
		return nestingBelow(stmt.Body, depth+1), true
	case *ast.TypeSwitchStmt:
		return nestingBelow(stmt.Body, depth+1), true
	case *ast.SelectStmt:
		return nestingBelow(stmt.Body, depth+1), true
	}
	return 0, false
}

// ifChainDepth counts an else-if chain as one level, like a switch.
func ifChainDepth(stmt *ast.IfStmt, depth int) int {
	deepest := nestingBelow(stmt.Body, depth)
	switch alternative := stmt.Else.(type) {
	case *ast.IfStmt:
		deepest = max(deepest, ifChainDepth(alternative, depth))
	case *ast.BlockStmt:
		deepest = max(deepest, nestingBelow(alternative, depth))
	}
	return deepest
}

// codeLineSet holds the numbers of the lines that carry a token.
type codeLineSet map[int]bool

func codeLines(path string, src []byte) codeLineSet {
	file := token.NewFileSet().AddFile(path, -1, len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, 0)
	lines := codeLineSet{}
	for {
		pos, tok, literal := s.Scan()
		if tok == token.EOF {
			return lines
		}
		first, last := file.Line(pos), file.Line(pos)
		if tok == token.STRING {
			last += strings.Count(literal, "\n")
		}
		for line := first; line <= last; line++ {
			lines[line] = true
		}
	}
}

func (lines codeLineSet) between(opening, closing int) int {
	count := 0
	for line := opening + 1; line < closing; line++ {
		if lines[line] {
			count++
		}
	}
	return count
}
