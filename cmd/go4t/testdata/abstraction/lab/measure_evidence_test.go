package lab

import (
	"encoding/json"
	"testing"
)

// Stream records through the real JSON encoder without retaining a pair table.
type measureBytes int

func (n *measureBytes) Write(p []byte) (int, error) {
	*n += measureBytes(len(p))
	return len(p), nil
}

// Compare observations along the word. Different target IDs are not evidence.
func measureSeparates(g Graph, a, b int, word []int) bool {
	for g.Labels[a] == g.Labels[b] {
		if len(word) == 0 {
			return false
		}
		x, y := g.Edges[a][word[0]], g.Edges[b][word[0]]
		if (x.To < 0) != (y.To < 0) || x.Output != y.Output || x.Taken != y.Taken {
			return true
		}
		if x.To < 0 {
			return false
		}
		a, b, word = x.To, y.To, word[1:]
	}
	return true
}

func measureEvidence(t *testing.T, name string, profile Profile) {
	s, _ := finalizer(profile)
	p := refine(s.Graph())
	tests := basis(p.Q)
	if err := checkExact(s, p); err != nil {
		t.Fatal(err)
	}
	if err := checkBasis(p.Q, tests); err != nil {
		t.Fatal(err)
	}
	var written measureBytes
	enc := json.NewEncoder(&written)
	size := func(v any) int {
		before := written
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
		return int(written - before)
	}
	mapping, graph, dag := size(p.Class), size(p.Q), size(tests)

	// Alternative certificate: one event-index word per unordered pair in
	// (hi,lo) order. No pointers back into the DAG. [] tests the initial label.
	words := make([][]int, len(tests))
	for i, test := range tests {
		word := []int{}
		for test.Kind == Pre {
			word = append(word, test.Event)
			test = tests[test.Child]
		}
		if test.Kind != StateIs {
			word = append(word, test.Event)
		}
		words[i] = word
	}
	var pairs, empty, pairBytes int
	for hi := range p.Q.Labels {
	pair:
		for lo := range hi {
			for i, word := range words {
				if measureSeparates(p.Q, lo, hi, word) {
					pairBytes += size(&words[i])
					pairs++
					if len(word) == 0 {
						empty++
					}
					continue pair
				}
			}
			t.Fatalf("%s: no replayable word for quotient pair (%d,%d)", name, lo, hi)
		}
	}
	n := len(p.Q.Labels)
	t.Logf("J %s states=%d->%d edges=%d->%d DAG nodes=%d pairs=%d (empty=%d); JSON bytes incl LF: map=%d quotient=%d DAG=%d words=%d; map+quotient with DAG=%d or with words=%d (first separating DAG word replayed per hi,lo; event-index arrays, []=label difference)",
		name, s.States, n, s.States*len(s.Events), n*len(p.Q.Events), len(tests), pairs, empty, mapping, graph, dag, pairBytes, mapping+graph+dag, mapping+graph+pairBytes)
}
