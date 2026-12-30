package discovery

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

func TestCertificateLawShape(t *testing.T) {
	s := v.Schema{
		Fields: []v.Field{{Name: "x", Type: "Int"}, {Name: "b", Type: "Bool"}, {Name: "p", Type: "Phase"}, {Name: "y", Type: "Int"}},
		Enums:  map[string][]string{"Phase": {"Cold", "Hot"}}, Events: []string{"Add", "Idle"},
	}
	x := v.Term{Field: 0, Coefficient: 1}
	y := v.Term{Field: 3, Coefficient: -2}
	b := v.Literal{Field: 1, Value: 0}
	p := v.Literal{Field: 2, Value: 1}
	for _, law := range []v.Law{
		{Kind: v.Conservation, Terms: []v.Term{x, y}},
		{Kind: v.Affine, Terms: []v.Term{y}},
		{Kind: v.Guarded, Terms: []v.Term{x}, Guard: []v.Literal{b, p}},
		{Kind: v.Modular, Terms: []v.Term{{Field: 3, Coefficient: 2}}},
		{Kind: v.Modular, Terms: []v.Term{{Field: 0, Coefficient: math.MinInt64}}},
		{Kind: v.Balance, Terms: []v.Term{x}, Flow: []int64{math.MinInt64, 0}},
	} {
		if err := validateLaw(s, law); err != nil {
			t.Fatalf("rejected %+v: %v", law, err)
		}
	}
	reject := func(law v.Law) {
		t.Helper()
		if err := validateLaw(s, law); err == nil {
			t.Fatalf("accepted %+v", law)
		}
	}
	for _, terms := range [][]v.Term{nil, {x, x}, {y, x}, {{Field: -1, Coefficient: 1}}, {{Field: 4, Coefficient: 1}},
		{{Field: 1, Coefficient: 1}}, {{Field: 2, Coefficient: 1}}, {x, {Field: 3, Coefficient: 0}}} {
		reject(v.Law{Kind: v.Conservation, Terms: terms})
	}
	for _, guard := range [][]v.Literal{nil, {b, b}, {p, b}, {{Field: -1}}, {{Field: 4}}, {{Field: 0}},
		{{Field: 1, Value: 2}}, {{Field: 2, Value: -1}}, {{Field: 2, Value: 2}}} {
		reject(v.Law{Kind: v.Guarded, Terms: []v.Term{x}, Guard: guard})
	}
	for _, coefficient := range []int64{1, -1, -2, 3, 6} {
		reject(v.Law{Kind: v.Modular, Terms: []v.Term{{Field: 0, Coefficient: coefficient}}})
	}
	for _, flow := range [][]int64{nil, {1}, {0, 0}, {1, 0, 0}} {
		reject(v.Law{Kind: v.Balance, Terms: []v.Term{x}, Flow: flow})
	}
	reject(v.Law{Kind: v.Modular, Terms: []v.Term{{Field: 0, Coefficient: 2}, y}})
	reject(v.Law{Kind: v.Affine, Terms: []v.Term{x}, Guard: []v.Literal{p}})
	reject(v.Law{Kind: v.Conservation, Terms: []v.Term{x}, Flow: []int64{0, 1}})
	reject(v.Law{Kind: "other", Terms: []v.Term{x}})
}

func certificateModel(t *testing.T, src, allowed string) *symbolic.Model {
	t.Helper()
	m, err := symbolic.LoadTransitions(context.Background(), map[string][]byte{"model.gt": []byte(src)}, "test", allowed)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestCertificateBindsClaimAndAllowed(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // recheck must not require a solver
	const model = `package ledger
type State = Snapshot{x: Int, y: Int, ready: Bool}
type Event = Some | None
func initial() State { Snapshot(0, 0, true) }
func step(q State, a Event) State { q }
func head(q State, a Event) Bool { q.ready }
func same(q State, a Event) Bool { q.ready }
law _disc0Base() { true } proof { refl }
law helper(q State) { q.x == q.x } proof { refl }
`
	m := certificateModel(t, model, "head")
	ctx := context.Background()
	l := v.Law{Kind: v.Conservation, Terms: []v.Term{{Field: 0, Coefficient: 1}}}
	claims := []v.Law{l}
	check := func(source string) error { return checkCertificate(ctx, m, claims, []byte(source)) }
	good := string(draft(m, l, 0))
	stem := prefix(m) + "0"
	s, e := stem+"State", stem+"Event"
	args := "(" + s + ", " + e + ")"
	split := "match " + e
	explicit := strings.Replace(good, split, split+" { Some => if "+s+".y < 0 { refl } else { refl } | None => refl }", 1)
	for _, source := range []string{good, "// alternative tactics\n" + explicit} {
		if err := check(source); err != nil {
			t.Fatal(err)
		}
	}
	// These alternate observations are themselves provable. They cannot
	// certify x, even when every reachable state has x == y == 0.
	for _, term := range []v.Term{{Field: 1, Coefficient: 1}, {Field: 0, Coefficient: 2}} {
		other := v.Law{Kind: l.Kind, Terms: []v.Term{term}}
		source := draft(m, other, 0)
		if err := checkCertificate(ctx, m, []v.Law{other}, source); err != nil {
			t.Fatal(err)
		}
		if check(string(source)) == nil {
			t.Fatalf("accepted substituted observation %+v", other)
		}
	}
	for _, tc := range []struct{ name, from, to string }{
		{"tautology", "step" + args, s},
		{"alternate predicate", "head" + args, "same" + args},
		{"removed predicate", " requires head" + args, ""},
		{"extra premise", "head" + args, "head" + args + " requires true"},
		{"implicit base", " proof { refl }", ""},
		{"separate proof", " proof { refl }", "\nproof " + stem + "Base() { refl }"},
		{"sample", "proof { refl }", "proof { sample(1) }"},
		{"nested search", split, split + " { Some => refl | None => auto }"},
		{"unrelated lemma", split, "rewrite helper(" + s + ") { refl }"},
		{"helper in split", split, "if same" + args + " { refl } else { refl }"},
		{"missing branch", split, split + " { Some => refl }"},
		{"import", "package ledger", "package ledger\nimport \"std/list\""},
		{"damaged syntax", split, "match ("},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := check(strings.Replace(good, tc.from, tc.to, 1)); err == nil {
				t.Fatal("accepted altered evidence")
			}
		})
	}
	if check(good+"\nfunc extra() Bool { true }\n") == nil || check(good+"\nlaw extra() { true } proof { refl }\n") == nil {
		t.Fatal("accepted additional declarations")
	}
	if err := checkCertificate(ctx, certificateModel(t, model, ""), claims, []byte(good)); err == nil {
		t.Fatal("accepted a restricted proof for unrestricted transitions")
	}
}

func TestCertificateRechecksEveryClaim(t *testing.T) {
	const model = `package ledger
type State = {x: Int, y: Int}
type Event = Some | None
func initial() State { State(0, 0) }
func step(q State, a Event) State {
  match a {
    Some => q{x: q.x + 2, y: q.y + 2}
    None => q
  }
}
`
	m := certificateModel(t, model, "")
	ctx := context.Background()
	x := v.Term{Field: 0, Coefficient: 1}
	claims := []v.Law{
		{Kind: v.Conservation, Terms: []v.Term{x, {Field: 1, Coefficient: -1}}},
		{Kind: v.Balance, Terms: []v.Term{x}, Flow: []int64{2, 0}},
		{Kind: v.Modular, Terms: []v.Term{{Field: 0, Coefficient: math.MinInt64}}},
	}
	first := draft(m, claims[0], 0)
	var b strings.Builder
	b.Write(first)
	for i := 1; i < len(claims); i++ {
		_, body, _ := strings.Cut(string(draft(m, claims[i], i)), "\n")
		b.WriteString(body)
	}
	source := []byte(b.String())
	if err := checkCertificate(ctx, m, claims, source); err != nil {
		t.Fatal(err)
	}
	if checkCertificate(ctx, m, claims, first) == nil || checkCertificate(ctx, m, claims[:1], source) == nil ||
		checkCertificate(ctx, m, []v.Law{claims[1], claims[0], claims[2]}, source) == nil || checkCertificate(ctx, m, nil, nil) == nil {
		t.Fatal("accepted missing, extra, reordered or empty claims")
	}
	other := claims[1]
	other.Flow = []int64{0, 2}
	if err := checkCertificate(ctx, m, []v.Law{claims[0], other, claims[2]}, source); err == nil {
		t.Fatal("accepted a different event-to-flow assignment")
	}
	for _, invalid := range []v.Law{
		{Kind: v.Conservation, Terms: []v.Term{{Field: -1, Coefficient: 1}}},
		{Kind: v.Guarded, Terms: []v.Term{x}, Guard: []v.Literal{{Field: 5}}},
		{Kind: v.Balance, Terms: []v.Term{x}, Flow: []int64{1}},
	} {
		if err := checkCertificate(ctx, m, []v.Law{invalid}, first); err == nil {
			t.Fatalf("accepted invalid indices: %+v", invalid)
		}
	}
	// The statements still bind, so only checking the actual tactics on the
	// supplied model can reject these. In particular, do not replan refl.
	stuck := strings.Replace(b.String(), "match "+prefix(m)+"0Event", "refl", 1)
	if err := checkCertificate(ctx, m, claims, []byte(stuck)); !errors.Is(err, errUnproved) {
		t.Fatalf("unsplit preservation: %v", err)
	}
	for _, changed := range []string{
		strings.Replace(model, "q.y + 2", "q.y + 3", 1),
		strings.Replace(model, "State(0, 0)", "State(1, 1)", 1),
	} {
		if err := checkCertificate(ctx, certificateModel(t, changed, ""), claims, source); !errors.Is(err, errUnproved) {
			t.Fatalf("rechecking a changed model: %v", err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := checkCertificate(canceled, m, claims, source); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled check: %v", err)
	}
}

func TestCertificateGuardedEntryAndStay(t *testing.T) {
	const model = `package ledger
type Phase = Cold | Hot deriving Eq
type State = Snapshot{x: Int, ready: Bool, phase: Phase}
type Event = Reset
func initial() State { Snapshot(0, true, Hot) }
func step(q State, a Event) State { Snapshot(0, true, Hot) }
`
	m := certificateModel(t, model, "")
	ctx := context.Background()
	l := v.Law{Kind: v.Guarded, Terms: []v.Term{{Field: 0, Coefficient: 1}},
		Guard: []v.Literal{{Field: 1, Value: 1}, {Field: 2, Value: 1}}}
	stem := prefix(m) + "0"
	proof := "match " + stem + `State {
  Snapshot(n, true, Hot) => if n == 0 { refl } else { refl }
  | Snapshot(_, true, Cold) => refl
  | Snapshot(_, false, _) => refl
}`
	good := strings.ReplaceAll(string(draft(m, l, 0)), "match "+stem+"Event", proof)
	check := func(src string) error { return checkCertificate(ctx, m, []v.Law{l}, []byte(src)) }
	if err := check(good); err != nil {
		t.Fatal(err)
	}
	base, rest, _ := strings.Cut(good, "law "+stem+"Entry")
	entry, stay, _ := strings.Cut(rest, "law "+stem+"Stay")
	if check(base+"law "+stem+"Stay"+stay) == nil || check(base+"law "+stem+"Entry"+entry) == nil {
		t.Fatal("accepted a missing guarded obligation")
	}
	l.Guard[1].Value = 0
	if check(good) == nil {
		t.Fatal("accepted a different phase")
	}
	l.Kind, l.Guard = v.Affine, nil
	affine := strings.Replace(string(draft(m, l, 0)), "match "+stem+"Event", "if "+stem+"State.x == 0 { refl } else { refl }", 1)
	if err := check(affine); err != nil {
		t.Fatal(err)
	}
}
