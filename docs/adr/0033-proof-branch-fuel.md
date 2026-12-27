# ADR 0033: Bound individual proof paths as well as total work

Status: Accepted

## Context

In the lifecycle example, proving a transition invariant by splitting fifteen
constructors took 22,126 normalization and traversal steps. Charging every
sibling against one 10,000-step pool stopped the proof in the first few cases.
Increasing the limit on every recursive descent risks deeper stacks. Splitting
the law into unrelated lemmas would lose the exhaustive check when adding an
event.

## Decision and consequences

Keep the 10,000-step limit on each path including its ancestors. At a proof
`if` or `match`, let the next arm recover at most the work spent since that
split. Charge each recovered step against a nonrenewable 90,000-step reserve
shared by the entire proof. Thus nested cases cannot multiply the bound. A
nonbranching normalization, counterexample candidate and precondition retain
the old budget. No reduction, equality, taint, recursion or success rule changed.
Exhaustion still fails the law. This is a resource-accounting change to the
original plan in [0027](0027-verification.md), not a solver in the checker.
