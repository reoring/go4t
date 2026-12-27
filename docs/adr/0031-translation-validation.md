# ADR 0031: Validate concrete Go translations

Status: Accepted

Reusing extraction to validate itself hides common errors. Instead inspect the
actual generated Go wrapper and its reachable callees independently. Translate
only supported total operations to SMT-LIB. Use signed bit-vector comparisons
and 64-bit wrapping arithmetic. Invoke Z3 as an optional executable; no solver
is needed to check laws or run finite verification. Refuse unsupported shapes;
solver failure and unconfirmed models are inconclusive. See [0027](0027-verification.md).

With Z3 4.13.4, `TestVerificationSMT` proved the scalar early-return
refactoring. Removing `x + 1 > x` produced a replayed difference at
`x = 9223372036854775807` with the guard enabled.
