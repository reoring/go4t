package smt

// Status describes satisfiability of the submitted term, not a verdict
// about the program. The zero value provides no evidence.
type Status string

const (
	SAT     Status = "sat"
	UNSAT   Status = "unsat"
	Unknown Status = "unknown"
)

// Result carries a complete positional model (bool or int64) only for SAT.
// Executable comparison must replay it before reporting a counterexample.
type Result struct {
	Status Status
	Model  []any
	Reason string
}
