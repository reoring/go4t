package induction_test

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify/induction"
)

type delivery [4]bool

func deliveryModel(t *testing.T, explicit []string, automatic bool) induction.Model[delivery, int] {
	t.Helper()
	const (
		closed = iota
		pending
		invalidated
		visible
	)
	fields := []string{"closed", "pending", "invalidated", "visible"}
	m := induction.Model[delivery, int]{
		Width:      len(fields),
		Target:     "safe",
		Events:     []int{0, 1, 2, 3},
		EventNames: []string{"Send", "Fence", "Arrive", "Reopen"},
		Initial:    func() delivery { return delivery{} },
		MakeState:  func(bits []bool) delivery { return delivery(bits) },
		Describe: func(s delivery) induction.State {
			return induction.State{"closed": s[closed], "pending": s[pending], "invalidated": s[invalidated], "visible": s[visible]}
		},
		Safe: func(s delivery) bool { return !s[closed] || !s[visible] },
		Step: func(s delivery, e int) delivery {
			switch e {
			case 0:
				if !s[closed] {
					s[pending], s[invalidated] = true, false
				}
			case 1:
				s[closed], s[invalidated], s[visible] = true, s[pending], false
			case 2:
				if s[pending] {
					s[pending], s[invalidated], s[visible] = false, false, !s[invalidated]
				}
			case 3:
				if !s[pending] {
					s[closed] = false
				}
			}
			return s
		},
	}
	pool, err := induction.Pool(explicit, fields, automatic)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range pool {
		m.IDs = append(m.IDs, c.ID)
		var predicate func(delivery) bool
		switch {
		case c.Function == "pendingIsFenced":
			predicate = func(s delivery) bool { return !s[closed] || !s[pending] || s[invalidated] }
		case len(c.If) == 1:
			a, b := slices.Index(fields, c.If[0]), slices.Index(fields, c.Then)
			predicate = func(s delivery) bool { return !s[a] || s[b] }
		case len(c.If) == 2:
			a, b, d := slices.Index(fields, c.If[0]), slices.Index(fields, c.If[1]), slices.Index(fields, c.Then)
			predicate = func(s delivery) bool { return !s[a] || !s[b] || s[d] }
		default:
			t.Fatalf("unrecognized candidate: %+v", c)
		}
		m.Predicates = append(m.Predicates, predicate)
	}
	return m
}

func checkPartition(t *testing.T, ids []string, r induction.Selection) {
	t.Helper()
	if r.Bound != "" || r.Problem != "" {
		t.Fatalf("incomplete search: %+v", r)
	}
	kept, dropped := r.Kept, r.Dropped
	for _, id := range ids {
		if len(kept) > 0 && kept[0] == id {
			kept = kept[1:]
			continue
		}
		if len(dropped) == 0 || dropped[0].ID != id || dropped[0].Reason == "" {
			t.Fatalf("missing or misordered %q: %+v", id, r)
		}
		dropped = dropped[1:]
	}
	if len(kept) != 0 || len(dropped) != 0 {
		t.Fatalf("extra candidates: %+v", r)
	}
}

func TestDeliveryStrengthening(t *testing.T) {
	for _, tc := range []struct {
		explicit  []string
		automatic bool
		want      string
	}{
		{nil, true, "closed && pending => invalidated"},
		{[]string{"pendingIsFenced"}, false, "pendingIsFenced"},
		{[]string{"pendingIsFenced"}, true, "pendingIsFenced"},
	} {
		m := deliveryModel(t, tc.explicit, tc.automatic)
		r := induction.Select(m, induction.MaxPairs)
		checkPartition(t, m.IDs, r)
		if r.Initial != nil || r.Witness != nil || !slices.Equal(r.Kept, []string{tc.want}) {
			t.Fatalf("want just %q: %+v", tc.want, r)
		}
		for _, d := range r.Dropped {
			if d.ID == "invalidated => pending" && (d.Reason != "redundant" || d.Witness != nil) {
				t.Fatalf("a valid but unnecessary helper was reported as refuted: %+v", d)
			}
		}
	}
}

func TestDeliveryNoStrengthening(t *testing.T) {
	m := deliveryModel(t, nil, false)
	// Row 1100, third event: 12*4+3 visits and one confirmation.
	if r := induction.Select(m, 51); r.Bound == "" || r.Pairs != 51 || r.Witness != nil {
		t.Fatalf("unconfirmed witness: %+v", r)
	}
	r := induction.Select(m, 52)
	checkPartition(t, m.IDs, r)
	want := &induction.StepWitness{
		Before: induction.State{"closed": true, "pending": true, "invalidated": false, "visible": false},
		Event:  "Arrive",
		After:  induction.State{"closed": true, "pending": false, "invalidated": false, "visible": true},
		Failed: "safe",
	}
	if r.Pairs != 52 || r.Initial != nil || !reflect.DeepEqual(r.Witness, want) {
		t.Fatalf("wrong one-step witness: %+v (pairs %d)", r.Witness, r.Pairs)
	}
}

func TestUnsafeInitialIsNotAStep(t *testing.T) {
	m := deliveryModel(t, nil, true)
	m.Initial = func() delivery { return delivery{true, false, false, true} }
	r := induction.Select(m, 0)
	checkPartition(t, m.IDs, r)
	if !maps.Equal(r.Initial, m.Describe(m.Initial())) || r.Witness != nil || r.Rounds != 0 || r.Pairs != 0 || len(r.Dropped) == 0 {
		t.Fatalf("wrong initial violation: %+v", r)
	}
	for _, d := range r.Dropped {
		if d.Reason != "false initially" || d.Round != 0 || d.Witness != nil {
			t.Fatalf("unexpected step evidence: %+v", d)
		}
	}
}
