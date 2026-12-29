package population

import (
	_ "embed"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
	engine "github.com/reoring/go4t/verify/population"
)

//go:embed semantics.gt.tmpl
var semantics string

//go:embed roles.gt.tmpl
var roles string

func statements(s *System, selected []engine.Helper) string {
	return basis(s, selected) + "\n" + semantics + "\n" + roles + "\n"
}

// Type-check a new view. The caller must still check every proof.
func compile(s *System, source string) (*ast.File, *types.Program, error) {
	file, err := parser.Parse(source)
	if err != nil {
		return nil, nil, err
	}
	file.Name = s.ProofFile
	mods := slices.Clone(s.Modules)
	entry := *mods[len(mods)-1]
	entry.Files = append(slices.Clip(entry.Files), file)
	mods[len(mods)-1] = &entry
	p, err := types.Check(mods)
	return file, p, err
}
