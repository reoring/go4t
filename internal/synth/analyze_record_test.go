package synth

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const observation = `package webapp
type Observation = { suspended: Bool, databaseReady: Bool, secretReady: Bool }
type Intent = Pause | WaitDatabase | WaitSecret | Maintain
synth func intent(o Observation) Intent
`

const waits = `law suspended(s Observation) requires s.suspended { intent(s) == Pause }
law needDatabase(d Observation) requires !d.suspended requires !d.databaseReady { intent(d) == WaitDatabase }
law needSecret(v Observation) requires !v.suspended requires v.databaseReady requires !v.secretReady { intent(v) == WaitSecret }
`

const maintain = `law maintain(o Observation) requires !o.suspended requires o.databaseReady requires o.secretReady { intent(o) == Maintain }
`

func TestAnalyzeRecordIntent(t *testing.T) {
	a, err := resolveContract(observation + waits + maintain)
	if err != nil {
		t.Fatal(err)
	}
	applicable := 0
	for i := range a.equations {
		eq := &a.equations[i]
		for n := range eq.count {
			if eq.applies(n) {
				applicable++
			}
		}
	}
	if a.rows != 8 || a.instances != 32 || applicable != 8 {
		t.Fatalf("rows = %d, assignments = %d, applicable = %d", a.rows, a.instances, applicable)
	}
	axes := []Axis{{"o", "suspended", "Bool", 4}, {"o", "databaseReady", "Bool", 2}, {"o", "secretReady", "Bool", 1}}
	for _, laws := range []string{waits + maintain, maintain + waits} {
		table := analyzeTable(t, observation+laws, "WaitDatabase", "WaitDatabase", "WaitSecret", "Maintain", "Pause", "Pause", "Pause", "Pause")
		if !slices.Equal(table.Axes, axes) {
			t.Fatalf("axes = %+v", table.Axes)
		}
	}
	rejectAnalysis(t, observation+waits, "4:1: UNDERSPECIFIED", "Pause and WaitDatabase",
		"intent(Observation{suspended: false, databaseReady: true, secretReady: true})",
		"o.suspended = false, o.databaseReady = true, o.secretReady = true")
	weakened := strings.Replace(waits, "requires v.databaseReady ", "", 1)
	for _, tail := range []string{maintain, ""} {
		rejectAnalysis(t, observation+weakened+tail, "6:1: CONFLICT: law needDatabase(d.suspended = false",
			"7:1: law needSecret(v.suspended = false", "== WaitDatabase", "== WaitSecret",
			"o.suspended = false, o.databaseReady = false, o.secretReady = false")
	}
	// Synthesis does not impose the controller library's progress obligation.
	analyzeTable(t, observation+waits+strings.Replace(maintain, "== Maintain", "== Pause", 1),
		"WaitDatabase", "WaitDatabase", "WaitSecret", "Pause", "Pause", "Pause", "Pause", "Pause")
}

const colorRecord = `package colors
type Input = Seen{tag: Token, color: Color, ready: Bool, other: Token}
synth func selectColor(field1 Input) Color
law copy(field0 Input) requires field0.ready requires field0.ready { selectColor(field0) == field0.color }
law field2(input Input) requires !input.ready { selectColor(input) == Blue }
type Token = Only
type Color = Grey | Blue | Amber
`

func TestAnalyzeRecordFieldOrder(t *testing.T) {
	table := analyzeTable(t, colorRecord, "Blue", "Grey", "Blue", "Blue", "Blue", "Amber")
	want := []Axis{{"field1", "tag", "Token", 6}, {"field1", "color", "Color", 2}, {"field1", "ready", "Bool", 1}, {"field1", "other", "Token", 1}}
	if !slices.Equal(table.Axes, want) {
		t.Fatalf("axes = %+v", table.Axes)
	}
	reordered := strings.Replace(colorRecord, "color: Color, ready: Bool", "ready: Bool, color: Color", 1)
	analyzeTable(t, reordered, "Blue", "Blue", "Blue", "Grey", "Blue", "Amber")
	analyzeTable(t, reordered+`law overlap(r Input) requires r.ready && r.ready { selectColor(r) == r.color }`,
		"Blue", "Blue", "Blue", "Grey", "Blue", "Amber")
}

func TestAnalyzeRejectsRecordShapes(t *testing.T) {
	for _, tc := range []struct{ decl, want string }{
		{"type R = {bit: Bool, bit: Bool}", "duplicate field bit"},
		{"type R = {Bit: Bool}", "value name must start"},
		{"type R = {ext_bit: Bool}", "uses reserved prefix"},
		{"type R = {bit: Missing}", "unknown type Missing"},
		{"type R = {a: Bool, b: Bool} deriving Show", "deriving Show is only supported"},
		{"type E = Red | Green; type R = {color: E} deriving Eq", "requires Eq[E]"},
		{"type R = {bit: Int}", "UNSUPPORTED"},
		{"type R = {bit: Option[Bool]}", "UNSUPPORTED"},
		{"type R = {bit: R}", "UNSUPPORTED"},
		{"type Nested = {bit: Bool}; type R = {inner: Nested}", "UNSUPPORTED"},
		{"type R[A] = {bit: A}", "UNSUPPORTED"},
		{"type R = Positional(Bool)", "UNSUPPORTED"},
		{"type R = Present{bit: Bool} | Missing", "UNSUPPORTED"},
		{"type R = First{bit: Bool} | Second{bit: Bool}", "UNSUPPORTED"},
		{"type Maybe = None | Some(Bool); type R = {bit: Maybe}", "UNSUPPORTED"},
		{"type R = {bit: Bool}; type E = R", "duplicate declaration R"},
	} {
		t.Run(tc.decl, func(t *testing.T) {
			rejectAnalysis(t, "package p\n"+tc.decl+"\nsynth func f(x R) Bool\nlaw all(r R) { f(r) == true }", tc.want)
		})
	}
	const header = "package p\ntype R = {bit: Bool}\n"
	for _, signature := range []string{"f(x R, y Bool) Bool", "f(x R, y R) Bool", "f(x R) R"} {
		rejectAnalysis(t, header+"synth func "+signature+"\nlaw bad(r R) { f(r) == r }", "UNSUPPORTED")
	}
}

func TestAnalyzeRejectsRecordLaws(t *testing.T) {
	const header = `package p
type Color = Blue | Red deriving Eq
type R = {bit: Bool, color: Color}
synth func f(x R) Bool
law copy(other R) { f(other) == other.bit }
`
	// The first law already covers every row. None of these may be ignored.
	rejectAnalysis(t, header+"type Other = {bit: Bool, color: Color}\nlaw bad(r Other) { f(r) == r.bit }", "type mismatch: expected R, got Other")
	for _, tc := range []struct{ law, want string }{
		{"bad(r Bool) { f(r) == true }", "type mismatch: expected R, got Bool"},
		{"bad(r Missing) { f(r) == true }", "unknown type Missing"},
		{"bad(f R) { f(f) == true }", "shadows the synthesis target"},
		{"bad(r R) { f(x) == true }", "unknown identifier x"},
		{"bad(r R) { f(r.bit) == true }", "type mismatch: expected R, got Bool"},
		{"bad(r R) { f(false) == true }", "type mismatch: expected R, got Bool"},
		{"bad(r R) { f(r) == x.bit }", "unknown identifier x"},
		{"bad(r R) { f(r) == r.missing }", "unknown field missing"},
		{"bad(r R) { f(r) == bit }", "unknown identifier bit"},
		{"bad(r R) { f(r) == r.color }", "type mismatch: expected Bool, got Color"},
		{"bad(r R) { f(r) == r }", "type mismatch: expected Bool, got R"},
		{"bad(r R) requires x.bit { f(r) == true }", "unknown identifier x"},
		{"bad(r R) requires r.unknown { f(r) == true }", "unknown field unknown"},
		{"bad(r R) requires !r.color { f(r) == true }", "type mismatch: expected Bool, got Color"},
		{"bad(r R) requires !r.bit requires r.bit { f(r) == true }", "contradictory guard on r.bit"},
		{"bad(r R) requires r.bit && !r.bit { f(r) == true }", "requires can never hold"},
		{"bad(r R) requires r.color == Blue { f(r) == true }", "UNSUPPORTED"},
		{"bad(r R) requires r.bit || !r.bit { f(r) == true }", "UNSUPPORTED"},
		{"bad(r R) requires !!r.bit { f(r) == true }", "UNSUPPORTED"},
		{"bad(r R) requires f(r) { f(r) == true }", "UNSUPPORTED"},
		{"bad(r R, b Bool) { f(r) == b }", "UNSUPPORTED"},
		{"bad(r R, s R) { f(r) == s.bit }", "UNSUPPORTED"},
		{"bad() { f(R(true, Red)) == true }", "UNSUPPORTED"},
		{"bad(r R) { f(r{bit: true}) == true }", "UNSUPPORTED"},
		{"bad(r R) { f(R{bit: true, color: Red}) == true }", "UNSUPPORTED"},
		{"bad(r R) { f(r) == r{bit: true}.bit }", "UNSUPPORTED"},
		{"bad(r R) { f(r) == f(r) }", "UNSUPPORTED"},
		{"bad(r R) { f(r) == !r.bit }", "UNSUPPORTED"},
		{"bad(r R) { f(r) }", "UNSUPPORTED"},
	} {
		t.Run(tc.law, func(t *testing.T) { rejectAnalysis(t, header+"law "+tc.law, tc.want) })
	}
}

func recordFields(n int, typ string) string {
	fields := make([]string, n)
	for i := range fields {
		fields[i] = fmt.Sprintf("x%d: %s", i, typ)
	}
	return strings.Join(fields, ", ")
}

func TestAnalyzeRecordBudgets(t *testing.T) {
	target := func(n int) string {
		return "package p\ntype R = {" + recordFields(n, "Bool") + "}\nsynth func f(o R) Bool\n"
	}
	const laws = `law on(r R) requires r.x0 { f(r) == r.x13 }
law off(r R) requires !r.x0 { f(r) == r.x13 }
law also(r R) requires !r.x0 && !r.x1 { f(r) == r.x13 }
`
	const last = "law more(r R) requires r.x0 && r.x1 { f(r) == r.x13 }\n"
	table, err := Analyze(target(14) + laws + last)
	if err != nil {
		t.Fatal(err)
	}
	if len(table.Results) != maxRows {
		t.Fatalf("got %d rows", len(table.Results))
	}
	for i, value := range table.Results {
		if value != table.Domains["Bool"][i%2] {
			t.Fatalf("row %d: %s", i, value)
		}
	}
	// Assignment preflight must win even over a conflict earlier in the file.
	rejectAnalysis(t, target(14)+laws+"law conflict(r R) { f(r) == false }\n"+last, "UNKNOWN", "ground assignment", "65536")
	for _, n := range []int{15, 128} {
		rejectAnalysis(t, target(n)+laws, "UNKNOWN", "input row", "16384")
	}
}
