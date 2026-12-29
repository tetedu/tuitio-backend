package store

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoInterpolatedSQL reads the source of every non-test package and fails if
// SQL text passed to pgx is built from anything but string constants and
// placeholder numbers. The fuzz targets show today's queries are safe; this
// stops a new one from being assembled out of a value.
func TestNoInterpolatedSQL(t *testing.T) {
	fset := token.NewFileSet()
	packages := map[string][]*ast.File{}
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			packages[filepath.Dir(path)] = append(packages[filepath.Dir(path)], file)
			return err
		})
		if err != nil {
			t.Fatalf("parse %s: %v", root, err)
		}
	}
	calls := 0
	for _, files := range packages {
		n, problems := checkSQL(fset, files)
		calls += n
		for _, p := range problems {
			t.Error(p)
		}
	}
	// Guards against the check silently matching nothing after a refactor.
	if calls < 20 {
		t.Errorf("found only %d SQL calls; has the store stopped using Exec/Query/QueryRow?", calls)
	}
}

// TestCheckSQLFlagsInterpolation keeps the checker itself honest.
func TestCheckSQLFlagsInterpolation(t *testing.T) {
	const src = `package p
const table = "SELECT 1"
var mutable = "SELECT 1"
func f(v string) {
	args := []any{}
	q := "SELECT 1"
	%s
	pool.Query(ctx, %s, args...)
}`
	for _, c := range []struct {
		stmt, arg string
		safe      bool
	}{
		{"", "`SELECT 1`", true},
		{"", "table", true},
		{"", "table + ` LIMIT 1`", true},
		{"q += ` LIMIT $` + strconv.Itoa(len(args)+1)", "q", true},
		{"", "v", false},
		{"", "mutable", false},
		{"", "`SELECT ` + v", false},
		{"", "fmt.Sprintf(`SELECT %s`, v)", false},
		{"", "strconv.Itoa(n)", false},
		{"q += v", "q", false},
		{"q = strings.Join(vs, v)", "q", false},
		{"q, err := build(v)", "q", false},
		{"table := v", "table", false},
		{"var w = v", "w", false},
		{"p := &q", "q", false},
		{"for _, q = range vs {}", "q", false},
		// The batch-insert shape: a builder written only with constants and
		// placeholder lists, with every value in args.
		{"var b strings.Builder; b.WriteString(`INSERT `); b.WriteString(table)", "b.String()", true},
		{"var b strings.Builder; b.WriteString(`INSERT `); b.WriteString(v)", "b.String()", false},
		{"var b strings.Builder; b.WriteString(fmt.Sprintf(`%s`, v))", "b.String()", false},
	} {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "src.go", strings.Replace(strings.Replace(src, "%s", c.stmt, 1), "ctx, %s", "ctx, "+c.arg, 1), 0)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		calls, problems := checkSQL(fset, []*ast.File{file})
		if calls != 1 || (len(problems) == 0) != c.safe {
			t.Errorf("%+v: %d calls, problems %v", c, calls, problems)
		}
	}
}

// checkSQL finds the pgx query calls in one package and describes each whose SQL
// is not provably constant. It is conservative: SQL reaching a call in a shape
// it does not recognize, a function parameter included, is a problem.
func checkSQL(fset *token.FileSet, files []*ast.File) (calls int, problems []string) {
	consts := map[string]bool{}
	for _, file := range files {
		for _, decl := range file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.CONST {
				for _, spec := range gen.Specs {
					for _, name := range spec.(*ast.ValueSpec).Names {
						consts[name.Name] = true
					}
				}
			}
		}
	}
	for _, file := range files {
		for _, decl := range file.Decls {
			if passesSQLThrough(decl) {
				continue
			}
			assigned, tainted := localValues(decl)
			builders := builderWrites(decl)
			ast.Inspect(decl, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				// pgx takes the SQL second, after the context, in all of these.
				// url.URL.Query takes no arguments and so does not match.
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || len(call.Args) < 2 {
					return true
				}
				sql := call.Args[1]
				switch sel.Sel.Name {
				case "Exec", "Query", "QueryRow":
				// The read-replica helpers forward their SQL argument to
				// pgx unchanged. Checking them here is what keeps the
				// seventeen queries that go through them covered: their
				// bodies are skipped, so without this the SQL they carry
				// would be checked nowhere at all.
				case "queryRead", "queryRowRead":
				case "Prepare": // (ctx, name, sql)
					sql = call.Args[len(call.Args)-1]
				default:
					return true
				}
				calls++
				if !constantSQL(sql, consts, assigned, builders, tainted, map[string]bool{}) &&
					!isEmbeddedMigrationSQL(decl, sel, sql) {
					problems = append(problems, fmt.Sprintf("%s: SQL passed to %s is not built only from constants", fset.Position(call.Pos()), sel.Sel.Name))
				}
				return true
			})
		}
	}
	return calls, problems
}

func isEmbeddedMigrationSQL(decl ast.Decl, method *ast.SelectorExpr, sql ast.Expr) bool {
	fn, ok := decl.(*ast.FuncDecl)
	if !ok || fn.Name.Name != "runMigrations" || method.Sel.Name != "Exec" {
		return false
	}
	field, ok := sql.(*ast.SelectorExpr)
	if !ok || field.Sel.Name != "contents" {
		return false
	}
	receiver, ok := field.X.(*ast.Ident)
	return ok && receiver.Name == "m"
}

// localValues collects every expression assigned to each identifier inside decl.
// An identifier set in a way that cannot be traced is reported as tainted.
func localValues(decl ast.Decl) (assigned map[string][]ast.Expr, tainted map[string]bool) {
	assigned, tainted = map[string][]ast.Expr{}, map[string]bool{}
	taint := func(e ast.Expr) {
		if id, ok := e.(*ast.Ident); ok {
			tainted[id.Name] = true
		}
	}
	fn, ok := decl.(*ast.FuncDecl)
	if !ok {
		return assigned, tainted
	}
	ast.Inspect(fn, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Field: // parameters, results and the receiver
			for _, name := range n.Names {
				taint(name)
			}
		case *ast.AssignStmt:
			for i, lhs := range n.Lhs {
				id, ok := lhs.(*ast.Ident)
				if !ok {
					continue
				}
				if len(n.Lhs) != len(n.Rhs) {
					taint(id)
					continue
				}
				assigned[id.Name] = append(assigned[id.Name], n.Rhs[i])
			}
		case *ast.ValueSpec:
			for i, name := range n.Names {
				if i < len(n.Values) {
					assigned[name.Name] = append(assigned[name.Name], n.Values[i])
				}
			}
		case *ast.RangeStmt:
			taint(n.Key)
			taint(n.Value)
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				taint(n.X)
			}
		}
		return true
	})
	return assigned, tainted
}

func constantSQL(e ast.Expr, consts map[string]bool, assigned map[string][]ast.Expr, builders map[string][]ast.Expr, tainted, visiting map[string]bool) bool {
	switch e := e.(type) {
	case *ast.BasicLit:
		return e.Kind == token.STRING
	case *ast.ParenExpr:
		return constantSQL(e.X, consts, assigned, builders, tainted, visiting)
	case *ast.BinaryExpr:
		return e.Op == token.ADD &&
			constantSQL(e.X, consts, assigned, builders, tainted, visiting) &&
			constantSQL(e.Y, consts, assigned, builders, tainted, visiting)
	case *ast.Ident:
		if tainted[e.Name] {
			return false
		}
		values, local := assigned[e.Name]
		if !local {
			return consts[e.Name]
		}
		if visiting[e.Name] {
			return true // q = q + ...: the other operands decide
		}
		visiting[e.Name] = true
		defer delete(visiting, e.Name)
		for _, v := range values {
			if !constantSQL(v, consts, assigned, builders, tainted, visiting) {
				return false
			}
		}
		return true
	case *ast.CallExpr:
		if isPlaceholderNumber(e) || isPlaceholderList(e) {
			return true
		}
		// A batch insert assembles its VALUES list in a strings.Builder. The
		// builder is constant SQL when every fragment written into it is, so
		// resolve `query.String()` to those writes. The values themselves are
		// never written: they go in the args slice behind $n placeholders.
		if name, ok := builderName(e); ok {
			writes, declared := builders[name]
			if !declared || tainted[name] {
				return false
			}
			if visiting[name] {
				return true
			}
			visiting[name] = true
			defer delete(visiting, name)
			for _, w := range writes {
				if !constantSQL(w, consts, assigned, builders, tainted, visiting) {
					return false
				}
			}
			return true
		}
		return false
	}
	return false
}

// builderName matches `x.String()` and reports x.
func builderName(call *ast.CallExpr) (string, bool) {
	fn, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || fn.Sel.Name != "String" || len(call.Args) != 0 {
		return "", false
	}
	id, ok := fn.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	return id.Name, true
}

// builderWrites collects, for each `var x strings.Builder` in decl, every
// fragment written into it. A write whose shape it does not recognize is
// recorded as a non-constant expression, so the builder fails the check.
func builderWrites(decl ast.Decl) map[string][]ast.Expr {
	writes := map[string][]ast.Expr{}
	fn, ok := decl.(*ast.FuncDecl)
	if !ok {
		return writes
	}
	// Declare first, so a builder that is never written to still resolves.
	ast.Inspect(fn, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || !isStringsBuilder(spec.Type) {
			return true
		}
		for _, name := range spec.Names {
			if _, seen := writes[name.Name]; !seen {
				writes[name.Name] = nil
			}
		}
		return true
	})
	ast.Inspect(fn, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if _, isBuilder := writes[id.Name]; !isBuilder {
			return true
		}
		switch sel.Sel.Name {
		case "WriteString", "WriteByte", "WriteRune":
			writes[id.Name] = append(writes[id.Name], call.Args[0])
		}
		return true
	})
	return writes
}

// isStringsBuilder reports whether a type expression is strings.Builder.
func isStringsBuilder(t ast.Expr) bool {
	sel, ok := t.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Builder" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "strings"
}

// passesSQLThrough reports whether decl is one of the few functions that hand
// SQL they were given straight to pgx without building any of it. Their
// callers are checked instead: `queryRead` and `queryRowRead` are themselves
// treated as query calls, and `fallbackRow` only replays what `queryRowRead`
// was given. `runMigrations` is not in this list: it is checked like any other
// function, with isEmbeddedMigrationSQL permitting only the one statement that
// executes an embedded migration file.
func passesSQLThrough(decl ast.Decl) bool {
	fn, ok := decl.(*ast.FuncDecl)
	if !ok {
		return false
	}
	switch fn.Name.Name {
	case "queryRead", "queryRowRead":
		return true
	}
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	recv := fn.Recv.List[0].Type
	if star, isPtr := recv.(*ast.StarExpr); isPtr {
		recv = star.X
	}
	id, ok := recv.(*ast.Ident)
	return ok && id.Name == "fallbackRow"
}

// isPlaceholderList matches valuePlaceholders(offset, count), this package's
// generator for a VALUES tuple. It emits nothing but parentheses, commas and
// `$n`: the row's values travel in the args slice, never in the SQL. The batch
// inserts are the only callers.
func isPlaceholderList(call *ast.CallExpr) bool {
	fn, ok := call.Fun.(*ast.Ident)
	return ok && fn.Name == "valuePlaceholders" && len(call.Args) == 2
}

// isPlaceholderNumber matches strconv.Itoa(len(args)+1), the one computed
// fragment the paginated queries use, to number their next $n placeholder.
func isPlaceholderNumber(call *ast.CallExpr) bool {
	fn, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || fn.Sel.Name != "Itoa" || len(call.Args) != 1 {
		return false
	}
	if pkg, ok := fn.X.(*ast.Ident); !ok || pkg.Name != "strconv" {
		return false
	}
	sum, ok := call.Args[0].(*ast.BinaryExpr)
	if !ok || sum.Op != token.ADD {
		return false
	}
	length, ok := sum.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	name, ok := length.Fun.(*ast.Ident)
	one, isLit := sum.Y.(*ast.BasicLit)
	return ok && name.Name == "len" && isLit && one.Value == "1"
}
