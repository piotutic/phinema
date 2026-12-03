// Package arch checks the backend rules of docs/ARCHITECTURE.md that a
// program can check: which packages may import which, that test helpers stay
// in tests, and how many names each package exports. It has no code of its
// own, only this test.
package arch

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// root is the repository root, seen from this package's directory.
const root = "../.."

const doc = "docs/ARCHITECTURE.md"

// allowed is the import table: the packages of this module each package may
// import, by path from the repository root. It is the table in
// docs/ARCHITECTURE.md; change both together. Test files are not checked.
var allowed = map[string][]string{
	"internal/settings": nil,
	"internal/store":    nil,
	"internal/engine":   nil,
	"internal/media":    {"internal/engine"},
	"internal/metadata": {"internal/settings", "internal/store"},
	"internal/convert":  {"internal/media", "internal/settings"},
	"internal/library":  {"internal/engine", "internal/media", "internal/metadata", "internal/settings", "internal/store"},
	"internal/server": {"internal/convert", "internal/engine", "internal/library", "internal/media",
		"internal/metadata", "internal/settings", "internal/store"},
	"internal/testutil": {"internal/engine"},
	"cmd/phinema": {"internal/convert", "internal/engine", "internal/library", "internal/media",
		"internal/metadata", "internal/server", "internal/settings", "internal/store", "web"},
	"cmd/devseed": {"internal/engine"},
}

// budgets caps the exported names of each internal package. Counted:
// package-level constants, variables, types and functions, and the methods of
// exported types. Not counted: exported struct fields and interface methods.
// They start at what the packages exported when this check was added. Lower a
// budget when a package narrows. Raise one only as docs/ARCHITECTURE.md
// ("Changing the baseline or a budget") allows, with the reason in the commit
// message.
var budgets = map[string]int{
	"internal/settings": 49,
	"internal/store":    51,
	"internal/engine":   29,
	"internal/media":    44,
	"internal/metadata": 44,
	"internal/convert":  25,
	"internal/library":  59,
	"internal/server":   3,
	"internal/testutil": 21,
}

// pkg is what the check needs of one package's non-test files.
type pkg struct {
	imports  map[string][]string // import path from the root -> files importing it
	exported []string
}

func TestArchitecture(t *testing.T) {
	module := modulePath(t)
	pkgs := map[string]*pkg{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			// Hidden folders (.git, .github, worktrees), test data and the
			// web UI's dependencies and build output hold no module code.
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" ||
				rel == "web/node_modules" || rel == "web/dist") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		name := filepath.ToSlash(filepath.Dir(rel))
		p := pkgs[name]
		if p == nil {
			p = &pkg{imports: map[string][]string{}}
			pkgs[name] = p
		}
		return readFile(path, rel, module, p)
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range slices.Sorted(maps.Keys(pkgs)) {
		p := pkgs[name]
		table, listed := allowed[name]
		// Every package under internal/ and cmd/ is in the table; one
		// elsewhere in the module (web) only once it imports module packages.
		mustList := strings.HasPrefix(name, "internal/") || strings.HasPrefix(name, "cmd/") || len(p.imports) > 0
		if !listed && mustList {
			t.Errorf("%s is not in the import table. Add it to allowed in internal/arch/arch_test.go and to the table in %s, "+
				"with the packages it may import.", name, doc)
		}
		for _, imp := range slices.Sorted(maps.Keys(p.imports)) {
			files := strings.Join(p.imports[imp], ", ")
			switch {
			case imp == "internal/testutil":
				t.Errorf("%s imports internal/testutil: test helpers belong in _test.go files only (%s, import rules).", files, doc)
			case mustList && !slices.Contains(table, imp):
				t.Errorf("%s imports %s, which the import table does not allow for %s. Dependencies point one way; "+
					"see the table in %s before changing it.", files, imp, name, doc)
			}
		}

		if !strings.HasPrefix(name, "internal/") {
			continue
		}
		budget, ok := budgets[name]
		if !ok {
			t.Errorf("%s has no exported-name budget. Add it to budgets in internal/arch/arch_test.go (%s, principles).", name, doc)
			continue
		}
		t.Logf("%s: %d exported names, budget %d", name, len(p.exported), budget)
		if n := len(p.exported); n > budget {
			slices.Sort(p.exported)
			t.Errorf("%s exports %d names, over its budget of %d. A new exported name needs a reason: keep it unexported "+
				"if you can. Raise the budget in internal/arch/arch_test.go only as %s (\"Changing the baseline or a "+
				"budget\") allows, with the reason in the commit message. Exported now: %s",
				name, n, budget, doc, strings.Join(p.exported, ", "))
		}
	}

	// A table entry without a package means the table is stale, or this
	// test looked in the wrong place and checked nothing.
	for _, name := range slices.Sorted(maps.Keys(allowed)) {
		if pkgs[name] == nil {
			t.Errorf("%s is in the import table but has no Go files; remove it from allowed and budgets in "+
				"internal/arch/arch_test.go and from %s.", name, doc)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(budgets)) {
		if pkgs[name] == nil {
			t.Errorf("%s has an exported-name budget but no Go files; remove it from budgets.", name)
		}
	}
}

// readFile adds one file's module imports and exported names to p.
func readFile(path, rel, module string, p *pkg) error {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	for _, spec := range f.Imports {
		imp := strings.Trim(spec.Path.Value, `"`)
		if after, ok := strings.CutPrefix(imp, module+"/"); ok {
			p.imports[after] = append(p.imports[after], rel)
		}
	}
	for _, decl := range f.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if !decl.Name.IsExported() {
				continue
			}
			if decl.Recv == nil {
				p.exported = append(p.exported, decl.Name.Name)
			} else if recv := receiver(decl.Recv.List[0].Type); ast.IsExported(recv) {
				p.exported = append(p.exported, recv+"."+decl.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					if spec.Name.IsExported() {
						p.exported = append(p.exported, spec.Name.Name)
					}
				case *ast.ValueSpec:
					for _, n := range spec.Names {
						if n.IsExported() {
							p.exported = append(p.exported, n.Name)
						}
					}
				}
			}
		}
	}
	return nil
}

// receiver returns the name of a method's receiver type: T for T, *T, T[K]
// and *T[K].
func receiver(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}

// modulePath reads the module path from go.mod.
func modulePath(t *testing.T) string {
	t.Helper()
	f, err := os.Open(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if after, ok := strings.CutPrefix(sc.Text(), "module "); ok {
			return strings.TrimSpace(after)
		}
	}
	t.Fatal("go.mod has no module line")
	return ""
}
