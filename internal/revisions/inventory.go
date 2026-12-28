package revisions

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
)

func inventory(before, after string, old, next files, selectGo selectPackage) ([]Change, error) {
	var changes []Change
	changed := make(map[string][]string)
	present := make(map[string]bool)
	remaining := make(map[string]bool)
	record := func(path string) {
		dir, name := filepath.Dir(path), filepath.Base(path)
		if filepath.Ext(name) != ".go" {
			changes = append(changes, Change{dir, name, "changed non-Go build input"})
			return
		}
		changed[dir] = append(changed[dir], name)
	}
	for path, digest := range old {
		if filepath.Ext(path) == ".go" {
			present[filepath.Dir(path)] = true
		}
		if hash, ok := next[path]; !ok || hash != digest {
			record(path)
		}
	}
	for path := range next {
		if filepath.Ext(path) == ".go" {
			remaining[filepath.Dir(path)] = true
		}
		if _, ok := old[path]; !ok {
			record(path)
		}
	}
	var dirs []string
	for dir := range changed {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	for _, dir := range dirs {
		a, err := load(before, dir, present[dir], selectGo)
		if err != nil {
			return nil, fmt.Errorf("before %s: %w", dir, err)
		}
		b, err := load(after, dir, remaining[dir], selectGo)
		if err != nil {
			return nil, fmt.Errorf("after %s: %w", dir, err)
		}
		for _, file := range changed[dir] {
			path := filepath.Join(dir, file)
			_, was := old[path]
			_, now := next[path]
			if was && !a.active[file] || now && !b.active[file] {
				changes = append(changes, Change{dir, file, "not selected by the current Go build"})
			}
		}
		if a.pkg != "" && b.pkg != "" && a.pkg != b.pkg {
			changes = append(changes, Change{dir, "package", "changed package name"})
		}
		changes = append(changes, affected(dir, a, b)...)
	}
	slices.SortFunc(changes, func(a, b Change) int {
		if a.Dir != b.Dir {
			return strings.Compare(a.Dir, b.Dir)
		}
		return strings.Compare(a.Name, b.Name)
	})
	return changes, nil
}

type declaration struct {
	kind, source, signature string
}

type index struct {
	pkg    string
	active map[string]bool
	decls  map[string]declaration
	users  map[string][]string
}

func load(root, dir string, exists bool, selectGo selectPackage) (*index, error) {
	p := &index{}
	if !exists {
		return p, nil // whole package added or removed
	}
	pkg, err := selectGo(filepath.Join(root, dir))
	if err != nil {
		return nil, err
	}
	if len(pkg.SFiles) != 0 {
		return nil, fmt.Errorf("unsupported assembly package")
	}
	p.pkg = pkg.Name
	p.active = make(map[string]bool)
	p.decls = make(map[string]declaration)
	p.users = make(map[string][]string)
	for _, name := range pkg.GoFiles {
		p.active[name] = true
		if err := p.readFile(pkg.Dir, name); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (p *index) readFile(dir, file string) error {
	fset := token.NewFileSet()
	// Keep parser object resolution: local shadowing and selector names are
	// not package dependencies. Cross-file references remain unresolved.
	f, err := parser.ParseFile(fset, filepath.Join(dir, file), nil, parser.ParseComments)
	if err != nil {
		return err
	}
	unresolved := make(map[*ast.Ident]bool, len(f.Unresolved))
	for _, id := range f.Unresolved {
		unresolved[id] = true
	}
	var problem error
	text := func(n ast.Node) string {
		var b strings.Builder
		if err := format.Node(&b, token.NewFileSet(), n); err != nil {
			problem = err
		}
		return b.String()
	}
	add := func(name string, d declaration, n ast.Node) {
		if _, ok := p.decls[name]; ok {
			problem = fmt.Errorf("duplicate declaration %s", name)
			return
		}
		p.decls[name] = d
		ast.Inspect(n, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if ok && id.Name != name && (unresolved[id] || id.Obj != nil && id.Obj == f.Scope.Lookup(id.Name)) {
				p.users[id.Name] = append(p.users[id.Name], name)
			}
			return true
		})
	}
	// File-local imports and compiler directives can change the meaning of
	// an otherwise identical body. They are not executable comparison roots.
	var context strings.Builder
	for _, imp := range f.Imports {
		fmt.Fprintln(&context, text(&ast.GenDecl{Tok: token.IMPORT, Specs: []ast.Spec{imp}}))
	}
	for _, group := range f.Comments {
		for _, c := range group.List {
			if strings.HasPrefix(c.Text, "//go:build ") || strings.HasPrefix(c.Text, "// +build ") {
				fmt.Fprintln(&context, c.Text)
			} else if strings.HasPrefix(c.Text, "//go:") {
				// Moving a directive to another declaration is significant too.
				fmt.Fprintln(&context, fset.PositionFor(c.Pos(), false).Offset, c.Text)
			}
		}
	}
	if context.Len() != 0 {
		p.decls[file] = declaration{kind: "imports or compiler directives", source: context.String()}
	}
	var vars, inits, blanks int
	for _, node := range f.Decls {
		switch d := node.(type) {
		case *ast.FuncDecl:
			name := d.Name.Name
			d.Doc = nil
			decl := declaration{kind: "function", source: file + "\x00" + text(d)}
			switch {
			case d.Recv != nil:
				if len(d.Recv.List) != 1 {
					return fmt.Errorf("%s: invalid method receiver", file)
				}
				name = text(d.Recv.List[0].Type) + "." + name
				decl.kind = "method"
			case name == "init" || name == "_":
				inits++
				name = fmt.Sprintf("%s:%s#%d", file, name, inits)
				decl.kind = "initializer or blank function"
			case d.Body == nil || d.Type.TypeParams != nil:
				decl.kind = "external or generic function"
			default:
				// Parameter names and grouping are not part of the signature.
				var sig strings.Builder
				for _, fields := range []*ast.FieldList{d.Type.Params, d.Type.Results} {
					if fields != nil {
						for _, field := range fields.List {
							typ := text(field.Type)
							for range max(1, len(field.Names)) {
								sig.WriteString(typ)
								sig.WriteByte(0)
							}
						}
					}
					sig.WriteByte('\n')
				}
				decl.signature = sig.String()
			}
			add(name, decl, d)
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			var group string
			if d.Tok == token.CONST {
				group = text(d) // implicit expressions and iota depend on the group
			}
			for _, spec := range d.Specs {
				var names []*ast.Ident
				source := group
				if d.Tok != token.CONST {
					source = text(&ast.GenDecl{Tok: d.Tok, Specs: []ast.Spec{spec}})
				}
				switch s := spec.(type) {
				case *ast.TypeSpec:
					names = []*ast.Ident{s.Name}
				case *ast.ValueSpec:
					names = s.Names
					if d.Tok == token.VAR {
						vars++
						source = fmt.Sprintf("%s:%d:%s", file, vars, source)
					}
				}
				for _, id := range names {
					name := id.Name
					if name == "_" {
						blanks++
						name = fmt.Sprintf("%s:blank#%d", file, blanks)
					}
					add(name, declaration{kind: d.Tok.String(), source: source}, spec)
				}
			}
		}
	}
	return problem
}

// Follow references (including stored function values) in both versions. Only
// ordinary functions are comparable. Other changes must remain visible even
// when there are also unrelated functions that can be checked successfully.
func affected(dir string, a, b *index) []Change {
	seen := make(map[string]bool)
	var queue []string
	enqueue := func(name string) {
		if !seen[name] {
			queue = append(queue, name)
			seen[name] = true
		}
	}
	for name, old := range a.decls {
		if old != b.decls[name] {
			enqueue(name)
		}
	}
	for name := range b.decls {
		if _, ok := a.decls[name]; !ok {
			enqueue(name)
		}
	}
	var changes []Change
	for i := 0; i < len(queue); i++ {
		name := queue[i]
		old, was := a.decls[name]
		next, now := b.decls[name]
		var reason string
		switch {
		case !was:
			reason = "added " + next.kind
		case !now:
			reason = "deleted " + old.kind
		case old.kind != next.kind:
			reason = "changed declaration kind"
		case old.kind != "function":
			reason = "unsupported " + old.kind + " change"
		case old.signature != next.signature:
			reason = "changed function signature"
		}
		changes = append(changes, Change{dir, name, reason})
		for _, users := range [][]string{a.users[name], b.users[name]} {
			for _, user := range users {
				enqueue(user)
			}
		}
	}
	return changes
}
