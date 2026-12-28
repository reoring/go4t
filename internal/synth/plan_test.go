package synth

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
)

// Neither the cut nor its complement is a prefix. The two dropped fields
// include one used to choose a defining row and one not needed by any row.
const planAccess = `package access
type Seen = {ready: Bool, logged: Bool, revoked: Bool, connected: Bool, fault: Bool, retry: Bool, replaced: Bool}
type Action = Withdraw | Publish | Preserve | Wait
synth func decide(o Seen) Action
rules decide(v Seen) {
  revoked: v.revoked => Withdraw
  broken: v.fault => Withdraw
  replaced: v.replaced => Withdraw
  when !v.revoked && !v.fault && !v.replaced {
    publish: v.ready => Publish
    preserve: !v.ready && v.connected => Preserve
    wait: !v.ready && !v.connected && v.retry => Wait
    alsoWait: !v.ready && !v.connected && !v.retry => Wait
  }
}
`

func planSource(t *testing.T, source string) (*Table, []decisionPlan) {
	t.Helper()
	table, err := Analyze(source)
	if err != nil {
		t.Fatal(err)
	}
	axes := slices.Clone(table.Axes)
	results := slices.Clone(table.Results)
	plans, err := planChoices(table)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(axes, table.Axes) || !slices.Equal(results, table.Results) || table.Target.Body != nil {
		t.Fatal("planning changed the original observations, answers or target")
	}
	for _, p := range plans {
		if err := validateDecision(table, p.Root, &p.Report); err != nil {
			t.Fatalf("%s plan: %v", p.Report.Shape, err)
		}
	}
	return table, plans
}

func TestPlanChoicesInterleaved(t *testing.T) {
	_, plans := planSource(t, planAccess)
	if len(plans) != 2 {
		t.Fatalf("expected flat and cut plans, got %+v", plans)
	}
	flat, cut := plans[0].Report, plans[1].Report
	if flat.Shape != "flat" || flat.Rows != 128 || flat.Reason == "" ||
		!slices.Equal(flat.Axes, []string{"ready", "logged", "revoked", "connected", "fault", "retry", "replaced"}) ||
		!slices.Equal(flat.Unused, []string{"logged", "retry"}) ||
		!slices.Equal(flat.Rest, []string{"ready", "revoked", "connected", "fault", "replaced"}) ||
		!slices.Equal(flat.TableSizes, []int{32}) {
		t.Fatalf("incorrect support: %+v", flat)
	}
	if cut.Shape != "cut" || !slices.Equal(cut.Cut, []string{"revoked", "fault", "replaced"}) ||
		!slices.Equal(cut.Rest, []string{"ready", "connected"}) || !slices.Equal(cut.TableSizes, []int{8, 8}) {
		t.Fatalf("incorrect partition: %+v", cut)
	}
	root := plans[1].Root.(*ast.Match)
	if _, ok := root.Scrut.(*ast.Match); !ok || root.Arms[1].Body.(*ast.Ident).Name != "Withdraw" {
		t.Fatalf("expected true wire to withdraw: %+v", root)
	}

	// With no shared when, only the union of guards for Withdraw proposes
	// that partition. Reverse the rows and rename the binder as well.
	prefix, _, _ := strings.Cut(planAccess, "rules")
	flatRules := prefix + `rules decide(x Seen) {
  alsoWait: !x.revoked && !x.fault && !x.replaced && !x.ready && !x.connected && !x.retry => Wait
  wait: !x.revoked && !x.fault && !x.replaced && !x.ready && !x.connected && x.retry => Wait
  preserve: !x.revoked && !x.fault && !x.replaced && !x.ready && x.connected => Preserve
  publish: !x.revoked && !x.fault && !x.replaced && x.ready => Publish
  replaced: x.replaced => Withdraw
  broken: x.fault => Withdraw
  revoked: x.revoked => Withdraw
}
`
	for _, source := range []string{flatRules, planAccess + `invariant audit(x Seen) requires x.logged && x.revoked && x.fault { decide(x) == Withdraw }`} {
		_, again := planSource(t, source)
		if !reflect.DeepEqual(plans, again) {
			t.Fatalf("changed plan or search accounting: %+v", again)
		}
	}
}

func TestPlanChoicesDegenerate(t *testing.T) {
	_, plans := planSource(t, groupedBits+`law all(x Bits) { choose(x) == true }`)
	if len(plans) != 1 || !plans[0].Root.(*ast.BoolLit).Value || len(plans[0].Report.Rest) != 0 ||
		!slices.Equal(plans[0].Report.Unused, []string{"a", "b"}) || !slices.Equal(plans[0].Report.TableSizes, []int{1}) {
		t.Fatalf("constant decision: %+v", plans)
	}
	_, plans = planSource(t, groupedBits+`law copy(x Bits) { choose(x) == x.b }`)
	if len(plans) != 1 || !slices.Equal(plans[0].Report.Rest, []string{"b"}) || plans[0].Report.Masks != 0 ||
		!slices.Equal(plans[0].Report.Unused, []string{"a"}) || !slices.Equal(plans[0].Report.TableSizes, []int{2}) {
		t.Fatalf("field-valued decision: %+v", plans)
	}
	_, plans = planSource(t, observation+waits+maintain)
	if len(plans) != 1 || plans[0].Report.Masks != 0 || plans[0].Report.Reason == "" {
		t.Fatalf("three axes cannot strictly save entries: %+v", plans)
	}
}

const planFour = `package gates
type Seen = {a: Bool, b: Bool, c: Bool, d: Bool}
`

const planOr = planFour + `synth func any(x Seen) Bool
rules any(o Seen) {
  yesA: o.a => true
  yesB: o.b => true
  yesC: o.c => true
  yesD: o.d => true
  no: !o.a && !o.b && !o.c && !o.d => false
}
`

func TestPlanChoicesTwoOrThreeVectors(t *testing.T) {
	// Every eligible cut has two vectors, and all costs tie through table
	// size. The first two declared fields have the smallest numeric mask.
	_, plans := planSource(t, planOr)
	if len(plans) != 2 || !slices.Equal(plans[1].Report.Cut, []string{"a", "b"}) {
		t.Fatalf("wrong tie break: %+v", plans)
	}
	// A pair of upstream bits can now distinguish both of its actions
	// from the all-false result, hence at least three different vectors.
	_, plans = planSource(t, planFour+`type Answer = A | B | C | D | None
synth func first(x Seen) Answer
rules first(o Seen) {
  firstA: o.a => A
  firstB: !o.a && o.b => B
  firstC: !o.a && !o.b && o.c => C
  firstD: !o.a && !o.b && !o.c && o.d => D
  no: !o.a && !o.b && !o.c && !o.d => None
}`)
	if len(plans) != 1 || plans[0].Report.Masks == 0 || plans[0].Report.Shape != "flat" || plans[0].Report.Reason == "" {
		t.Fatalf("accepted a lossy Boolean wire: %+v", plans)
	}
}

func TestPlanChoicesEnclosingPaths(t *testing.T) {
	const source = `package nested
type Seen = {a: Bool, b: Bool, c: Bool, d: Bool, e: Bool}
synth func any(x Seen) Bool
rules any(o Seen) {
  yesA: o.a => true
  yesB: o.b => true
  yesC: o.c => true
  yesD: o.d => true
  yesE: o.e => true
  no: !o.a && !o.b && !o.c && !o.d && !o.e => false
  when o.b {
    when o.d {
      also: o.e => true
    }
  }
}`
	_, plans := planSource(t, source)
	// Nine distinct saving prefixes, single-field guards and complements,
	// plus both orientations of {b,d} and {b,d,e}.
	if plans[0].Report.Masks != 13 {
		t.Fatalf("lost a path or charged a duplicate: %+v", plans[0].Report)
	}
}

func TestPlanChoicesMaskLimit(t *testing.T) {
	// Six distinct singleton complements plus ten interior prefixes and
	// suffixes. Add 24 non-prefix pairs in both orientations to reach 64.
	var source strings.Builder
	fmt.Fprintf(&source, "package bounded\ntype R = {%s}\nsynth func any(x R) Bool\nrules any(o R) {\n", recordFields(8, "Bool"))
	for i := range 8 {
		prefix := ""
		if i == 1 || i == 2 {
			prefix = "!o.x0 && "
			if i == 2 {
				prefix += "!o.x1 && "
			}
		}
		fmt.Fprintf(&source, "bit%d: %so.x%d => true\n", i, prefix, i)
	}
	source.WriteString("no: !o.x0 && !o.x1 && !o.x2 && !o.x3 && !o.x4 && !o.x5 && !o.x6 && !o.x7 => false\n")
	pairs := 0
	for i := range 8 {
		for j := i + 1; j < 8 && pairs < 24; j++ {
			if i == 0 && j == 1 || i == 6 && j == 7 {
				continue
			}
			fmt.Fprintf(&source, "overlap%d: o.x%d && o.x%d => true\n", pairs, i, j)
			pairs++
		}
	}
	for _, extra := range []string{"", "extra: o.x1 => true\n"} {
		_, plans := planSource(t, source.String()+extra+"}\n")
		if len(plans) != 2 || !slices.Equal(plans[1].Report.Cut, []string{"x0", "x1", "x2", "x3"}) {
			t.Fatalf("expected lowest-mask minimum-size cut: %+v", plans)
		}
		for _, p := range plans {
			if p.Report.Masks != 64 || p.Report.Truncated != (extra != "") {
				t.Fatalf("incorrect optional search boundary: %+v", p.Report)
			}
		}
	}
}

func TestPlanChoicesBodyLimits(t *testing.T) {
	for _, tc := range []struct {
		source string
		budget int
		want   string
	}{
		// Four direct field tests and five leaves cost 41 nodes; the cut
		// has a seven-node wire and three direct trees costing 21, 21, 1.
		{planOr, 50, "flat cut"}, {planOr, 49, "flat"}, {planOr, 41, "flat"}, {planOr, 40, ""},
		// Interleaving repeats hazard tests only on the flat path.
		{planAccess, 60, "cut"}, {planAccess, 59, ""},
	} {
		table, err := Analyze(tc.source)
		if err != nil {
			t.Fatal(err)
		}
		// Reserve the rest for the function block and expanded rows.
		table.rules.nodes = maxNodes - 1 - tc.budget
		plans, err := planChoices(table)
		if tc.want == "" {
			var failure *Failure
			if len(plans) != 0 || !errors.As(err, &failure) || failure.Phase != "planning" || failure.Outcome != "UNKNOWN" {
				t.Fatalf("budget %d: expected planning failure, got %+v, %v", tc.budget, plans, err)
			}
			continue
		}
		var got []string
		for _, p := range plans {
			got = append(got, p.Report.Shape)
		}
		if err != nil || strings.Join(got, " ") != tc.want {
			t.Fatalf("budget %d: got %v, %v, want %s", tc.budget, got, err, tc.want)
		}
	}
}

func TestPlanChoicesUnsupported(t *testing.T) {
	for _, source := range []string{colorRecord, "package p\nsynth func f(x Bool) Bool\nlaw copy(x Bool) { f(x) == x }"} {
		table, err := Analyze(source)
		if err != nil {
			t.Fatal(err)
		}
		plans, err := planChoices(table)
		var failure *Failure
		if len(plans) != 0 || !errors.As(err, &failure) || failure.Phase != "planning" || failure.Outcome != "UNSUPPORTED" {
			t.Fatalf("expected unsupported opt-in, got %+v, %v", plans, err)
		}
	}
}
