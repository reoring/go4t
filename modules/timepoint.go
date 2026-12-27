package modules

import (
	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/std"
)

// The general go:time binding mirrors Time as Int. The decision boundary
// instead passes time.Time by value, without pointer boxing or a Unix epoch
// conversion. Do not grant that ABI to a replacement std/timepoint module.
func bindTimepoint(m *ast.Module) {
	if m.ImportPath != "std/timepoint" || len(m.Files) != 1 {
		return
	}
	if m.Path != m.ImportPath {
		source, err := std.FS.ReadFile("timepoint/timepoint.gt")
		if err != nil || m.Files[0].Source != string(source) {
			return
		}
	}
	m.ForeignHandleKeys = map[string]ast.ForeignHandle{
		"Instant": {PackagePath: "time", TypeName: "Time"},
	}
}
