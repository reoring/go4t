package format_test

import (
	"testing"

	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/parser"
)

func TestSynthesisFormatting(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"standalone spec", `// Maximum.
spec max(x Int,y Int) Int{ // bounds
result>=x;result>=y
// Resolve ties on the left.
x>=y=> // left
 result==x // chosen
x<y=>result==y
}`, `// Maximum.
spec max(x Int, y Int) Int { // bounds
  result >= x
  result >= y
  // Resolve ties on the left.
  x >= y => // left
    result == x // chosen
  x < y => result == y
}
`},
		{"explicit choice and proofs", `package specification
synth any func choice(a Int) Int // not a definition
spec choice(x Int) Int{result>=x;-x>0=>result==0}
invariant bounded(x Int) requires x>=0 // lower
// upper bound
requires x<10{(choice(x)==x)||choice(x)>x} proof{refl}
invariant positive(x Int){choice(x)>=x}
proof positive(y){refl}`, `package specification

synth any func choice(a Int) Int // not a definition

spec choice(x Int) Int {
  result >= x
  (-x > 0) => result == 0
}

invariant bounded(x Int)
  requires x >= 0 // lower
  // upper bound
  requires x < 10
{
  (choice(x) == x) || choice(x) > x
} proof {
  refl
}

invariant positive(x Int) {
  choice(x) >= x
}

proof positive(y) {
  refl
}
`},
		{"grouped finite rules", `package gate
//go4t:fact o.ready = x.enabled
synth func allow(o Facts) Bool
rules allow(o Facts){ // rows
when o.ready{ // outer
when !o.busy{café:o.valid=>true;when:!o.valid=>false} // nested
// Same guard, distinct group.
when !o.busy{again:o.valid=>true}
busy:o.busy=>false
}
off:!o.ready=>false
}`, `package gate

//go4t:fact o.ready = x.enabled
synth func allow(o Facts) Bool

rules allow(o Facts) { // rows
  when o.ready { // outer
    when !o.busy {
      café: o.valid => true
      when: !o.valid => false
    } // nested
    // Same guard, distinct group.
    when !o.busy {
      again: o.valid => true
    }
    busy: o.busy => false
  }
  off: !o.ready => false
}
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := format.Source([]byte(tc.src))
			if err != nil || string(got) != tc.want {
				t.Fatalf("format error: %v\ngot:\n%s\nwant:\n%s", err, got, tc.want)
			}
			assertRoundTrip(t, tc.src, parser.ParseSynth)
		})
	}
}

func TestSynthesisContinuationComments(t *testing.T) {
	assertRoundTrip(t, `package p
synth func dec( // input
  x Int) Int
spec dec(x Int) Int // signature
{ // clauses
  result == x - // decrement
    1
}
invariant down(x Int) // premise
  requires x > 0 { dec(x) < x }
proof { refl }`, parser.ParseSynth)
}

func TestOrdinarySynthesisIdentifiers(t *testing.T) {
	const src = `package spec
func spec(result Int) Int{let any=result;any}
func synth(invariant Int) Int{spec(invariant)}`
	const want = `package spec

func spec(result Int) Int {
  let any = result
  any
}

func synth(invariant Int) Int {
  spec(invariant)
}
`
	got, err := format.Source([]byte(src))
	if err != nil || string(got) != want {
		t.Fatalf("format error: %v\ngot:\n%s\nwant:\n%s", err, got, want)
	}
	assertProperties(t, src)
}
