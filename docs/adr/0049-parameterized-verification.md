# ADR 0049: Separate population lifting from finite symmetry reduction

Status: Proposed; experiments against v0.8.0, not a CLI contract.

**No finite-instance exploration justifies an all-populations verdict.**
In addition to checking initialization, preservation and the user's exact
safety property, require machine-checked coverage of every finite population
and every actor position. A generator's decision to generalize is not evidence.

## Question and scope

[0048](0048-compositional-verification.md) proves fixed components. Its three
receivers still needed 285,111 diagnostic pair visits. Can a single local
transition describe any fixed positive number of identical actors, without
adding a rule of logic? Each event reads and updates one participant and
explicit shared state only. No IDs, implicit scans, dynamic membership,
quorums, liveness or fairness. Different positions may contain equal values.

For universal invariants of arity k and an action involving r actors, k+r
bounds the roles in a **preservation obligation**, not the population size
needed to find a reachable bug. Here k <= 2 and r = 1. Check shared, own,
foreign, ordered pair left, pair right and third-party preservation separately.
Use all relevant pre-state facts simultaneously; never assume a postcondition.
Check side conditions, initialization and the consequence separately. Symmetry
of participant renaming does not imply symmetry of a binary predicate.

## Experiment contract

All work is under `cmd/go4t/testdata/population/`. No compiler, solver,
checker or fuel changes. Use plain checked `law` proofs, no sampling. Keep
finite controls and structural theorems independent. These are experiments,
not permission to report a general `all_finite` verdict.

- A: `symmetry_test.go` compares labeled BFS and multiset representatives for
  homogeneous copies of the v0.7 delivery receiver. Require equality of the
  reachable orbit sets at small N (216 labeled states vs 56 orbits at N=3),
  shortest paths with actor identity restored and concretely replayed, and
  rejection of a non-equivariant mutation. Do not depend on B or C.
- B: `writer/roles.gt`, `roles_test.go` and `roles/` probe finite role laws
  and mutation controls. `writer/model.gt` is the shared source of truth for
  Idle, Writer, Retired and the global busy bit. Acquire succeeds only from
  Idle when free, release retires the writer, retries do nothing. A stale
  retired retry clearing busy must expose the auxiliary failure at N=2 and
  mutual exclusion at N=3. Separately test sealing by an idle third party
  after two activations, and distinguish left and right for a directed pair.
- C1/C2: `writer/preservation.gt` proves the writer invariant over arbitrary
  worker lists and positions. `Here` acts on the head, `Next` recursively
  descends through the unchanged prefix, rebuilding it in order. The suffix
  stays unchanged. Exhausting the list stutters. This structural encoding of
  prefix/actor/suffix avoids a numeric index or an assumed permutation.
  `allLocal` is busy or no writer; `allPairs` excludes a writer at any later
  position for every head writer. Prove both together, not in isolation.
- C2 directed control: `directed/` independently tests lifting a genuinely
  ordered pair relation over arbitrary lists, including changes to shared
  state by a third actor. A symmetric exclusion example alone cannot test it.
- C3 and integration: `writer/history.gt` and parent tests compose checked
  preservation with all-idle initialization and arbitrary finite histories
  of independently chosen positions. Exercise equal workers, position changes,
  both ends and an interior update. Challenge the bridge with changed steps,
  missing premises/lemmas, and a provable but wrong target. Distinguish rejection
  by the ordinary checker from rejection by the experiment's subject binding.

The fixed-N path can be useful even if lifting fails. Conversely the proof
must not need the BFS. Failure to close a proof is not a reachable counterexample.
Record actual results, including any unclosed obligations, before choosing a
production representation.
