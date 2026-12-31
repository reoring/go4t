// Package observation finds fields separating observed pairs of histories.
// A cover on a sample is not a proof for unseen histories or future builds.
package observation

// Pair holds only facts known at the same boundary on both histories. A field
// absent from one side supplies no evidence. Do not serialize private facts.
type Pair struct {
	Left, Right map[string]bool `json:"-"`
}

// Result is ordered by total cost, number of fields, then lexical order.
// Complete certifies a minimum for the given pairs. Without Complete, Bounded
// distinguishes an interrupted search from an unexplainable pair.
type Result struct {
	Fields   []string `json:"fields,omitempty"`
	Cost     uint64   `json:"cost"`
	Complete bool     `json:"complete"`
	Bounded  bool     `json:"bounded"`
	Work     int      `json:"work"`
}
