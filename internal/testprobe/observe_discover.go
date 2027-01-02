package testprobe

import (
	"bytes"
	_ "embed"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

//go:embed observe.gotmpl
var observeHook []byte

type observeGuard struct {
	test, line string
}

type observeEdit struct {
	at   int
	text string
}

// Only direct chains have an unambiguous constructor and Build result. Don't
// guess the type of a local variable called builder or of another Build method.
func observeBuilder(x ast.Expr, fake string) bool {
	for {
		call, ok := ast.Unparen(x).(*ast.CallExpr)
		if !ok {
			return false
		}
		s, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		if id, ok := s.X.(*ast.Ident); ok {
			return id.Name == fake && id.Obj == nil && s.Sel.Name == "NewClientBuilder"
		}
		x = s.X
	}
}

func observeTestingParam(fn *ast.FuncType, pkg string) string {
	for _, p := range fn.Params.List {
		ptr, ok := p.Type.(*ast.StarExpr)
		if !ok || len(p.Names) != 1 || p.Names[0].Name == "_" {
			continue
		}
		s, ok := ptr.X.(*ast.SelectorExpr)
		if !ok || s.Sel.Name != "T" {
			continue
		}
		if id, ok := s.X.(*ast.Ident); ok && id.Name == pkg {
			return p.Names[0].Name
		}
	}
	return ""
}

// Match a disjunction containing both nil checks and both dereferenced
// inequalities on the same captured value. Mark the nil checks themselves:
// a different reason for reaching the same Fatalf must not calibrate a site.
func observeChecks(cond ast.Expr) (uid, rv *ast.BinaryExpr) {
	var receiver string
	var uidCmp, rvCmp bool
	var visit func(ast.Expr)
	visit = func(x ast.Expr) {
		b, ok := ast.Unparen(x).(*ast.BinaryExpr)
		if !ok {
			return
		}
		if b.Op == token.LOR {
			visit(b.X)
			visit(b.Y)
			return
		}
		left := ast.Unparen(b.X)
		switch b.Op {
		case token.EQL:
			if id, ok := ast.Unparen(b.Y).(*ast.Ident); !ok || id.Name != "nil" {
				return
			}
		case token.NEQ:
			star, ok := left.(*ast.StarExpr)
			if !ok {
				return
			}
			left = ast.Unparen(star.X)
		default:
			return
		}
		s, ok := left.(*ast.SelectorExpr)
		if !ok || (s.Sel.Name != "UID" && s.Sel.Name != "ResourceVersion") {
			return
		}
		id, ok := ast.Unparen(s.X).(*ast.Ident)
		if !ok || (receiver != "" && receiver != id.Name) {
			return
		}
		receiver = id.Name
		if s.Sel.Name == "UID" {
			if b.Op == token.EQL {
				uid = b
			} else {
				uidCmp = true
			}
		} else if b.Op == token.EQL {
			rv = b
		} else {
			rvCmp = true
		}
	}
	visit(cond)
	if !uidCmp || !rvCmp {
		return nil, nil
	}
	return uid, rv
}

func observeFatal(stmt *ast.IfStmt, t string) *ast.CallExpr {
	if len(stmt.Body.List) != 1 {
		return nil
	}
	expr, ok := stmt.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return nil
	}
	call, ok := expr.X.(*ast.CallExpr)
	if !ok {
		return nil
	}
	s, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (s.Sel.Name != "Fatalf" && s.Sel.Name != "Fatal") {
		return nil
	}
	if id, ok := s.X.(*ast.Ident); !ok || id.Name != t {
		return nil
	}
	return call
}

func observeDiscover(p Package, evidence *observeEvidence) (map[string][]byte, []observeGuard, error) {
	overlay := make(map[string][]byte)
	var guards []observeGuard
	fs := token.NewFileSet()
	for _, file := range p.Files {
		src, err := os.ReadFile(file)
		if err != nil {
			return nil, nil, err
		}
		f, err := parser.ParseFile(fs, file, src, 0)
		if err != nil || f.Name.Name != p.Name {
			return nil, nil, fmt.Errorf("observe: invalid internal test file %s", filepath.Base(file))
		}
		var fake, testing string
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			name := filepath.Base(path)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			switch path {
			case "testing":
				testing = name
			case "sigs.k8s.io/controller-runtime/pkg/client/fake":
				fake = name
			}
		}
		var edits []observeEdit
		wrap := func(x ast.Expr, prefix string) {
			edits = append(edits, observeEdit{fs.PositionFor(x.Pos(), false).Offset, prefix},
				observeEdit{fs.PositionFor(x.End(), false).Offset, ")"})
		}
		var walk func(ast.Node, string, string)
		walk = func(root ast.Node, t, test string) {
			ast.Inspect(root, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.FuncDecl:
					if x.Body != nil {
						walk(x.Body, observeTestingParam(x.Type, testing), x.Name.Name)
					}
					return false
				case *ast.FuncLit:
					inner := observeTestingParam(x.Type, testing)
					if inner == "" {
						inner = t
					}
					walk(x.Body, inner, "")
					return false
				case *ast.CallExpr:
					s, ok := x.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					if s.Sel.Name == "NewClientBuilder" && observeBuilder(x, fake) {
						evidence.Unsupported++
					}
					if t != "" && s.Sel.Name == "Build" && observeBuilder(s.X, fake) {
						wrap(x, "go4tObserveWrap("+t+",")
						evidence.Hooks++
						evidence.Unsupported--
					}
				case *ast.IfStmt:
					if t == "" || !strings.HasPrefix(test, "Test") {
						return true
					}
					fatal := observeFatal(x, t)
					if fatal == nil {
						return true
					}
					uid, rv := observeChecks(x.Cond)
					if uid != nil && rv != nil {
						line := filepath.Base(file) + ":" + strconv.Itoa(fs.PositionFor(fatal.Pos(), false).Line)
						guards = append(guards, observeGuard{test, line})
						prefix := fmt.Sprintf("go4tObserveNil(%s,%d,", t, len(guards))
						wrap(uid, prefix+`"UID",`)
						wrap(rv, prefix+`"RV",`)
					}
				}
				return true
			})
		}
		walk(f, "", "")
		if len(edits) != 0 {
			// Insert without printing the AST: preserve source lines and build tags.
			sort.SliceStable(edits, func(i, j int) bool { return edits[i].at < edits[j].at })
			var out bytes.Buffer
			out.Grow(len(src))
			start := 0
			for _, e := range edits {
				out.Write(src[start:e.at])
				out.WriteString(e.text)
				start = e.at
			}
			out.Write(src[start:])
			overlay[file] = out.Bytes()
		}
	}
	evidence.Guards = len(guards)
	if evidence.Hooks != 0 && len(guards) != 0 {
		file := filepath.Join(p.Dir, "zz_go4t_observe_test.go")
		if _, err := os.Lstat(file); !os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("observe: cannot add %s", filepath.Base(file))
		}
		overlay[file] = append([]byte("package "+p.Name+"\n"), observeHook...)
	}
	return overlay, guards, nil
}
