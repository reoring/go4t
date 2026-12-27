# ADR 0032: Observations, traces and cost

Status: Accepted

Equal final results alone permit deleting required observations; equal full
traces forbid useful optimizations. Model the externally significant subsequence
and the cost of the full plan separately. Require equal results, preserved
checkpoints and effects, nonincreasing calls and strict savings in the stated
stable case. These laws concern the plan: measure actual client calls separately.
Projection and transition laws do not imply fresh observations. See [0027](0027-verification.md).

In the [instrumented example](../../examples/verified-refinement/execute_test.go),
the stable denial, revocation and success paths used 2, 4 and 5 client calls
instead of 3, 5 and 6. Without a stability guarantee both plans kept both
reads, even when the observed versions happened to agree.
