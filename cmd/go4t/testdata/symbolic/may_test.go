package symbolic

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The chosen observables, not the fixture's project function. Keep every
// possible result of an unknown test, including the unsafe alternative.
func (m mayModel) classify(c mayCell) (out []string) {
	safe := m.safety(c)
	if safe&mayNo != 0 {
		out = append(out, "Bad")
	}
	if safe&mayYes == 0 {
		return out
	}
	if m.file == historyFile {
		switch c.s["phase"] {
		case "Idle":
			return append(out, "Clear")
		case "Queued":
			return append(out, "Pending")
		case "Stale":
			return append(out, "Expired")
		}
		panic("unclassified safe phase")
	}
	sent := c.s["sent"].(mayTruth)
	if sent&mayYes != 0 {
		out = append(out, "Delivered")
	}
	if sent&mayNo != 0 {
		open := c.s["pending"].(mayTruth).and(c.s["revoked"].(mayTruth).not())
		if open&mayNo != 0 {
			out = append(out, "Clear")
		}
		if open&mayYes != 0 {
			eq := c.equality()
			if eq&mayYes != 0 {
				out = append(out, "Fresh")
			}
			if eq&mayNo != 0 {
				out = append(out, "Stale")
			}
		}
	}
	return out
}

type mayEdge struct{ from, event, to string }
type mayTable map[mayEdge]bool

func (m mayModel) derive(faulty, independent bool) mayTable {
	groups := make(map[string][]mayCell)
	for _, c := range m.cells {
		labels := m.classify(c)
		if len(labels) != 1 {
			panic("incomplete source split")
		}
		a := labels[0]
		if independent && len(groups[a]) != 0 {
			// In particular, Clear can have pending or !revoked, but not both.
			g := &groups[a][0]
			g.s = mayJoin(g.s, c.s).(mayRecord)
			g.assume |= c.assume
		} else {
			groups[a] = append(groups[a], c)
		}
	}
	rows := make(mayTable)
	for _, a := range m.blocks {
		for _, e := range m.events {
			for _, c := range groups[a] {
				next, _ := m.transfer(c, e, faulty)
				for _, b := range m.classify(next) {
					rows[mayEdge{a, e, b}] = true
				}
			}
		}
	}
	return rows
}

func nativeMay(t *testing.T, faulty bool) relation {
	rows := mayLoad(t, generationFile).derive(faulty, false)
	var r relation
	for a, from := range blockNames {
		for e, event := range eventNames {
			for b, to := range blockNames {
				if rows[mayEdge{from, event, to}] {
					r.add(block(a), e, block(b))
				}
			}
		}
	}
	return r
}

func (m mayModel) closure(rows mayTable) ([]string, []mayEdge) {
	queue := []string{"Clear"}
	paths := map[string][]mayEdge{"Clear": {}}
	// Include blocks enqueued while visiting earlier rows.
	for i := 0; i < len(queue); i++ {
		a := queue[i]
		for _, e := range m.events {
			for _, b := range m.blocks {
				edge := mayEdge{a, e, b}
				if rows[edge] && paths[b] == nil {
					paths[b] = append(paths[a][:len(paths[a]):len(paths[a])], edge)
					queue = append(queue, b)
				}
			}
		}
	}
	return queue, paths["Bad"]
}

// Ground checks use the unmodified law checker, not the transfer evaluator.
// They cross-check a finite table and concrete prefixes, not arbitrary Ints.
type mayOracle struct {
	strings.Builder
	checks int
}

func (o *mayOracle) expect(expr, value string) {
	fmt.Fprintf(&o.Builder, "\nlaw nativeCase%d() { %s == %s }\n", o.checks, expr, value)
	o.checks++
}

func (o *mayOracle) check(t *testing.T) {
	t.Helper()
	if out, code := checkGT(t, o.String()); code != 0 {
		t.Fatalf("ground checks: %s", out)
	}
}

func (o *mayOracle) replay(start, view string, path []mayEdge, faulty bool) {
	s := start
	for i, arc := range path {
		s = fmt.Sprintf("step(%s,%s,%t)", s, arc.event, faulty)
		o.expect("safe("+s+")", strconv.FormatBool(!faulty || i+1 < len(path)))
		if faulty {
			o.expect("project("+s+","+view+")", arc.to)
		}
	}
}

func TestMayRelational(t *testing.T) {
	for _, file := range []string{generationFile, historyFile} {
		m := mayLoad(t, file)
		start, view := "initial(0)", "true"
		if file == historyFile {
			start, view = "initial()", "View(true,true)"
		}
		var o mayOracle
		o.WriteString(source(t, file))
		o.expect("project("+start+","+view+")", "Clear")
		o.expect("safe("+start+")", "true")
		for _, faulty := range []bool{false, true} {
			rows, loose := m.derive(faulty, false), m.derive(faulty, true)
			branching, lessPrecise := 0, 0
			for _, a := range m.blocks {
				for _, e := range m.events {
					degree, extra := 0, 0
					for _, b := range m.blocks {
						edge := mayEdge{a, e, b}
						if rows[edge] {
							degree++
							if !loose[edge] {
								t.Fatalf("independent transfer lost %v", edge)
							}
						} else if loose[edge] {
							extra++
						}
						// Compare both membership and absence, even on unreachable rows.
						o.expect(fmt.Sprintf("may(%s,%s,%s,%s,%t)", a, e, b, view, faulty), strconv.FormatBool(rows[edge]))
					}
					if degree == 0 {
						t.Fatalf("missing row %s/%s", a, e)
					}
					if degree > 1 {
						branching++
					}
					if extra > 0 {
						lessPrecise++
					}
				}
			}
			reached, path := m.closure(rows)
			_, candidate := m.closure(loose)
			if (path != nil) != faulty {
				t.Fatalf("%s faulty=%t closure %v path %v", file, faulty, reached, path)
			}
			if faulty {
				o.replay(start, view, path, true)
				o.replay(start, view, path, false)
			} else if file == generationFile {
				if lessPrecise == 0 || candidate == nil {
					t.Fatal("expected loss of control correlation in Clear")
				}
				o.replay(start, view, candidate, false)
			}
			t.Logf("A %s faulty=%t symbolic cells=%d rows=%d relational edges=%d branching rows=%d independent edges=%d looser rows=%d independent candidate=%v reached=%v relational candidate=%v", file, faulty, len(m.cells), len(m.blocks)*len(m.events), len(rows), branching, len(loose), lessPrecise, candidate, reached, path)
		}
		o.check(t)
		t.Logf("A %s %d ground checks: all hand may cells agree, mutant first unsafe prefix replays, healthy replay stays safe", file, o.checks)
	}
}

func TestMayFrames(t *testing.T) {
	for _, file := range []string{generationFile, historyFile} {
		m := mayLoad(t, file)
		kept, eqKept, revokes := 0, 0, 0
		field := func(name string) uint64 { return 1 << slices.Index(m.fields, name) }
		for _, c := range m.cells {
			for _, e := range m.events {
				next, writes := m.transfer(c, e, false)
				for i, name := range m.fields {
					if writes&(1<<i) != 0 {
						continue
					}
					kept++
					if c.s[name] != next.s[name] {
						t.Fatalf("%s changed framed %s", e, name)
					}
				}
				if file == historyFile {
					if e == "Zero" || e == "One" {
						word := mayTerm{"history", 2, 0}
						if e == "One" {
							word.offset++
						}
						if next.s["history"] != word {
							t.Fatalf("%s lost symbolic history: %v", e, next.s)
						}
					}
					continue
				}
				if writes&(field("current")|field("request")) == 0 {
					eqKept++
					if next.equality() != c.equality() {
						t.Fatalf("%s invalidated a framed equality", e)
					}
				}
				if c.s["sent"] == mayYes {
					continue
				}
				switch e {
				case "Revoke":
					revokes++
					if writes != field("revoked") || next.s["revoked"] != mayYes || next.equality() != c.assume {
						t.Fatalf("Revoke frame %b: %v -> %v", writes, c, next)
					}
				case "Issue":
					if next.equality() != mayYes {
						t.Fatal("copy did not establish equality")
					}
				case "Advance":
					if next.s["current"] != (mayTerm{"current", 1, 1}) || next.equality() != mayEither {
						t.Fatal("increment reused the source comparison")
					}
				}
			}
		}
		steps := len(m.cells) * len(m.events)
		t.Logf("A %s healthy: write-set frame retained %d/%d fields across %d transfers; generation equalities retained=%d nonterminal Revoke frames=%d", file, kept, steps*len(m.fields), steps, eqKept, revokes)
	}
}

func TestMayExhaustiveBool(t *testing.T) {
	m := mayLoad(t, deliveryFile)
	var o mayOracle
	o.WriteString(source(t, deliveryFile))
	boolean := func(v any) string {
		if v != mayNo && v != mayYes {
			t.Fatalf("non-concrete Bool %v", v)
		}
		return strconv.FormatBool(v == mayYes)
	}
	state := func(c mayCell) string {
		args := make([]string, len(m.fields))
		for i, name := range m.fields {
			args[i] = boolean(c.s[name])
		}
		return "State(" + strings.Join(args, ",") + ")"
	}
	seen := make(map[string]bool)
	for _, c := range m.cells {
		from := state(c)
		seen[from] = true
		o.expect("safe("+from+")", boolean(m.safety(c)))
		for _, e := range m.events {
			next, _ := m.transfer(c, e, false)
			o.expect("step("+from+","+e+")", state(next))
		}
	}
	if len(seen) != 1<<len(m.fields) {
		t.Fatalf("incomplete Bool domain: %d", len(seen))
	}
	o.check(t)
	t.Logf("A delivery Bool oracle: %d states, %d exact step rows, %d ground checks", len(seen), len(seen)*len(m.events), o.checks)
}
