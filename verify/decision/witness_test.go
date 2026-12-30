package decision

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
)

func TestChoiceWireRejectsMissingAndInvalidData(t *testing.T) {
	var c Choice
	for _, raw := range []string{`{"site":"n","kind":"bits","width":64}`, `{"site":"n","kind":"bits","width":64,"value":null}`, `{"site":"n","kind":"bits","width":64,"value":"18446744073709551616"}`} {
		if err := json.Unmarshal([]byte(raw), &c); err == nil {
			t.Fatalf("missing or malformed value accepted: %s", raw)
		}
	}
	tape := Generate(17, nil)
	if n, err := tape.Input("n", "Int", 64, func() uint64 { return math.MaxUint64 }); err != nil || n != math.MaxUint64 {
		t.Fatal(n, err)
	}
	data, err := json.Marshal(tape.Entries())
	if err != nil {
		t.Fatal(err)
	}
	var entries []Choice
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	strict := Strict(entries)
	if n, err := strict.Input("n", "Int", 64, nil); err != nil || n != math.MaxUint64 || strict.Finish() != nil {
		t.Fatal(n, err)
	}
	if _, err := strict.Choose("more", []string{"unavailable"}); !errors.Is(err, ErrDrift) {
		t.Fatal("unexpected choice accepted")
	}
}

func TestCandidateIdentityAboveEight(t *testing.T) {
	ready := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}
	for _, bad := range []string{"", "a"} {
		if _, err := Generate(0, nil).Choose("next", append(ready, bad)); !errors.Is(err, ErrDrift) {
			t.Fatalf("ambiguous ID %q accepted", bad)
		}
	}
	if _, err := Generate(0, nil).Select("next", ready, func() int { return -1 }); !errors.Is(err, ErrDrift) {
		t.Fatal("negative index accepted")
	}
}
