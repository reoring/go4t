package synth

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

const lifecycle = `package lifecycle
type Facts = { keep: Bool, branch: Bool, retired: Bool, hasHead: Bool, sameHead: Bool, receipt: Bool, receiptKnown: Bool, preview: Bool, finalizer: Bool }
type Action = Idle | Ensure | Delete | Clear | Finalize | Retired | Rearm | RecordRetirement
synth func next(o Facts) Action
`

// The twelve original equations, stated independently of the grouping. The
// overlap between release and forgetRetirement is intentional.
const lifecycleLaws = `law withdraw(o Facts) requires !o.keep && o.branch { next(o) == Delete }
law clearStatus(o Facts) requires !o.keep && !o.branch && o.preview { next(o) == Clear }
law release(o Facts) requires !o.keep && !o.branch && !o.preview && o.finalizer { next(o) == Finalize }
law forgetRetirement(o Facts) requires !o.keep && !o.branch && !o.preview && o.retired { next(o) == Finalize }
law quiet(o Facts) requires !o.keep && !o.branch && !o.preview && !o.finalizer && !o.retired { next(o) == Idle }
law existing(o Facts) requires o.keep && o.branch { next(o) == Ensure }
law absentHead(o Facts) requires o.keep && !o.branch && o.retired && !o.hasHead { next(o) == Retired }
law identicalHead(o Facts) requires o.keep && !o.branch && o.retired && o.hasHead && o.sameHead { next(o) == Retired }
law newActivity(o Facts) requires o.keep && !o.branch && o.retired && o.hasHead && !o.sameHead { next(o) == Rearm }
law lostBranch(o Facts) requires o.keep && !o.branch && !o.retired && o.receipt && o.receiptKnown { next(o) == RecordRetirement }
law lostRevision(o Facts) requires o.keep && !o.branch && !o.retired && o.receipt && !o.receiptKnown { next(o) == Retired }
law fresh(o Facts) requires o.keep && !o.branch && !o.retired && !o.receipt { next(o) == Ensure }
`

const identical = "identicalHead: o.hasHead && o.sameHead => Retired"

func lifecycleRules(reverse bool) string {
	block := func(header string, children ...string) string {
		if reverse {
			slices.Reverse(children)
		}
		return header + " {\n" + strings.Join(children, "\n") + "\n}"
	}
	return lifecycle + block("rules next(o Facts)",
		block("when !o.keep",
			"withdraw: o.branch => Delete",
			block("when !o.branch",
				"clearStatus: o.preview => Clear",
				block("when !o.preview",
					"release: o.finalizer => Finalize",
					"forgetRetirement: o.retired => Finalize",
					"quiet: !o.finalizer && !o.retired => Idle"))),
		block("when o.keep",
			"existing: o.branch => Ensure",
			block("when !o.branch",
				block("when o.retired",
					"absentHead: !o.hasHead => Retired",
					identical,
					"newActivity: o.hasHead && !o.sameHead => Rearm"),
				block("when !o.retired",
					"lostBranch: o.receipt && o.receiptKnown => RecordRetirement",
					"lostRevision: o.receipt && !o.receiptKnown => Retired",
					"fresh: !o.receipt => Ensure"))))
}

func TestGroupedLifecycle(t *testing.T) {
	analyze := func(source string) *analysis {
		t.Helper()
		a, err := resolveContract(source)
		if err != nil {
			t.Fatal(err)
		}
		if a.rows != 512 || a.instances != 12*512 {
			t.Fatalf("rows = %d, assignments = %d", a.rows, a.instances)
		}
		if err := a.solve(); err != nil {
			t.Fatal(err)
		}
		return a
	}
	applicable := func(a *analysis, row int) map[string]string {
		out := make(map[string]string)
		for _, eq := range a.equations {
			if eq.applies(row) {
				out[eq.law.Name] = a.result[eq.result.value(row)]
			}
		}
		return out
	}
	oracle := analyze(lifecycle + lifecycleLaws)
	grouped := analyze(lifecycleRules(false))
	reversed := analyze(lifecycleRules(true))
	overlaps := 0
	for row := range 512 {
		want := applicable(oracle, row)
		if len(want) == 2 {
			overlaps++
			if want["release"] != "Finalize" || want["forgetRetirement"] != "Finalize" {
				t.Fatalf("unexpected overlap on %09b: %v", row, want)
			}
		}
		for _, a := range []*analysis{grouped, reversed} {
			if got := applicable(a, row); !maps.Equal(got, want) || a.Results[row] != oracle.Results[row] {
				t.Fatalf("%09b: %v (%s), want %v (%s)", row, got, a.Results[row], want, oracle.Results[row])
			}
		}
	}
	if overlaps != 16 {
		t.Fatalf("agreeing overlaps = %d", overlaps)
	}
	if _, err := Emit(grouped.Table); err != nil {
		t.Fatal(err)
	}
}

func TestGroupedLifecycleMutations(t *testing.T) {
	src := lifecycleRules(false)
	rejectAnalysis(t, strings.Replace(src, identical, "", 1), "UNDERSPECIFIED", "Idle and Ensure", "o.keep = true, o.branch = false, o.retired = true, o.hasHead = true, o.sameHead = true")
	contrary := "opposite: o.hasHead && o.sameHead => Rearm"
	rejectAnalysis(t, strings.Replace(src, identical, identical+"\n"+contrary, 1), "CONFLICT", "source row "+identical, "source row "+contrary, "expanded: law identicalHead(o Facts)", "expanded: law opposite(o Facts)", "o.sameHead = true")
	// A different but complete policy is not a synthesis conflict. Only
	// equivalence to the original decision can reject this replacement.
	changed, err := Analyze(strings.Replace(src, identical, "identicalHead: o.hasHead && o.sameHead => Rearm", 1))
	if err != nil {
		t.Fatal(err)
	}
	oracle, err := Analyze(lifecycle + lifecycleLaws)
	if err != nil {
		t.Fatal(err)
	}
	different := 0
	for i, v := range changed.Results {
		if v != oracle.Results[i] {
			different++
			if i>>4 != 0b10111 || v != "Rearm" || oracle.Results[i] != "Retired" {
				t.Fatalf("%09b: %s -> %s", i, oracle.Results[i], v)
			}
		}
	}
	if different != 16 {
		t.Fatalf("changed decisions = %d, want 16", different)
	}
}
