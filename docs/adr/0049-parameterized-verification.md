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

## Evidence from the experiments

Run `go test -count=1 -v ./cmd/go4t/testdata/population` from the module root.
The proof inputs are ordinary `.gt` files under that directory. The experiments
do not add `--population`, a new verdict, or any new trusted checker operation.

### Fixed-size receiver orbits

The one-receiver Go transition table was checked against the original `.gt`
model and its broken-fence variant: initialization, 16 safety results and
64 transitions per variant. Adjacent renamings preserve the initial state,
safety and transitions in the tested products; breaking only actor 0's fence
fails that check. Full labeled reachability projected to orbits gave exactly
the same **sets**, not merely the same sizes, as the reduced search:

| N | Labeled | Orbits | Broken labeled | Broken orbits |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 6 | 6 | 7 | 7 |
| 2 | 36 | 21 | 49 | 28 |
| 3 | 216 | 56 | 343 | 84 |
| 4 | 1,296 | 126 | 2,401 | 210 |

Both searches find a shortest broken trace of length three. At N=3 the
canonical slots `0,2,2` must be mapped back to actor IDs `0,0,0` for
`Send,Fence,Arrive`. Replaying slots as IDs misses the violation.

### Role obligations versus reachability

The role fixtures have 19 checked laws: eight each for the writer and seal
models (initialization, six roles and consequence) and three for a directional
rank check. The writer's shared obligation concerns the edge raising busy;
the seal model supplies a state invariant `multiple => started`. Removing
pair exclusion breaks the writer's foreign obligation. Removing the other
writer's busy implication breaks left preservation. Ten one-at-a-time
mutation controls each failed the intended law. In each directed rank mutant,
omitting the endangered orientation let the wrong model pass the remaining
laws. The rank control checks a relation on earlier/later positions; the
separate directed lifting model below checks both orders.

The Go driver executes actual exports of the `.gt` transitions. BFS and
replay on the original and mutated models distinguish three failures:

| Mutated property | First N tested with a violation | Shortest concrete prefix |
| --- | ---: | --- |
| A writer implies busy | 2 | `Acquire@0 Release@0 Acquire@1 RetryRelease@0` |
| At most one writer | 3 | `Acquire@0 Release@0 Acquire@1 RetryRelease@0 Acquire@2` |
| No two active workers after sealing | 3 | `Activate@0 Activate@1 Seal@2` |

The stale-release mutant still passed exhaustive exclusion at N=2 (10
states). In the seal mutant, an idle third party changes only the shared
gate. The third-party law reduced to false versus true even though the
bounded law diagnostic found no witness. BFS supplied a real path. No claim
about an untested N follows from these finite results.

### Structural writer proof

`writer/preservation.gt` proves by structural descent that a writer-free
suffix cannot change while busy (`busyStutter`), then checks the absorption
equation `valid(before) && holds(after) == valid(before)` for an arbitrary
position. The prefix writer case needs **both** busy and exclusion in the
pre-state. The proof uses the actual transition, not the result of a finite
enumeration. `writer/history.gt` connects the following claims:

- `focus` covers every prefix, actor and suffix. `initialSlots`, `advanceSlots`
  and `runSlots` compare list spines, not machine-integer lengths.
- `writerNeedsBusy` and `excludeTwo` rule out a writer with a clear shared bit
  and two writers at any distinct positions, even separated by other entries.
- `historySafety` decreases the history **first**. The explicit self-rewrite
  can therefore change the later population and shared-state arguments. The
  one-step absorption equation collapses the resulting conjunction.
- `lastIncluded` connects the prefix monitor to `run`, which never consults
  safety. `populationSafety` proves both from an all-idle list of arbitrary
  shape. This includes empty lists and out-of-range no-ops as well as every
  positive finite size and every valid schedule.

The checked consumer in `history_test.go` rejects a provable initialization-only
substitute and a sampled substitute. Other controls remove a premise, remove
the preservation rewrite, admit a stale release, check only adjacent workers
or always update the head. This is subject binding for a **fixed** model,
not an independent validator for arbitrary generated model definitions.

### Directed pairs through arbitrary histories

In `directed/`, `edge(Sealed, Source, Sink)` is false while the reversed
edge is true. `row` checks both orientations for each distinct position.
`actorLeft`, `actorRight` and `thirdParty` lift through rows, suffixes and
the prefix of the selected position to `preserve`. `historySafety` applies
this theorem to the tail at the updated gate and population, and
`populationSafety` discharges initialization with `initialPairs`. No
permutation or finite enumeration is used. Changing the gate update for
`Produce`, `Consume` or `Seal` breaks `actorLeft`, `actorRight` or
`thirdPartySeal`, respectively. The third change affects neither endpoint.

These are two hand-constructed structural proofs, not a theorem about every
transition template. In particular the writer proof exploits a writer-free
suffix while the directed proof explicitly composes ordered role lemmas.
The reusable history argument only needs one-step preservation and a
well-founded action list. A future generator must still bind the requested
relation, actual scheduler, helper dependencies and scope before reporting
any general result.
