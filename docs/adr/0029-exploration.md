# ADR 0029: Reachable states

Status: Accepted

A universally quantified transition law can include unreachable states and
does not give a path. Explore from `initial` with generated `step`, a closed
`Event` alphabet and a Boolean invariant. Breadth-first order trades memory for
a shortest witness, with deterministic ties. Check the initial state too.
Only a closed visited set proves exhaustion. Keep induction as a separate law.
See [0027](0027-verification.md) for ownership and result contracts.
