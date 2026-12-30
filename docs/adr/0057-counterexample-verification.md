# ADR 0057: Attributed counterexample verification

Implemented for v0.15.0, based on [v0.14.0](https://github.com/reoring/go4t/tree/v0.14.0).
The [reservation and seat examples](../../examples/counterexamples) exercise
lost replies and mutations that distinguish weak requirements from stronger ones.

## Decision

Keep [0051](0051-trace-conformance.md)'s distinction between observing Go
and proving a property. A counterexample has a subject, a comparison
protocol, a failure identity and a separate witness. A changed position is
not a changed failure. A changed operation, field or fault is. Failure IDs
hold public diagnostic labels only. They do not identify the underlying
cause of an observed violation. Neither a solver timeout nor a failed
induction step is a confirmed failure. No new proof rule, runtime service,
root dependency or successful `verify.Verdict` is needed.

- `verify.Assessment.SameFailure` requires identical nonempty target and
  protocol and the complete `FailureID`. `replay.Shrink` retains its API,
  digest checks, disabled-command preflight and the entire original difference.
  `verify/shrink` charges every probe, including final confirmation. Restarting
  at full width cost 51 probes vs 27 on the 133-command experiment, so keep
  the last successful block width. Single-deletion minimal does not mean
  shortest. Signed descent avoids negating MinInt64. `verify/temporal` replays
  a concrete lasso under the original fairness, recomputing the obligation
  offset when prefix events are deleted. CLI progress reduction requires the
  same source, tool, limits and fairness, unlike replay on a proposed fix.
- `replay.Recorder` assigns single-process ordinals, not distributed clock
  times. `verify/linear` checks a deterministic sequential specification.
  Only a completed response before another invocation forces real-time
  order. IDs are unique; overlapping requests can share a client. A lost
  response may mean no effect, or one effect at any point after invocation.
  The earliest remaining response bounds the next candidate. Memoize exact
  state and selected calls; never infer independence from different keys.
  The PoC's 64-bit limit becomes a variable-width mask, capped at 4096 calls
  independently of the configuration limit. Validate a successful order by
  direct replay. Failure requires exhausting alternatives. Do not claim
  correctness for executions outside the input history.
- A recorded write cannot simply be deleted: that could invalidate a later
  correct read. Binary search over observed response cuts keeps crossing
  operations pending. To remove arbitrary commands, a Go probe must instead
  reset and execute a new history. Porcupine is an independent comparison in
  `cmd/go4t/testdata/porcupine` for completed histories, not the engine:
  we also require optional effects, explicit work accounting and typed order
  replay. Differential agreement on a finite corpus is not an equivalence proof.
- `verify/mutation.Evaluate` compares distinct pinned builds under one
  protocol. A passing baseline and an exact expected failure are necessary.
  The controller test retains the independent oracle and prefix assertions
  on all eight overlays. `Coverage` searches increasing set sizes on a
  complete matrix only. Unknown cells, cutoffs and uncovered columns cannot
  certify a minimum. Coverage is relative to the declared mutations.
- The CLI executes trusted isolated model changes, not shell commands from
  plans. For survivors, `internal/discovery.Advisor` reuses a checked
  baseline bundle from [0055](0055-law-discovery-implementation.md). Only
  losses with replayed concrete witnesses are recommended. A suggestion
  neither changes the gate nor authorizes modifying the specification.

## Consequences

The Go engines and compiled CLI drivers share one set of contracts. Only
private verification drivers embed these packages. Source-level restrictions
and public examples are in [the CLI guide](../cli.md#check-recorded-calls).
Exercise the engines directly, then the CLI and the separately built
controller and differential fixtures. Do not transfer counts for simulated
histories or grouped controller observations to a running cluster.
