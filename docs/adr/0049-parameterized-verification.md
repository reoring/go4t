# ADR 0049: Separate population lifting from finite symmetry reduction

Status: Implemented in `a42f5c7a66` for v0.9.0 after the v0.8.0 experiments below.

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

## Release verification

On Go 1.22.12 and 1.27.5 the CLI emitted 23 laws per model and the ordinary
`go4t check` accepted each proof bundle. These results use the generated
template, not the hand-authored proofs in the experiments above.

| Model | Automatic candidates tried | Retained schema |
| --- | ---: | --- |
| Writers | 27 | `a.Writer => g` |
| Delivery | 24 | `a.closed && a.pending => a.invalidated` |
| Sealing | 27 | `a && b => g.multiple` |
| Directed | 0 | None needed |

The fixed-size explorer visited 216 labeled states or 56 representatives
for three receivers, and 3,003 representatives for ten. These counts are
not inputs to the universal proof. See the [CLI tests](../../cmd/go4t/population_test.go)
for the stale-release and third-party counterexamples, concrete replay,
effect checks on self-loops and diagnostic limits.

## Implementation contract

`prove --population NAME` is the only universal path. `explore --population
NAME --size N [--symmetry auto]` explores one fixed population (1..1024).
Do not infer uniform safety from a finite graph or failure to find a witness.
The shared model signature enforces permutation equivariance by construction:
identical initial workers, one shared value, the same pure rule for each
actor, no IDs or sizes, and all ordered distinct pairs checked. Preserve the
concrete positions through canonicalization and replay on the labeled model.
A failed unbounded proof can trigger a diagnostic search at N=3 only. Its
failure trace has fixed scope; its successful exhaustion cannot upgrade the
proof. Explicit `--replay` requires the original population name, size and
alphabet, but can test a corrected model. Each actor index is mandatory.
In the executable model an absent pair predicate is represented by nil to
avoid scanning pairs when unnecessary. Other absent predicates are true.

One import-free package, one plan in standalone line comments in one file:
`//go4t:population NAME`, `//go4t:shared G`, `//go4t:participant W`,
`//go4t:transition step` and at least one of `//go4t:global P` (G),
`//go4t:local P` (G,W), `//go4t:pair P` (G,W,W), `//go4t:effect P` (G,W,Event).
Clauses occur once, each predicate returns Bool. `initialShared() G`,
`initialWorker() W`, transition `(G,W,Event) (G,W)`; public pure monomorphic
functions. G,W are Bool, flat Bool records or nullary enums, Event a nullary
enum. Reject imports, externs, samples, unsupported dependencies, shadowing
of List/Nil/Cons and generated prefixes Pop9 and _pop9. Names resolve in the
entry package. No new syntax or trusted inference rules.

The canonical basis in `internal/population` adapts the exact resolved
functions to a fixed structural semantics and role statements. The step
adapter matches every event constructor in one arm and invokes the original
function unchanged. This keeps a symbolic step neutral until structural
proofs bind the entire result tuple; projecting expanded step bodies at every
rewrite can exceed existing normalization fuel. A retained
helper strengthens, never replaces, its arity's predicate. `_pop9Row` checks
the head and its relation to every other position in both directions;
`_pop9All` checks the entire list. `_pop9Advance` updates exactly one
position, with out-of-range no-op. `_pop9History` checks every prefix,
including the final state, and every actual effect. `_pop9Safety(shape
List[Pop9W], todo List[Pop9Action])` must prove `_pop9History(todo,
_pop9Idle(shape), _pop9G0())` unconditionally. Validate the frozen model,
statement shapes and full checked certificate before any universal verdict.
The generated package must pass standalone `go4t check`. Neither finite
candidate search nor finite counterexample search may certify the result.

Ownership and handoffs, all Go code 1.22 compatible:

- `internal/population/load.go`: `Load(req Request) (*System,error)` owns typed resolution, eligible roots and source identity. No ambient premises.
- `internal/population/driver.go`: `execute(ctx context.Context,s *System,op Operation,timeout time.Duration) (Diagnostic,error)` owns ordinal Go mirrors and driver transport. Use existing private module and export metadata. Only source-validated functions enter generated commands.
- `verify/population/search.go`: `Explore(m Model, q Search) Result` owns labeled/quotient BFS and concrete replay. Limits and identity are never inferred from the trace.
- `verify/population/select.go`: `Select(m Model, pool []Helper, limit uint64) Selection`; `internal/population/pool.go`: `pool(s *System,auto bool) ([]engine.Helper,error)` own fixed role selection, stable schema ordering and aggregate cap. Explicit CLI candidates precede templates. Select simultaneously with user safety, discard whole schemas, check effects, account role visits. The maximum arity bound is not a reachability bound.
- `internal/population/finite.go`: `planRoles(s *System,selected []engine.Helper) (string,int,error)` returns complete typed and checked `statements` with proof tactics specialized if needed, and branches. No modification of the statements themselves.
- `internal/population/lifting.gt.tmpl` supplies model-independent structural lemmas and the history theorem, appended after the finite laws. No package header, no ambient assumptions. Proofs can use checked role lemmas and structural self-rewrites.
- `internal/population/validate.go`: `validate(s *System, selected []engine.Helper, source string) (Certificate,error)` owns independent binding, exact-byte rechecking and closed proof dependencies. No trust in renderer-selected goals, no unchecked rewrite or `sample`. Use ErrBound for exhaustion.
- The orchestrator alone decides success, selects checked artifacts and diagnoses failures. The existing CLI owns snapshot recheck and publication. Tests compare labeled and reduced searches, exercise stale retries, third-party interference, ordered endpoints and challenge weakened proof artifacts. Fixtures: `cmd/go4t/testdata/populations/`.
