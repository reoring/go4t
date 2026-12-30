package symbolic

import (
	"context"
	"math"
	"slices"
	"strconv"
	"testing"

	v "github.com/reoring/go4t/verify/symbolic"
)

// Small projections only: one bit per complete destination word.
func nativeDestinations(t *testing.T, post v.Post, width int, from uint64, event int) uint64 {
	t.Helper()
	row, err := post(context.Background(), from, event)
	if err != nil {
		t.Fatal(err)
	}
	var dst uint64
	for _, c := range row {
		if c.Known>>width != 0 || c.Value&^c.Known != 0 {
			t.Fatalf("invalid cube %+v at width %d", c, width)
		}
		for word := range uint64(1) << width {
			if c.Contains(word) {
				dst |= 1 << word
			}
		}
	}
	return dst
}

func TestNativeFinitePost(t *testing.T) {
	// A delayed write, with hidden controls, mutually exclusive enum tests
	// and simultaneous assignments. None of the first 100 bits is observed.
	const base = 100
	m := &Model{Fields: make([]Field, base+4), Enums: map[string][]string{"Mode": {"Idle", "Ready", "Lost"}}, Events: []string{"Apply", "Wait", "Denied"}}
	frame := make([]*Expr, len(m.Fields))
	for i := range m.Fields {
		m.Fields[i] = Field{"f" + strconv.Itoa(i), "Bool"}
		if i == base+3 {
			m.Fields[i].Type = "Mode"
		}
		frame[i] = m.field(i)
	}
	p, stop, visible, mode := frame[base], frame[base+1], frame[base+2], frame[base+3]
	and := func(a, b *Expr) *Expr { return m.op("&&", "Bool", a, b, nil) }
	not := func(a *Expr) *Expr { return m.op("!", "Bool", a, nil, nil) }
	ready := m.op("==", "Bool", mode, m.literal("Mode", 1), nil)
	lost := m.op("==", "Bool", mode, m.literal("Mode", 2), nil)
	bad := and(stop, visible)
	m.Safe = not(bad)
	active := []Predicate{{Expr: bad}, {Expr: p}, {Expr: and(stop, p)}, {Expr: ready}, {Expr: lost}}
	apply := slices.Clone(frame)
	apply[base], apply[base+1] = stop, p
	apply[base+2] = m.op("ite", "Bool", and(p, ready), not(stop), visible)
	apply[base+3] = m.op("ite", "Mode", stop, m.literal("Mode", 2), mode)
	m.Next = [][]*Expr{apply, frame, frame}
	m.Permit = []*Expr{not(and(stop, lost)), m.boolean(true), m.boolean(false)}

	// Project every allowed concrete transition, including unreachable inputs.
	want := make([][3]uint64, 1<<len(active))
	s, next := make([]int64, len(frame)), make([]int64, len(frame))
	for bits := range int64(8) {
		s[base], s[base+1], s[base+2] = bits&1, bits>>1&1, bits>>2
		for tag := range int64(3) {
			s[base+3] = tag
			for e, step := range m.Next {
				if m.Permit[e].Value(s) == 0 {
					continue
				}
				for i, x := range step {
					next[i] = x.Value(s)
				}
				want[project(active, s)][e] |= 1 << project(active, next)
			}
		}
	}
	for _, relational := range []bool{false, true} {
		post := nativePost(m, active, relational, &v.Work{Limits: v.DefaultLimits()})
		for from, events := range want {
			for e, words := range events {
				got := nativeDestinations(t, post, len(active), uint64(from), e)
				exact := relational || e == 2 || e == 1 && words != 0
				if words&^got != 0 || exact && got != words {
					t.Fatalf("relational=%t %05b/%s: got %x, concrete %x", relational, from, m.Events[e], got, words)
				}
			}
		}
	}
}

func TestNativePreimageAndGuard(t *testing.T) {
	m := &Model{Fields: []Field{{"x", "Int"}, {"y", "Int"}, {"q", "Bool"}, {"r", "Bool"}, {"ok", "Bool"}},
		Events: []string{"Queue", "Tick", "BrokenTick", "Commit", "CheckedCommit"}}
	x, y, q, r, ok := m.field(0), m.field(1), m.field(2), m.field(3), m.field(4)
	f, yes := m.boolean(false), m.boolean(true)
	inc := m.op("+", "Int", x, m.literal("Int", 1), nil)
	open := m.op("&&", "Bool", q, m.op("!", "Bool", r, nil, nil), nil)
	fresh := m.op("==", "Bool", inc, y, nil)
	bad := m.op("&&", "Bool", ok, m.op("!=", "Bool", y, x, nil), nil)
	m.Safe = m.op("!", "Bool", bad, nil, nil)
	commit := m.op("ite", "Int", open, inc, x)
	// Queue may also reset the counter at the signed wrap boundary.
	start := m.op("ite", "Int", r, m.literal("Int", math.MaxInt64), x)
	saved := m.op("ite", "Int", r, m.literal("Int", math.MinInt64), inc)
	m.Next = [][]*Expr{
		{start, saved, yes, f, f},
		{inc, y, f, r, f},
		{inc, y, q, r, f},
		{commit, y, f, r, open},
		{commit, y, f, r, m.op("&&", "Bool", open, fresh, nil)},
	}
	m.Permit = []*Expr{yes, yes, yes, yes, yes}
	active := []Predicate{{Expr: bad}, {Expr: open}, {Expr: fresh}}
	work := &v.Work{Limits: v.DefaultLimits()}
	coarse := nativePost(m, active[:1], true, work)
	if checked, unchecked := nativeDestinations(t, coarse, 1, 0, 4), nativeDestinations(t, coarse, 1, 0, 3); checked != 1 || unchecked != 3 {
		t.Fatalf("guard/monitor correlation lost: checked=%b unchecked=%b", checked, unchecked)
	}
	post := nativePost(m, active, true, work)
	row := func(from uint64, e int) uint64 { return nativeDestinations(t, post, len(active), from, e) }
	const openFresh, openStale = 6, 2
	const unsafe, queued = 0xaa, 0xcc // sets of destination words
	if dst := row(0, 0); dst != 1<<openFresh {
		t.Fatalf("copy did not establish the preimage: %08b", dst)
	}
	if dst := row(openFresh, 3); dst == 0 || dst&unsafe != 0 {
		t.Fatalf("fresh commit: %08b", dst)
	}
	if dst := row(openFresh, 1); dst == 0 || dst&(queued|unsafe) != 0 {
		t.Fatalf("tick did not cancel: %08b", dst)
	}
	if row(openFresh, 2)&(1<<openStale) == 0 || row(openStale, 3)&unsafe == 0 {
		t.Fatal("lost the stale commit after removing cancellation")
	}
}

func TestNativeUndecidedBranchesAreNotTruncated(t *testing.T) {
	// More independent Boolean decisions than the correlated split budget.
	const width = 20
	m := &Model{Fields: make([]Field, 2*width), Events: []string{"Copy"}}
	step := make([]*Expr, len(m.Fields))
	for i := range m.Fields {
		m.Fields[i] = Field{"b" + strconv.Itoa(i), "Bool"}
		step[i] = m.field(i)
	}
	active := make([]Predicate, width)
	for i := range active {
		active[i].Expr = step[i]
		step[i] = step[width+i]
	}
	m.Safe = m.op("!", "Bool", active[0].Expr, nil, nil)
	m.Next, m.Permit = [][]*Expr{step}, []*Expr{m.boolean(true)}
	post := nativePost(m, active, true, &v.Work{Limits: v.DefaultLimits()})
	row, err := post(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, dst := range []uint64{0, 1, 1 << (width - 1), 1<<width - 1} {
		if !slices.ContainsFunc(row, func(c v.Cube) bool { return c.Contains(dst) }) {
			t.Fatalf("lost destination %x on split limit", dst)
		}
	}
}
