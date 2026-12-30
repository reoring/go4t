# ADR 0054: Discover candidate laws from transitions

Status: Experiment, not a CLI or release decision. Baseline v0.13.1 (fd3214e142).

Can a model with no supplied equation yield an ordinary, recheckable law,
a reachable witness when the law is lost, and several possible repairs?
Keep all experiments in `cmd/go4t/testdata/discovery`, package `discovery`.
No production imports or changes to the trusted checker. Run explicitly with
`go test -count=1 -v ./cmd/go4t/testdata/discovery`.

## Evidence boundary

The input is a transition table, not arbitrary Go or a parser for arbitrary
`.gt` programs. An additive model has ordered fields, an initial value and
one vector of simultaneous increments per always-enabled event. Generate
ordinary go4t from that same input. B and C extend this domain privately.
Names are labels, not hints. Discovery does not receive expected answers.
Use wrapping Int throughout checks, not an assumption of no overflow. A
small integer search is incomplete over the ring. Never cancel a non-unit
from a modular equality. Report limits and discovery work separately from
certificate size, branches and solver-free recheck cost.

Distinguish an all-state conserved quantity from its initial level and from
a conditional invariant. Check entry as well as preservation; require a
reachable guard witness. Only a successful ordinary check bound to the
intended model and statement is proof. A failed proof, an unreachable
induction failure or a missing candidate is not a law regression. Replay
from the actual start, including the first bad prefix. A baseline is not
human intent. A repair balances an equation, not necessarily the business
rule. Assess independent domain constraints before accepting any repair.

## Independently runnable slices

`contract_test.go` is the sole shared model, source emitter and checker
harness. Each owner writes only its named `_test.go` file, including its own
controls. No sibling imports or dependencies. See ADR 0053 for prior controls.

- A `linear`: `linear(m model) []vector` — derive small integral directions from simultaneous changes; multiple independent laws and noise.
- B `affine`: compute reachable affine relations for copy, offset and reset updates, distinct from all-state conservation.
- C `guard`: infer phase and relation, reject vacuity, test recovery exit and internal transitions independently.
- D `exception`: leave-one-event-out hypotheses; show competing explanations and reachable exceptions, not intent.
- E `differential`: `compareLaw(old, next model, c vector) (string, []string)` — recheck an old proven level, preserve names across reorder, replay loss.
- F `modular`: discover nontrivial congruences invisible over the integers and reject invalid cancellation.
- G `ranking`: measure alternative proofs of the same claim, separate search and recheck, compare Pareto costs.
- H `validation`: `validate(t *testing.T, m model, c vector, artifact string) error` — bind the exact expected theorem/model and recheck; reject substituted claims and damaged evidence.
- I `balance`: `flows(m model) []vector` — find sparse nonzero event changes, prove exact signed flow, distinguish from conservation.
- J `generators`: `generators(rows []vector) []vector` — remove dependent observations without changing their generated module; retain even torsion.
- Integration owner: check discovery, renamed/noisy models and mutation against the unchanged compiler, reconcile A/E/H/I/J, propose and recheck single-coordinate repairs. No automatic adoption.
