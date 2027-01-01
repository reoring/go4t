# ADR 0068: Synthesize and recheck a finite history machine

Status: Phase 5.4 integration, not a release. Follows [verification boundaries](0036-verification-boundaries.md).

A transition table is not an observation of the past. Require an ordinary, standalone go4t file with two nonempty nullary enums `State` and `Event`, `initial() State`, `goal(State) Bool`, `safe` and `receipt` of type `(Bool, State, Event, State) Bool`, and `retain(State, State) Bool`. No supplied `step`. The initial bit is false. Every event is admitted. On each reachable edge require `safe` with the prior bit and `retain`, then update the bit with `receipt`. Some finite path must reach `goal`, possibly the empty path. Require total pure callbacks even for combinations not visited by a particular candidate.

## Boundary and ownership

`internal/machinesynth` is Kubernetes independent. `Synthesize(ctx, source)` is explicit, never invoked by the editor, ordinary checking or building. Only a complete success yields a result. There is no external JSON input, new CLI or controller action in this phase.

* Binding (`model.go`, `execute.go`): `loadOracle(ctx context.Context, source string) (*oracle, error)` checks standalone declarations and dependencies, applies `tableCount` before allocating products, and observes all five functions in an isolated driver. `runImplementation(ctx context.Context, d domains, source []byte) (implementation, error)` checks the final source and proofs, then executes its initial and every step. Use `codegen.ExportTable` for both, not strings assembled from constructor names. Verify correspondence to declaration order before using dense indices. Missing/malformed evidence, build and execution errors never become a rejected candidate.
* Search (`search.go`): `solve(ctx context.Context, o *oracle) (implementation, Counts, error)` enumerates all complete tables, including unreachable rows, after overflow-safe caps of 16,384 rows and 1,000,000 tables. Use `reach.Search` and `reach.SearchHistory` for exhaustive reach and product closure. Return `CONFLICT` or `UNDERSPECIFIED` with a differing row only after exhaustive search; never confuse cancellation or a bound with either. `checkHistory(ctx context.Context, o *oracle, got implementation) (Coverage, error)` applies the same obligations to executed results without searching.
* Integration (`synthesize.go`): materialize Finite IR v1 and supply its rows as equalities to the existing finite synthesizer. Emit a standalone initial function as well. Compare the executed initial and every row with the selection, and return the executed behavior to the original monitor. Row proofs alone establish neither history safety nor reachability. The adapter may use the checked result, not a caller-supplied JSON table.

## Acceptance

Publication and ConfigDelivery must reproduce respectively 729/540/1 and 16/12/1 (tables/reachable/solutions), including the initial and every row of the research IR. Compare the generated Go against independent history oracles through length six. Reject a changed initial alone, a changed row, missing or incorrect roles, an impossible history and incomplete search. No dependency on the research checkout, Python, Z3 or Kubernetes at runtime.
