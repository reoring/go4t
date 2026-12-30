package verification

import (
	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

type ConformanceRequest struct {
	Modules                  []*ast.Module
	Program                  *types.Program
	Name, SourceDigest, Tool string
	Limits                   c.Limits
	Contract                 *contract.Input
}

type ConformanceReport struct {
	Verdict  verify.Verdict   `json:"verdict"`
	Reason   string           `json:"reason,omitempty"`
	Identity c.Identity       `json:"identity"`
	Counts   *c.Counts        `json:"counts,omitempty"`
	Digest   string           `json:"suite_sha256,omitempty"`
	Contract *contract.Report `json:"contract,omitempty"`
}
