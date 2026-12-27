// Package refinement executes the two plans proved in refinement.gt.
// From this directory run go generate execute.go, then go test .
package refinement

import "example.com/refinement/model_gen"

//go:generate go run github.com/reoring/go4t/cmd/go4t check refinement.gt
//go:generate go run github.com/reoring/go4t/cmd/go4t build --emit-go model_gen --package model refinement.gt

// Client counts at the method boundary, not retries or transport round trips.
// Effects are assumed to succeed; CheckGrant does not make the next call atomic.
type Client interface {
	ReadPod() int64
	CheckGrant() bool
	ExecuteSQL(version int64)
	OpenConnection(version int64)
}

func Original(c Client) model.Outcome {
	return execute(c, model.OriginalPlan())
}

// Optimized requires a snapshot guarantee for the adjacent Pod reads when
// stable is true. It never assumes the grant is stable.
func Optimized(c Client, stable bool) model.Outcome {
	return execute(c, model.OptimizedPlan(stable))
}

func execute(c Client, ops []model.Operation) model.Outcome {
	var version int64
	var result model.Outcome = model.OutcomeClosed{}
	for _, op := range ops {
		switch op {
		case model.OperationReadPod:
			version = c.ReadPod()
		case model.OperationCheckGrant:
			if !c.CheckGrant() {
				return result
			}
		case model.OperationExecuteSQL:
			c.ExecuteSQL(version)
			result = model.OutcomeProvisioned{Version: version}
		case model.OperationOpenConnection:
			c.OpenConnection(version)
			result = model.OutcomeOpened{Version: version}
		default:
			panic("unhandled operation: " + op.String())
		}
	}
	return result
}
