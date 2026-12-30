package verification

import (
	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
	a "github.com/reoring/go4t/verify/abstraction"
)

// AbstractionRequest is resolved from the checked input, never from generated code.
type AbstractionRequest struct {
	Modules            []*ast.Module
	Program            *types.Program
	SourceDigest, Tool string
	Request            a.Request
}

type AbstractionReport struct {
	a.Result
	Subject string `json:"subject_sha256"`
}
