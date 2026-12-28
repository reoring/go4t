package extract

import (
	"fmt"
	"go/ast"
	"go/types"
	"maps"

	"github.com/reoring/go4t/internal/native"
)

// NativeReference checks the closed Go decision without attempting go4t
// lowering. All names, including file-local imports, belong to the session's
// original type universe. The returned snapshot is read-only.
func (s *Session) NativeReference(path, name string) (*native.Reference, error) {
	src, err := s.source(path)
	if err != nil {
		return nil, err
	}
	pkg, err := s.Load(path)
	if err != nil {
		return nil, err
	}
	d, err := pkg.analyze([]string{name})
	if err != nil {
		return nil, err
	}
	fn := d.roots[0]
	sig := fn.Type().(*types.Signature)
	if sig.Params().Len() != 1 {
		return nil, fmt.Errorf("native reference %s: expected one value argument", name)
	}
	input, output := sig.Params().At(0).Type(), sig.Results().At(0).Type()
	if err := pkg.nativeType(input, true); err != nil {
		return nil, fmt.Errorf("native reference %s input: %w", name, err)
	}
	if err := pkg.nativeType(output, true); err != nil {
		return nil, fmt.Errorf("native reference %s result: %w", name, err)
	}
	decl := d.bodies[fn]
	var owner *ast.File
	for _, file := range pkg.files {
		for _, node := range file.Decls {
			if node == decl {
				owner = file
			}
			if f, ok := node.(*ast.FuncDecl); ok && f.Recv == nil && f.Name.Name == "init" {
				return nil, fmt.Errorf("%s: unsupported package init function", pkg.fset.Position(f.Pos()))
			}
		}
	}
	// Ignore //line remapping: the overlay must edit the physical source.
	file := pkg.fset.PositionFor(decl.Pos(), false).Filename
	if ast.IsGenerated(owner) {
		return nil, fmt.Errorf("%s: cannot use generated function %s as a native reference", file, name)
	}
	imports := make(map[string]*types.Package, len(owner.Imports))
	for _, spec := range owner.Imports {
		obj := pkg.info.PkgNameOf(spec)
		switch obj.Name() {
		case ".":
			return nil, fmt.Errorf("%s: unsupported dot import %s", file, spec.Path.Value)
		case "_":
			continue
		}
		imports[obj.Name()] = obj.Imported()
	}
	build := maps.Clone(pkg.build)
	digest, err := nativeDigest(src.syntax.Package, build, src.syntax.FileHashes)
	if err != nil {
		return nil, err
	}
	return &native.Reference{
		Dir: src.syntax.Dir, Path: file, Name: name,
		Package: pkg.pkg, Fset: pkg.fset, Decl: decl, Files: pkg.files, Info: &pkg.info,
		Imports: imports, Input: input, Output: output, IntBits: int(pkg.intBits),
		Build: build, Digest: digest,
		SourceNames: src.syntax.GoFiles, SourceHashes: src.syntax.FileHashes,
	}, nil
}

// Native comparison cannot project away an unsupported leaf, even one that
// neither the reference nor the candidate reads. It constructs every input
// field and compares the entire result in the declaring package.
func (s *Package) nativeType(t types.Type, allowRecord bool) error {
	named, _ := types.Unalias(t).(*types.Named)
	if named != nil {
		obj := named.Obj()
		if named.TypeArgs().Len() != 0 || named.TypeParams().Len() != 0 {
			return fmt.Errorf("unsupported generic Go type %s", t)
		}
		if obj.Pkg() != s.pkg && (!obj.Exported() || obj.Pkg().Path() == "time") {
			return fmt.Errorf("unsupported external Go type %s", t)
		}
		// NumMethods includes methods declared with pointer receivers. A
		// user-defined lock can otherwise look like an ordinary integer.
		var lock, unlock bool
		for i := range named.NumMethods() {
			method := named.Method(i)
			switch name := method.Name(); name {
			case "MarshalJSON", "UnmarshalJSON", "MarshalText", "UnmarshalText", "MarshalBinary", "UnmarshalBinary":
				return fmt.Errorf("unsupported custom marshaling method %s.%s", t, name)
			case "Lock", "Unlock":
				sig := method.Type().(*types.Signature)
				if sig.Params().Len() == 0 && sig.Results().Len() == 0 {
					lock = lock || name == "Lock"
					unlock = unlock || name == "Unlock"
				}
			}
		}
		if lock && unlock {
			return fmt.Errorf("unsupported lock type %s", t)
		}
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		if u.Kind() != types.Uintptr && u.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0 {
			return nil
		}
	case *types.Struct:
		if !allowRecord || named == nil || named.Obj().Pkg() != s.pkg {
			return fmt.Errorf("expected a flat named local struct, got %s", t)
		}
		for i := range u.NumFields() {
			f := u.Field(i)
			if f.Embedded() || f.Name() == "_" || !f.Exported() && f.Pkg() != s.pkg {
				return fmt.Errorf("unsupported embedded, blank or inaccessible field %s.%s", t, f.Name())
			}
			if err := s.nativeType(f.Type(), false); err != nil {
				return fmt.Errorf("%s.%s: %w", t, f.Name(), err)
			}
		}
		return nil
	}
	return fmt.Errorf("unsupported native Go type %s", t)
}
