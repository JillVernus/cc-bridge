package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Queries issued against the raw *sql.DB returned by requestLogManager.GetDB() do not get
// placeholder conversion for free — see backend-go/AGENTS.md § DATABASE. Production runs on
// PostgreSQL, where a `?` placeholder is a syntax error, while the test suite runs on SQLite and
// therefore cannot catch it. This guard pins that surface: every query handed to a raw DB handle
// must come from a dialect-aware builder, so a new call site cannot silently ship SQLite SQL.
//
// Anything that goes through the database.DB interface is already safe — it converts placeholders
// in every method (internal/database/database.go) — and is deliberately not checked here.

// dbQueryMethods are the database/sql methods that take a query string as their first argument
// (after ctx, for the *Context variants).
var dbQueryMethods = map[string]int{
	"Exec":            0,
	"ExecContext":     1,
	"Query":           0,
	"QueryContext":    1,
	"QueryRow":        0,
	"QueryRowContext": 1,
	"Prepare":         0,
	"PrepareContext":  1,
}

// dialectMarkers are the ways this codebase makes a statement dialect-aware. A query expression
// mentioning one of these is accepted; anything else is reported.
var dialectMarkers = []string{"ConvertPlaceholders", "convertQuery", "Dialect("}

func TestRawDBQueriesAreDialectAware(t *testing.T) {
	fset := token.NewFileSet()
	var findings []string

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "node_modules", "testdata", "frontend":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			return err
		}

		text := func(node ast.Node) string {
			start := fset.Position(node.Pos()).Offset
			end := fset.Position(node.End()).Offset
			if start < 0 || end > len(src) || start > end {
				return ""
			}
			return string(src[start:end])
		}

		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			findings = append(findings, checkFunc(fn, text, fset, path)...)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk backend-go sources: %v", err)
	}

	if len(findings) > 0 {
		t.Errorf("raw *sql.DB queries that are not dialect-aware (%d):\n  %s\n\n"+
			"Production is PostgreSQL: a `?` placeholder is a syntax error there, and the SQLite "+
			"test suite will not catch it. Build the statement with database.ConvertPlaceholders "+
			"or database.NewDialectHelper, reading the dialect from requestLogManager.Dialect(), "+
			"or move the query into a storage layer that already does. See backend-go/AGENTS.md "+
			"§ DATABASE.",
			len(findings), strings.Join(findings, "\n  "))
	}
}

// checkFunc reports raw-DB query calls inside fn whose query argument shows no sign of dialect
// handling. It first collects locals assigned from GetDB(), so both the direct
// `GetDB().Query(...)` form and the `db := ...GetDB()` form are covered.
func checkFunc(fn *ast.FuncDecl, text func(ast.Node) string, fset *token.FileSet, path string) []string {
	rawDBVars := map[string]bool{}
	queryVars := map[string]ast.Expr{}

	ast.Inspect(fn.Body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return true
		}
		name, ok := assign.Lhs[0].(*ast.Ident)
		if !ok {
			return true
		}
		if strings.Contains(text(assign.Rhs[0]), "GetDB()") {
			rawDBVars[name.Name] = true
			return true
		}
		// Remember every other local so a query passed by name can be resolved to its source.
		queryVars[name.Name] = assign.Rhs[0]
		return true
	})

	var findings []string
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		argIndex, ok := dbQueryMethods[sel.Sel.Name]
		if !ok || len(call.Args) <= argIndex {
			return true
		}

		receiver := text(sel.X)
		onRawDB := strings.Contains(receiver, "GetDB()")
		if ident, ok := sel.X.(*ast.Ident); ok && rawDBVars[ident.Name] {
			onRawDB = true
		}
		if !onRawDB {
			return true
		}

		arg := call.Args[argIndex]
		if isDialectAware(text(arg)) {
			return true
		}
		// The query may have been built a few lines earlier and passed by name.
		if ident, ok := arg.(*ast.Ident); ok {
			if rhs, found := queryVars[ident.Name]; found && isDialectAware(text(rhs)) {
				return true
			}
		}

		pos := fset.Position(call.Pos())
		findings = append(findings, filepath.ToSlash(path)+":"+strconv.Itoa(pos.Line)+
			" — "+fn.Name.Name+" calls "+sel.Sel.Name+" with "+shortenQueryExpr(text(arg)))
		return true
	})
	return findings
}

func isDialectAware(expr string) bool {
	for _, marker := range dialectMarkers {
		if strings.Contains(expr, marker) {
			return true
		}
	}
	return false
}

func shortenQueryExpr(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 80 {
		return s[:77] + "..."
	}
	return s
}
