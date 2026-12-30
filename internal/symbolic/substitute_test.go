package symbolic

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"testing"

	v "github.com/reoring/go4t/verify/symbolic"
)

func TestGuardedArithmeticPreimages(t *testing.T) {
	const source = `package counter

type State = {base: Int, ticket: Int, ready: Bool, cancelled: Bool, applied: Bool, enabled: Bool}
type Event = Move | Flush
func initial() State { State(0, 0, false, false, false, true) }
func safe(x State) Bool { !x.applied || (!x.cancelled && x.base == x.ticket) }
func allow(x State, e Event) Bool { match e { Move => true | Flush => x.enabled } }
func step(x State, e Event) State {
  match e {
    Move => x{base: x.base + 1}
    Flush => if x.applied { x{enabled: false} } else if x.ready && !x.cancelled {
      x{base: x.base + 1, applied: true, enabled: false}
    } else { x{enabled: false} }
  }
}`
	ctx := context.Background()
	m, err := load(ctx, Request{Files: map[string][]byte{"counter.gt": []byte(source)}, Target: "safe", Allowed: "allow"})
	if err != nil {
		t.Fatal(err)
	}
	bad := simplify(m, m.op("!", "Bool", m.Safe, nil, nil))
	path := v.Trace{Blocks: []uint64{0, 0, 1}, Events: []int{0, 1}}
	pool, err := candidates(ctx, m, []Predicate{{Expr: bad}}, path, &v.Work{Limits: v.DefaultLimits()})
	if err != nil || len(pool) == 0 {
		t.Fatalf("no preimages: %v", err)
	}
	// Compare against the transition directly, including disabled and no-op
	// inputs. The guard alone does not test either arithmetic relation.
	mismatch := make([]uint8, len(pool))
	for _, base := range []int64{0, math.MaxInt64} {
		for _, ticket := range []int64{base, base + 1, base + 2} {
			for bits := range int64(16) {
				state := []int64{base, ticket, bits & 1, bits >> 1 & 1, bits >> 2 & 1, bits >> 3 & 1}
				ready, cancelled, applied, enabled := bits&1 != 0, bits&2 != 0, bits&4 != 0, bits&8 != 0
				flushBad := func(n int64) bool {
					if applied {
						return enabled && (cancelled || n != ticket)
					}
					return enabled && ready && !cancelled && n+1 != ticket
				}
				want := [...]bool{ready && !cancelled && base+1 != ticket, base+1 == ticket, flushBad(base), flushBad(base + 1)}
				for i, p := range pool {
					got := p.Expr.Value(state) != 0
					for j, value := range want {
						if got != value {
							mismatch[i] |= 1 << j
						}
					}
				}
			}
		}
	}
	if mismatch[0]&1 != 0 {
		t.Fatalf("guarded violation was not prioritized: %s", render(m, pool[0].Expr, "x"))
	}
	for j, name := range []string{"guarded violation", "new equality", "one-step preimage", "two-step preimage"} {
		if !slices.ContainsFunc(mismatch, func(bits uint8) bool { return bits&(1<<j) == 0 }) {
			t.Errorf("missing %s", name)
		}
	}
}

func TestGuardedPreimageRetainsConjunct(t *testing.T) {
	m := &Model{Fields: []Field{{"closed", "Bool"}, {"ready", "Bool"}, {"cancel", "Bool"}, {"visible", "Bool"}}, Events: []string{"Receive"}}
	closed, ready, cancel, visible := m.field(0), m.field(1), m.field(2), m.field(3)
	not := func(x *Expr) *Expr { return m.op("!", "Bool", x, nil, nil) }
	m.Safe = m.op("||", "Bool", not(closed), not(visible), nil)
	m.Next = [][]*Expr{{closed, m.boolean(false), m.boolean(false), m.op("ite", "Bool", ready, not(cancel), visible)}}
	m.Permit = []*Expr{m.boolean(true)}
	path := v.Trace{Blocks: []uint64{0, 1}, Events: []int{0}}
	pool, err := candidates(context.Background(), m, []Predicate{{Expr: not(m.Safe)}}, path, &v.Work{Limits: v.DefaultLimits()})
	if err != nil || len(pool) == 0 {
		t.Fatalf("no preimages: %v", err)
	}
	for bits := range int64(16) {
		state := []int64{bits & 1, bits >> 1 & 1, bits >> 2 & 1, bits >> 3 & 1}
		if got := pool[0].Expr.Value(state) != 0; got != (bits&7 == 3) {
			t.Fatalf("lost the closed, ready, uncancelled case: %s on %v", render(m, pool[0].Expr, "x"), state)
		}
	}
}

func TestSimultaneousFrameAndCandidateBudget(t *testing.T) {
	const n = 100
	m := &Model{Fields: make([]Field, n+2), Events: []string{"Noise", "Swap"}}
	frame := make([]*Expr, len(m.Fields))
	for i := range frame {
		m.Fields[i] = Field{"q" + strconv.Itoa(i), "Bool"}
		if i >= n {
			m.Fields[i].Type = "Int"
		}
		frame[i] = m.field(i)
	}
	x, y := frame[n], frame[n+1]
	noise, swap := slices.Clone(frame), slices.Clone(frame)
	for i := range n {
		noise[i] = m.op("!", "Bool", frame[i], nil, nil)
	}
	swap[n], swap[n+1] = y, x
	m.Next, m.Permit = [][]*Expr{noise, swap}, []*Expr{m.boolean(true), m.boolean(true)}
	m.Safe = m.op("<", "Bool", x, y, nil)
	if postExpr(m, m.Safe, 0) != m.Safe || postExpr(m, m.Safe, 1) != m.op("<", "Bool", y, x, nil) {
		t.Fatal("lost the frame or rewrote an incoming field through its own update")
	}
	if simplify(m, m.op("ite", "Int", frame[0], x, x)) != x {
		t.Fatal("no-op retained an unrelated dependency")
	}
	one := m.literal("Int", 1)
	fresh := m.op("==", "Bool", m.op("+", "Int", x, one, nil), y, nil)
	m.Hints = []*Expr{m.boolean(true), m.op(">", "Bool", y, x, nil), fresh,
		m.op("!=", "Bool", y, m.op("+", "Int", one, x, nil), nil)}
	active := []Predicate{{Expr: m.op(">=", "Bool", x, y, nil)}}
	w := &v.Work{Limits: v.DefaultLimits()}
	w.Limits.Candidates = 1
	ctx := context.Background()
	path := v.Trace{Blocks: []uint64{0, 1}, Events: []int{0}}
	pool, err := candidates(ctx, m, active, path, w)
	if err != nil || w.Candidates != 1 || len(pool) != 1 || pool[0].Expr != simplify(m, fresh) {
		t.Fatalf("unrelated, active or complementary candidates consumed budget: %v, %d, %v", pool, w.Candidates, err)
	}
	if _, err := candidates(ctx, m, active, path, w); !errors.Is(err, v.ErrLimit) || w.Candidates != 1 {
		t.Fatalf("missing cumulative candidate cut: %v, %d", err, w.Candidates)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := candidates(cancelled, m, active, path, w); !errors.Is(err, context.Canceled) {
		t.Fatalf("ignored cancellation: %v", err)
	}
}
