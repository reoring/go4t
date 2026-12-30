package linear

import (
	"context"
	"maps"
	"math"
	"slices"
	"testing"
)

// Given fully observed calls, compute which responses a proposed order can
// support. Use a concrete counter and pairwise precedence, not the model,
// search, prefix or replay implementation. Optional effects still have times.
func supportedResponses(all []call, order []uint64) int {
	seen, supported, value := 0, 0, 0
	for _, id := range order {
		i := slices.IndexFunc(all, func(c call) bool { return c.ID == id })
		if i < 0 || seen&(1<<i) != 0 {
			return -1
		}
		c := all[i]
		reply := 0
		switch c.Input {
		case "inc":
			value++
		case "clear":
			value = 0
		case "get":
			reply = value
		}
		match := reply == *c.Output
		for j, prior := range all {
			if seen&(1<<j) != 0 && *c.Return < prior.Invoke {
				match = false
			}
		}
		if match {
			supported |= 1 << i
		}
		seen |= 1 << i
	}
	return supported
}

func responseOracle(all []call) []bool {
	legal := make([]bool, 1<<len(all))
	legal[0] = true
	order := make([]uint64, 0, len(all))
	var enumerate func()
	enumerate = func() {
		mask := supportedResponses(all, order)
		for subset := mask; subset != 0; subset = (subset - 1) & mask {
			legal[subset] = true
		}
		for _, c := range all {
			if !slices.Contains(order, c.ID) {
				order = append(order, c.ID)
				enumerate()
				order = order[:len(order)-1]
			}
		}
	}
	enumerate()
	return legal
}

func TestConflictCoreOrderedSubsets(t *testing.T) {
	ctx, m, limits := context.Background(), register(), Limits{128}
	variants := []struct {
		op    string
		reply int
	}{{"get", 0}, {"get", 1}, {"get", 2}, {"inc", 0}, {"inc", 1}, {"clear", 0}}
	for _, end := range [][3]uint64{{2, 4, 6}, {4, 6, 7}, {8, 7, 6}} {
		for _, a := range variants {
			for _, b := range variants {
				for _, d := range variants {
					all := [3]call{
						completed(41, 3, end[1], b.op, b.reply),
						completed(77, 5, end[2], d.op, d.reply),
						completed(math.MaxUint64, 1, end[0], a.op, a.reply),
					}
					legal := responseOracle(all[:])
					for mask, possible := range legal {
						h := all
						for i := range h {
							if mask&(1<<i) == 0 {
								h[i].Return, h[i].Output = nil, nil
							}
						}
						c := ConflictCore(ctx, m, h[:], limits)
						if possible {
							support := supportedResponses(all[:], c.Order)
							if c.Outcome != Linearizable || support < 0 || mask&^support != 0 || c.Minimal || len(c.Required)+len(c.Necessity) != 0 {
								t.Fatalf("legal %v %v %v ends=%v mask=%03b: %+v", a, b, d, end, mask, c)
							}
							continue
						}
						if err := ValidateCore(ctx, m, h[:], c, limits); err != nil {
							t.Fatalf("%v %v %v ends=%v mask=%03b: %+v: %v", a, b, d, end, mask, c, err)
						}
						required := 0
						for i, call := range all {
							if slices.Contains(c.Required, call.ID) {
								required |= 1 << i
							}
						}
						if required&^mask != 0 || legal[required] || c.Work > limits.Configs {
							t.Fatalf("not a conflicting subset of %03b: %+v", mask, c)
						}
						for i, call := range all {
							if required&(1<<i) == 0 {
								continue
							}
							rest := required &^ (1 << i)
							support := supportedResponses(all[:], c.Necessity[call.ID])
							if !legal[rest] || support < 0 || rest&^support != 0 {
								t.Fatalf("relaxing %d: invalid witness %+v", call.ID, c)
							}
						}
					}
				}
			}
		}
	}
}

func requireCore(t *testing.T, h []call, ids ...uint64) Core {
	t.Helper()
	ctx, m, limits := context.Background(), register(), Limits{4096}
	before := slices.Clone(h)
	c := ConflictCore(ctx, m, h, limits)
	if !slices.Equal(c.Required, ids) || c.Work <= 0 || c.Work > limits.Configs {
		t.Fatalf("want IDs %v: %+v", ids, c)
	}
	if err := ValidateCore(ctx, m, h, c, limits); err != nil {
		t.Fatalf("%+v: %v", c, err)
	}
	if !slices.Equal(h, before) {
		t.Fatal("extraction or validation changed the observation")
	}
	return c
}

func TestConflictCoreFortyToTwo(t *testing.T) {
	h := make([]call, 40)
	for i := range h {
		op, reply := "get", 0
		if i == 6 {
			op = "inc"
		} else if i > 7 {
			reply = 1
		}
		h[i] = completed(uint64(101+i), uint64(2*i+1), uint64(2*i+2), op, reply)
	}
	requireCore(t, h, 107, 108)
}

func TestConflictCoreCrossingEffects(t *testing.T) {
	h := []call{completed(7, 1, 8, "inc", 0), completed(91, 2, 3, "get", 0), completed(42, 4, 5, "get", 1), completed(21, 6, 7, "get", 0)}
	for _, pending := range []bool{false, true} {
		if pending {
			h[0].Return, h[0].Output = nil, nil
		}
		legal := ConflictCore(context.Background(), register(), h[:3], Limits{32})
		if legal.Outcome != Linearizable || !slices.Equal(legal.Order, []uint64{91, 7, 42}) {
			t.Fatalf("increment must take effect between reads: %+v", legal)
		}
		c := requireCore(t, h, 42, 21)
		if !slices.Contains(c.Necessity[21], uint64(7)) {
			t.Fatal("witness lost the crossing increment")
		}
	}
}

func TestValidateCoreIndependentSingleton(t *testing.T) {
	// The earlier conflict is a pair. A later impossible reply is another,
	// smaller core. Validation must not depend on the extraction path.
	h := []call{completed(50, 1, 2, "inc", 0), completed(30, 3, 4, "get", 0), completed(10, 5, 6, "get", 2)}
	requireCore(t, h, 50, 30)
	single := requireCore(t, h[2:], 10)
	if err := ValidateCore(context.Background(), register(), h, single, Limits{64}); err != nil {
		t.Fatalf("independent singleton rejected: %v", err)
	}
	single.Necessity[10] = nil
	if ValidateCore(context.Background(), register(), h, single, Limits{64}) == nil {
		t.Fatal("nil witness mistaken for an explicit empty order")
	}
}

func TestConflictCoreCumulativeBudget(t *testing.T) {
	ctx, m, limits := context.Background(), register(), Limits{64}
	h := []call{completed(71, 1, 2, "inc", 0), completed(13, 3, 4, "get", 0)}
	full := Check(ctx, m, h, limits)
	total := FirstBad(ctx, m, h, limits).Work // includes the original search once
	validation := full.Work                   // same conflict: no second identical full search
	for i := range h {
		probe := slices.Clone(h)
		probe[i].Return, probe[i].Output = nil, nil
		r := Check(ctx, m, probe, limits)
		total += r.Work + 1 + len(r.Order)
		validation += 1 + len(r.Order)
	}
	for budget := -1; budget <= total; budget++ {
		c := ConflictCore(ctx, m, h, Limits{budget})
		if c.Work > max(0, budget) || c.Minimal != (budget == total) {
			t.Fatalf("budget=%d total=%d: %+v", budget, total, c)
		}
		if budget < full.Work {
			if c.Outcome != Bounded || len(c.Required) != 0 {
				t.Fatalf("unconfirmed conflict at %d: %+v", budget, c)
			}
		} else if c.Outcome != NonLinearizable || !slices.Equal(c.Required, []uint64{71, 13}) {
			t.Fatalf("lost original conflict at %d: %+v", budget, c)
		}
		if budget < total && (c.Reason == "" || c.Necessity != nil || ValidateCore(ctx, m, h, c, limits) == nil) {
			t.Fatalf("partial evidence at %d: %+v", budget, c)
		}
	}
	c := ConflictCore(ctx, m, h, Limits{total})
	if c.Work != total || ValidateCore(ctx, m, h, c, Limits{validation - 1}) == nil || ValidateCore(ctx, m, h, c, Limits{validation}) != nil {
		t.Fatalf("search and replay costs must be cumulative: %+v", c)
	}
	bad := append(slices.Clone(h), call{ID: 33, Invoke: 5, Input: "get", Output: h[1].Output})
	if r := ConflictCore(ctx, m, bad, limits); r.Outcome != Invalid || r.Work != 0 || r.Minimal {
		t.Fatalf("invalid suffix after violation: %+v", r)
	}
}

func TestConflictCoreCancellationDuringReplay(t *testing.T) {
	h := []call{completed(71, 1, 2, "inc", 0), completed(13, 3, 4, "get", 0)}
	base := requireCore(t, h, 71, 13)
	for _, validate := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		m := register()
		apply, reads := m.Apply, 0
		m.Apply = func(s int, op string) (int, int) {
			if op == "get" && s == 0 { // only when the increment is relaxed
				reads++
				if validate || reads == 2 {
					cancel()
				}
			}
			return apply(s, op)
		}
		if validate {
			if err := ValidateCore(ctx, m, h, base, Limits{64}); err == nil {
				t.Fatal("accepted canceled replay")
			}
		} else if r := ConflictCore(ctx, m, h, Limits{64}); r.Outcome != NonLinearizable || r.Minimal || r.Necessity != nil {
			t.Fatalf("interrupted reduction: %+v", r)
		}
		if r := ConflictCore(ctx, m, h, Limits{64}); r.Outcome != Unknown || r.Work != 0 || r.Minimal {
			t.Fatalf("canceled before searching: %+v", r)
		}
		cancel()
	}
}

func TestValidateCoreRejectsTampering(t *testing.T) {
	ctx, m, limits := context.Background(), register(), Limits{64}
	h := []call{completed(71, 1, 2, "inc", 0), completed(13, 3, 4, "get", 0), {ID: 9, Invoke: 5, Input: "clear"}, completed(7, 6, 7, "get", 1)}
	base := requireCore(t, h, 71, 13)
	for _, tc := range []struct {
		name   string
		change func(*Core)
	}{
		{"outcome", func(c *Core) { c.Outcome = Bounded }},
		{"incomplete", func(c *Core) { c.Minimal = false }},
		{"duplicate required", func(c *Core) { c.Required[1] = 71 }},
		{"missing order", func(c *Core) { delete(c.Necessity, 71) }},
		{"extra order", func(c *Core) { c.Necessity[9] = []uint64{13} }},
		{"unknown ID", func(c *Core) { c.Necessity[71] = []uint64{999, 13} }},
		{"repeated ID", func(c *Core) { c.Necessity[71] = []uint64{13, 13} }},
		{"missing completed call", func(c *Core) { c.Necessity[71] = []uint64{} }},
		{"wrong reply", func(c *Core) { c.Necessity[71] = []uint64{71, 13} }},
		{"real time", func(c *Core) { c.Necessity[13] = []uint64{13, 71} }},
		{"legal subset", func(c *Core) {
			c.Required = []uint64{13}
			c.Necessity = map[uint64][]uint64{13: {}}
		}},
		{"redundant response", func(c *Core) {
			c.Required = append(c.Required, 7)
			c.Necessity[7] = []uint64{71, 13}
		}},
	} {
		c := base
		c.Required, c.Necessity = slices.Clone(base.Required), maps.Clone(base.Necessity)
		tc.change(&c)
		if ValidateCore(ctx, m, h, c, limits) == nil {
			t.Fatalf("accepted %s: %+v", tc.name, c)
		}
	}
	for _, id := range []uint64{0, 9, 999} {
		c := base
		c.Required = []uint64{71, 13, id}
		c.Necessity = maps.Clone(base.Necessity)
		c.Necessity[id] = []uint64{}
		if ValidateCore(ctx, m, h, c, limits) == nil {
			t.Fatalf("accepted unobserved response ID %d", id)
		}
	}
	h[3].Output = nil
	if ValidateCore(ctx, m, h, base, limits) == nil {
		t.Fatal("relaxation concealed an invalid original suffix")
	}
}
