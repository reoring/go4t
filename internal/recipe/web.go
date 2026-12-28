package recipe

import (
	_ "embed"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/synth"
)

const webSignature = `
type Observation = { suspended: Bool, databaseReady: Bool, secretReady: Bool }
type Intent = Pause | WaitDatabase | WaitSecret | Maintain
synth func intent(o Observation) Intent
`

// WebApplication-v1 is a fixed graph. Only intent is synthesized; the staged
// observer and effect choices are checked together with the application's laws.
//
//go:embed web_types.gtinc
var webTypes string

//go:embed web_plan.gtinc
var webPlan string

func webProfile(file *ast.File) (profile, error) {
	b, err := parseWebBinding(file)
	if err != nil {
		return profile{}, err
	}
	return profile{
		pos: b.pos, input: "WebApplication.intent", signature: webSignature,
		compose: func(*synth.Table) string { return webTypes + "\n" + webPlan },
		connect: b.connect,
	}, nil
}
