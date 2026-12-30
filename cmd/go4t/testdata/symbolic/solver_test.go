package symbolic

import (
	"context"
	"fmt"
	"math"
	"math/bits"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/smt"
)

// Event indices in generationFile and the shared exchange format.
const solverAdvance, solverDeliver = 2, 3

// Open occupies Fresh's slot in the coarse graph. Stale is then unused.
// The same state predicates apply before and after the simultaneous update.
func solverPredicate(b block, refined bool) string {
	switch b {
	case clearBlock:
		return "(and (not sent) (or (not pending) revoked))"
	case freshBlock:
		if !refined {
			return "(and (not sent) pending (not revoked))"
		}
		return "(and (not sent) pending (not revoked) (= current request))"
	case staleBlock:
		return "(and (not sent) pending (not revoked) (distinct current request))"
	case deliveredBlock:
		return "(and sent (not revoked) (= current request))"
	case badBlock:
		return "(and sent (or revoked (distinct current request)))"
	}
	panic("unknown generation block")
}

func solverUpdate(event string, faulty bool) string {
	switch event {
	case "Issue":
		return "(request current) (pending true) (revoked false)"
	case "Revoke":
		return "(revoked true)"
	case "Advance":
		return "(current (bvadd current (_ bv1 64)))"
	case "Deliver":
		return fmt.Sprintf("(pending false) (sent (and pending (not revoked) (or %t (= current request))))", faulty)
	}
	panic("unknown generation event")
}

// Independent executable replay. Check the entire post-state and both labels
// against the typed fixture in a single batch of ground laws per pass.
type solverState struct {
	current, request       int64
	pending, revoked, sent bool
}

func (s solverState) String() string {
	return fmt.Sprintf("State(%d, %d, %t, %t, %t)", s.current, s.request, s.pending, s.revoked, s.sent)
}

func (s solverState) class(refined bool) block {
	switch {
	case s.sent && (s.revoked || s.current != s.request):
		return badBlock
	case s.sent:
		return deliveredBlock
	case !s.pending || s.revoked:
		return clearBlock
	case refined && s.current != s.request:
		return staleBlock
	default:
		return freshBlock
	}
}

func (s solverState) step(event string, faulty bool) solverState {
	if s.sent {
		return s
	}
	switch event {
	case "Issue":
		s.request, s.pending, s.revoked = s.current, true, false
	case "Revoke":
		s.revoked = true
	case "Advance":
		s.current++
	case "Deliver":
		s.sent = s.pending && !s.revoked && (faulty || s.current == s.request)
		s.pending = false
	default:
		panic("unknown generation event")
	}
	return s
}

type solverPass struct {
	relation
	faulty, refined                  bool
	queries, sat, unknown, witnessed int
	solveTime                        time.Duration
	checks                           strings.Builder
}

func (p *solverPass) witness(s solverState, e int) (block, block) {
	next := s.step(eventNames[e], p.faulty)
	a, b := s.class(p.refined), next.class(p.refined)
	if !p.has(a, e, b) {
		p.add(a, e, b)
		p.witnessed++
		names := blockNames
		if !p.refined {
			names[freshBlock] = "Open"
		}
		fmt.Fprintf(&p.checks, "law solverReplay%d() { (project(%s, %t), step(%s, %s, %t), project(%s, %t)) == (%s, %s, %s) }\n",
			p.witnessed, s, p.refined, s, eventNames[e], p.faulty, next, p.refined, names[a], next, names[b])
	}
	return a, b
}

func (p *solverPass) checkWitnesses(t *testing.T) {
	detail, _, ok := strings.Cut(source(t, generationFile), "func may(")
	if !ok {
		t.Fatal("missing generation detail boundary")
	}
	if out, code := checkGT(t, detail+p.checks.String()); code != 0 {
		t.Fatalf("generation witness replay failed: %s", out)
	}
}

func (p *solverPass) query(t *testing.T, ctx context.Context, a block, e int, b block, constraint string) smt.Result {
	// Existential inputs x0..x4 are the complete detail state. In particular,
	// sent freezes *all* fields, and Deliver reads pending before clearing it.
	const bv = "(_ BitVec 64)"
	post := solverPredicate(b, p.refined)
	f := verify.Formula{
		Sorts: []string{bv, bv, "Bool", "Bool", "Bool"},
		Difference: fmt.Sprintf(`(let ((current x0) (request x1) (pending x2) (revoked x3) (sent x4))
			(and %s %s (ite sent %s (let (%s) %s))))`, constraint, solverPredicate(a, p.refined), post, solverUpdate(eventNames[e], p.faulty), post),
	}
	start := time.Now()
	r := smt.Solve(ctx, f)
	p.solveTime += time.Since(start)
	p.queries++
	switch r.Status {
	case smt.SAT:
		m := r.Model
		s := solverState{m[0].(int64), m[1].(int64), m[2].(bool), m[3].(bool), m[4].(bool)}
		if from, to := p.witness(s, e); from != a || to != b {
			t.Fatalf("SAT %d/%s/%d replayed as %d -> %d from %s", a, eventNames[e], b, from, to, s)
		}
		p.sat++
	case smt.UNSAT:
		// Only a decision of nonexistence excludes this candidate.
	default:
		p.add(a, e, b)
		p.unknown++
		if p.unknown == 1 {
			t.Logf("UNKNOWN retaining %d/%s/%d: %s", a, eventNames[e], b, r.Reason)
		}
	}
	return r
}

// Syntactic frame facts only: sent is absorbing, only Deliver can set it,
// and Revoke or Deliver makes pending && !revoked false on an unsent input.
func solverPrune(a block, event string, b block) bool {
	if a == deliveredBlock || a == badBlock {
		return a != b
	}
	if b == deliveredBlock || b == badBlock {
		return event != "Deliver"
	}
	return (event == "Revoke" || event == "Deliver") && (b == freshBlock || b == staleBlock)
}

func solverRequireZ3(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("z3"); err != nil {
		t.Fatalf("generation SMT experiment requires z3 on PATH: %v", err)
	}
}

func solverMay(t *testing.T, faulty, hybrid bool) relation {
	solverRequireZ3(t)
	refinements := 0
	var result relation
	for _, refined := range []bool{false, true} {
		start := time.Now()
		p := solverPass{faulty: faulty, refined: refined}
		blocks := []block{clearBlock, freshBlock, deliveredBlock, badBlock}
		if refined {
			blocks = []block{clearBlock, freshBlock, staleBlock, deliveredBlock, badBlock}
		}
		if hybrid {
			// Samples can install edges but never exclude an alternative. In
			// particular this stale sample does not return to equality on Advance.
			for _, s := range [...]solverState{{}, {pending: true}, {current: 1, pending: true}, {sent: true}, {sent: true, revoked: true}} {
				for e := range eventNames {
					p.witness(s, e)
				}
			}
		}
		seeded, pruned, retained, branching := p.witnessed, 0, 0, 0
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		for _, a := range blocks {
			for e, name := range eventNames {
				for _, b := range blocks {
					if hybrid && p.has(a, e, b) {
						continue
					}
					if hybrid && solverPrune(a, name, b) {
						pruned++
						continue
					}
					p.query(t, ctx, a, e, b, "true")
				}
				degree := bits.OnesCount8(p.relation[a][e])
				retained += degree
				if degree > 1 {
					branching++
				}
			}
		}
		cancel()
		reached, edges, path := p.closure()
		var s solverState // initial(0)
		for i, event := range path {
			s = s.step(event, faulty)
			if s.class(true) == badBlock && i+1 < len(path) {
				t.Fatalf("earlier unsafe prefix: %v", path[:i+1])
			}
		}
		unsafe := s.class(true) == badBlock
		if path != nil && !unsafe && !refined {
			refinements++
		}
		elapsed := time.Since(start)
		checkStart := time.Now()
		p.checkWitnesses(t)
		t.Logf("SMT faulty=%t hybrid=%t refined=%t queries=%d sat=%d unsat=%d unknown=%d seeded=%d pruned=%d solver=%s search=%s groundReplay=%s",
			faulty, hybrid, refined, p.queries, p.sat, p.queries-p.sat-p.unknown, p.unknown, seeded, pruned, p.solveTime, elapsed, time.Since(checkStart))
		t.Logf("precision witnessed/retained=%d/%d branchingRows=%d reachable=%d edges=%d badPath=%v unsafeReplay=%t refinements=%d",
			p.witnessed, retained, branching, len(reached), edges, path, unsafe, refinements)
		// Healthy Open has no existential edge to Bad. The mutant's coarse
		// trace splices two witnesses; only its refined trace replays. Still
		// measure the refined healthy graph for the common exchange format.
		if p.unknown != 0 {
			t.Errorf("UNKNOWN: %d unresolved edges retained; precision comparison inconclusive", p.unknown)
		} else if (path != nil) != faulty || unsafe != (faulty && refined) {
			t.Fatalf("unexpected generation path %v ending at %s", path, s)
		} else if refined && (p.has(freshBlock, solverAdvance, freshBlock) ||
			!p.has(staleBlock, solverAdvance, freshBlock) || !p.has(staleBlock, solverAdvance, staleBlock)) {
			t.Fatal("Advance must break equality but can restore it or leave it broken")
		}
		result = p.relation
	}
	return result
}

func TestSolverRolloverAndCancellation(t *testing.T) {
	solverRequireZ3(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := solverPass{refined: true}
	const rollover = "(and (= current #x7fffffffffffffff) (= request #x8000000000000000))"
	r := p.query(t, ctx, staleBlock, solverAdvance, freshBlock, rollover)
	if r.Status != smt.SAT || r.Model[0] != int64(math.MaxInt64) || r.Model[1] != int64(math.MinInt64) {
		t.Fatalf("missing signed rollover witness: %+v", r)
	}
	p.checkWitnesses(t)

	// Both an impossible edge and a real fault must survive cancellation.
	// Neither is a confirmed witness, and dropping the latter would hide Bad.
	stopped, stop := context.WithCancel(context.Background())
	stop()
	for _, faulty := range []bool{false, true} {
		q := solverPass{faulty: faulty, refined: true}
		got := q.query(t, stopped, staleBlock, solverDeliver, badBlock, "true")
		if got.Status != smt.Unknown || !strings.Contains(got.Reason, context.Canceled.Error()) ||
			q.unknown != 1 || q.witnessed != 0 || !q.has(staleBlock, solverDeliver, badBlock) {
			t.Fatalf("faulty=%t: canceled Deliver was not retained as unresolved: %+v", faulty, got)
		}
	}
}
