# ADR 0028: Finite domains

Status: Accepted

A fixed sample can miss a single Boolean combination. Enumerate the Cartesian
product of the candidate's value inputs instead, using declared mirror
constructors and explicit integer and string domains. Compare fields by name,
not by layout or formatting. Count executions, not a potentially overflowing
product. The first mismatch is a witness; an unfinished run is not success.
See [0027](0027-verification.md) for ownership and result contracts.
