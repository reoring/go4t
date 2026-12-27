# ADR 0030: Extract a typed Go subset

Status: Accepted

A manual model can disagree with the source. Translate typed value operations,
not tokens. Treat early returns and reassignment as control and data flow;
reject unsupported reachable code rather than guessing at effects. Type-check
the result before publishing it. Extraction is not a certificate: compare the
candidate directly to the original as in [0027](0027-verification.md).
