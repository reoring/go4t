// Package lab holds the private, compiled-model experiments of ADR 0052.
package lab

// State zero is initial. Every row has one slot per event, in declaration
// order. A missing input is Edge{To: -1}, distinct from an allowed no-op.
// Observation and Output encode only values selected by the contract.
type Label struct {
	Observation         string
	Safe, Trigger, Goal bool
	Enabled             uint64 // event bits
}

type Edge struct {
	To     int
	Output string // ordered marks and, where declared, exact cost
	Taken  bool   // credit for this event
}

type Graph struct {
	Events []string
	Labels []Label
	Edges  [][]Edge
}

// Source re-evaluates the emitted model, not the partitioner's graph.
// State IDs index immutable concrete values. Only the fixture owns the index.
type Source struct {
	Events []string
	States int
	Label  func(int) Label
	Step   func(int, int) Edge
}

func (s Source) Graph() Graph {
	g := Graph{Events: append([]string(nil), s.Events...), Labels: make([]Label, s.States), Edges: make([][]Edge, s.States)}
	for i := range g.Labels {
		g.Labels[i] = s.Label(i)
		g.Edges[i] = make([]Edge, len(s.Events))
		for j := range s.Events {
			g.Edges[i][j] = s.Step(i, j)
		}
	}
	return g
}

type Partition struct {
	Class  []int // detail ID -> quotient ID, numbered in first-occurrence order
	Q      Graph
	Rounds int // strict refinements after grouping by Label
}

type Minimize func(Graph) Partition

// A test is either a state label equality, an allowed check, a transition
// result equality (Output and Taken), or a guarded inverse image. Only Pre
// refers to another test, always an earlier index. No state IDs as tests.
type TestKind int

const (
	StateIs TestKind = iota
	Allowed
	OutputIs
	Pre
)

type Predicate struct {
	Kind   TestKind
	Label  Label
	Event  int
	Output string
	Taken  bool
	Child  int
}

type Profile uint8

const (
	Safety Profile = 1 << iota
	Observation
	Effects
	Temporal
	Reply
	Full = Safety | Observation | Effects | Temporal
)
