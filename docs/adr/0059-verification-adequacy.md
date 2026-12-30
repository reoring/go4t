# ADR 0059: Reproducible execution and verification adequacy

Status: Implemented

## Context

[0057](0057-counterexample-verification.md) can identify the first impossible
response, reduce a reproducible violation and show which changes survive a
mutation plan. It cannot infer from a successful safety check that the subject
of an implication ever occurred. Similarly, the shortest contradictory
observation need not be a sequence that reproduces the bug. A balance of 80
alone contradicts the [reservation specification](../../examples/counterexamples/reservation/reservation.gt),
but reproducing the double debit requires earlier actions.

## Decisions

- **Conflict evidence.** Keep invocations fixed. To relax a response, forget
  its deadline and result so that the operation can be omitted or take effect
  once after invocation. Removing a write outright can fabricate an impossible
  read. Relaxations are monotone: a legal order after one relaxation remains
  legal when further constraints are removed. Retain such an order for each
  necessary ID. A checker must reproduce the original and relaxed conflicts,
  then replay every necessity order. This certifies inclusion minimality,
  not minimum cardinality. Never authorize a certificate on a cutoff.
- **Decision replay.** `verify/decision` records typed draws and stable ordered
  alternatives, not observations. A run owns its tape. Check every site,
  kind, shape, value and the end of input. A change of subject is a retest,
  not reproduction. A stale decision, a changed result and an unfinished
  trial are distinct. Input artifacts can contain sensitive data. A digest
  identifies bytes but does not authenticate a producer.
- **Execution.** `verify/simulation` schedules explicit, cooperative actions
  against a virtual clock. Idle, explicit and bounded advancement are distinct
  protocols. The scheduler owns time, the ready set and in-flight messages;
  the actor owns volatile and durable state. Discarding a wait or restarting
  a client cannot undo a delivery. Replay runs fresh callbacks. Enumerating
  resettable choices varies only those boundaries: replacing the Go scheduler
  or intercepting arbitrary IO would require a different runtime contract.
- **Properties.** Use opt-in predicates rather than weakening `law` or
  `sample(N)` ([0007](0007-sampled-laws.md)). A typed codec and a first-class
  input permit shrinking a value before encoding and replaying a new witness.
  Keep signed zero and NaN payloads. Rejecting every trial is not a pass.
  No trial result is available as a lemma.
- **Reachability.** Share the transition alphabet, guards and credited edges
  of [0050](0050-temporal-verification.md). Site predicates observe but do not
  filter traversal. Collect all sites in one search, including taken self-loops.
  An inactive required `always` is vacuous; make an optional guard explicit.
  A concrete witness survives truncation but no missing sample establishes
  unreachability. Keep graph closure distinct from satisfaction of its sites.
  Preserve [0051](0051-trace-conformance.md)'s distinction between mapping an
  edge and actually observing it.
- **Mutation diagnostics.** Require comparable paired evidence for reach,
  the immediate change, propagation, observation and detection. No combining
  unrelated hits. Infer nothing about hidden external effects from a model
  observation. On missing evidence return unknown. In combined analysis,
  [law discovery](0055-law-discovery-implementation.md) runs only on an
  observed distinction the requirements missed. Never promote a suggestion
  to a requirement or modify the gate outcome.

## Consequences

The private verification module contains the engines, not ordinary generated
applications. No new proof rule or external dependency is needed. Completed
samples and individual schedules are `TESTED`; closed graph evidence concerns
only the declared transition system. Strict reproduction requires the same
model, tool and protocol. See [CLI examples](../cli.md#check-activation).
