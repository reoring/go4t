# ADR 0061: Guided verification and observation sufficiency

Status: Implemented

## Context

[0059](0059-verification-adequacy.md) can reproduce one failed predicate,
check whether a guard was exercised, and identify the first distinction a
mutation exposed. An active guard may still ignore the past. The
[publication example](../../examples/guided/publication/model.gt) can jump
straight to Live. Its state invariant holds for all three values of the
state type. It therefore misses all twelve single-destination changes.

Exploration and verification have different goals. In a 32-seed development
experiment on a small queue, retaining useful inputs raised the number of
trials with an overflow from 12 to 174 of 6,144, but the number of seeds
finding it rose only from 10 to 14. Descendants of a failing input are
correlated. Neither a high hit count nor a small retained set is a proof.

## Decision

- **Choose inputs without moving the oracle.** A guide records first target
  hits and signed extrema. Keep regression evidence separate from bounded
  rotating exploration inputs. Remeasure imported inputs. A typed mutation
  must survive decoding; branching a ready set regenerates its suffix.
  Replay only the resulting *new* tape and measure the implementation again.
  Do not change the meaning of existing `test`, `sample(N)` or a single
  recorded schedule. No solver or learner is required.
- **Report findings separately from completion.** Checks in a campaign use
  the same input. Each full FailureID counts once in that trial. A different
  failure during reduction can become a separate, confirmed finding but
  cannot replace the original. Confirmations, trial count, class cap and
  reduction work have distinct meanings. Preserve confirmed originals on
  cooperative interruption. Invalid evidence, execution errors and all
  rejected inputs are not passing tests. A whole process killed by a hard
  deadline may leave no recoverable evidence.
- **Cache a concrete prefix, never an abstract row.** `replay.Refine` keeps
  opt-in, multi-use adapter snapshots at completed command boundaries. The
  adapter is responsible for durable, volatile and in-flight state, including
  the clock when relevant. Every reported distinction must also reproduce
  on fresh reset paths through the original comparison boundary. Both
  outcomes can be wrong, even with identical diagnostic labels. A restoration
  discrepancy is not a product failure. No split is inconclusive; snapshots
  are never an exhaustive abstraction of arbitrary Go executions.
- **Separate domain, transition and history claims.** An invariant true on
  the complete type domain may follow from good type design. Treat it as a
  diagnostic. Single-edge sensitivity concerns the specified changes only.
  A history monitor checks the transition against prior memory before
  updating it. Search the product including the path judgement, not just the
  current state. Different judgements at one state witness insufficient
  information. Uncertain pasts cannot establish universal safety.
- **Price distinctions, not causes.** Both snapshot contrasts and historical
  collisions use the same separating-set computation. Require a known fact
  on both sides of a pair. Enumerate inclusion-minimal alternatives; with
  nonnegative costs a strict superset cannot lower total cost and loses the
  cardinality tie. Do not certify a partial frontier. A minimum covers only
  the given contrasts. Neither these suggestions nor guided probes change
  an existing mutation decision or authorize removing a read.

## Consequences

The Go adapters and generated model drivers share verification-only code,
not a new proof rule, runtime service or application dependency. Compiled
history and domain analysis are finite; snapshots are scoped to an explicitly
resettable fixture. Budgeted searches can miss a distinction. Results and
input witnesses are sensitive local artifacts. Inputs that affect identity
must be fixed independently of the output. See [commands and examples](../cli.md#check-history).
