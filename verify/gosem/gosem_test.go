package gosem_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify/gosem"
)

func source(decls string) map[string][]byte {
	return map[string][]byte{"input.go": []byte("package input\n" + decls)}
}

func TestDifferenceFollowsWrapperAndCaptures(t *testing.T) {
	original := source(`func decide(allowed bool, a, b int64) int64 {
		if d := a - b; !allowed || d < 0 { return -d }
		return a * b
	}`)
	const body = `package generated
		import rt "github.com/reoring/go4t/rt"
		func unrelated() any { panic(rt.Concat("a", "b")) }
		func decide_(ok_ bool, x_, y_ int64) int64 {
			{
				var d_ int64 = x_ - y_
				_ = d_
				return func() int64 {
					if !ok_ || d_ < int64(0) { return -d_ }
					return x_ * y_
				}()
			}
		}`
	generated := map[string][]byte{
		"go4t_export.go": []byte(`package generated
			func Decide(p0 bool, p1, p2 int64) int64 { return decide_(p0, p1, p2) }`),
		"library.go": []byte(body),
	}
	f, err := gosem.Difference(original, generated, "decide", "Decide")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.Sorts, []string{"Bool", "(_ BitVec 64)", "(_ BitVec 64)"}) {
		t.Fatalf("positional sorts: %v", f.Sorts)
	}
	for _, op := range []string{"(bvsub x1 x2)", "(not x0)", "(bvslt ", "(or ", "(bvneg ", "(bvmul x1 x2)", "(ite "} {
		if strings.Count(f.Difference, op) != 2 {
			t.Errorf("expected %s on both sides: %s", op, f.Difference)
		}
	}
	generated["library.go"] = []byte(strings.NewReplacer("d_ <", "d_ >=", "x_ *", "x_ +").Replace(body))
	mutant, err := gosem.Difference(original, generated, "decide", "Decide")
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"(bvslt ", "(bvsge ", "(bvmul x1 x2)", "(bvadd x1 x2)"} {
		if strings.Count(mutant.Difference, op) != 1 {
			t.Errorf("mutation lost %s: %s", op, mutant.Difference)
		}
	}
}

func TestWrappingAndSignedPredicates(t *testing.T) {
	min := source(`func F() int64 { return -0x8000_0000_0000_0000 }`)
	wrapped := source(`func F() int64 {
		return func(a, b int64) int64 { return a + b }(int64(9223372036854775807), int64(1))
	}`)
	f, err := gosem.Difference(min, wrapped, "F", "F")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Sorts) != 0 || !strings.Contains(f.Difference, "#x8000000000000000") ||
		!strings.Contains(f.Difference, "(bvadd #x7fffffffffffffff #x0000000000000001)") {
		t.Fatalf("wrong overflow boundary: %+v", f)
	}
	pred := source(`func F(n int64) bool { return n + 1 > n && n <= -1 }`)
	other := source(`func G(int64) bool { return false }`)
	f, err = gosem.Difference(pred, other, "F", "G")
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"(bvadd x0 #x0000000000000001)", "(bvsgt ", "(bvsle x0 #xffffffffffffffff)", "(and "} {
		if !strings.Contains(f.Difference, op) {
			t.Errorf("expected %s: %s", op, f.Difference)
		}
	}
}

func TestLexicalBindingsAndControlFlow(t *testing.T) {
	// A parameter can hide a predeclared name; an inner declaration's RHS
	// still sees the old binding. Neither side may emit Go names as SMT names.
	a := source(`func F(true, x0 bool) bool { { true := x0; _ = true }; return true }`)
	b := source(`func F(a, b bool) bool { return func(b bool) bool { return b }(a) }`)
	f, err := gosem.Difference(a, b, "F", "F")
	if err != nil || f.Difference != "(distinct x0 x0)" {
		t.Fatalf("shadowed bindings: %+v, %v", f, err)
	}
	a = source(`func F(stop bool, α, β int64) (out int64) {
		out = α
		if stop { return }
		α, β = β, α
		return α - β
	}`)
	b = source(`func F(c bool, x, y int64) int64 { if c { return x }; return sub(y, x) }
		func sub(a, b int64) int64 { return a - b }`)
	f, err = gosem.Difference(a, b, "F", "F")
	if err != nil || strings.Count(f.Difference, "(bvsub x2 x1)") != 2 || strings.Count(f.Difference, "(ite x0 x1 ") != 2 {
		t.Fatalf("early return or swap lost: %+v, %v", f, err)
	}
	a = source(`func F(c bool, x, y int64) int64 { if c { x, y = y, x }; return x - y }`)
	f, err = gosem.Difference(a, b, "F", "F")
	if err != nil || !strings.Contains(f.Difference, "(ite x0 x2 x1)") || !strings.Contains(f.Difference, "(ite x0 x1 x2)") {
		t.Fatalf("conditional swap lost: %+v, %v", f, err)
	}
}

func TestRejectUnsupportedReachableCode(t *testing.T) {
	identity := source(`func F(x int64) int64 { return x }`)
	for name, decls := range map[string]string{
		"missing":          `func f(x int64) int64 { return x }`,
		"parameter":        `func F(x bool) int64 { return 1 }`,
		"result":           `func F(x int64) bool { return x == 0 }`,
		"multiple":         `func F(x int64) (int64, bool) { return x, true }`,
		"generic":          `func F[T any](x int64) int64 { return x }`,
		"no body":          `func F(x int64) int64`,
		"unknown":          `func F(x int64) int64 { return unknown(x) }`,
		"global":           `var n int64; func F(x int64) int64 { return n + x }`,
		"package constant": `const n = 1; func F(x int64) int64 { return n + x }`,
		"hidden bool":      `const true = false; func F(x int64) int64 { if true { return x }; return 0 }`,
		"hidden int64":     `type int64 uint64; func F(x int64) int64 { return x }`,
		"shadowed call":    `func h(x int64) int64 { return x }; func F(x int64) int64 { h := func(y int64) int64 { return -y }; return h(x) }`,
		"conversion":       `func F(x int64) int64 { return int64(uint32(x)) }`,
		"captured write":   `func F(x int64) int64 { return func() int64 { x++; return x }() }`,
		"discarded panic":  `func F(x int64) int64 { _ = h(x); return x }; func h(x int64) int64 { panic(x) }`,
		"effect":           `func F(x int64) int64 { println(x); return x }`,
		"recursion":        `func F(x int64) int64 { return h(x) }; func h(x int64) int64 { return F(x) }`,
		"division":         `func F(x int64) int64 { return 1 / x }`,
		"remainder":        `func F(x int64) int64 { return x % x }`,
		"signed shift":     `func F(x int64) int64 { return x >> x }`,
		"loop":             `func F(x int64) int64 { for x > 0 { x-- }; return x }`,
		"wide constant":    `func F(x int64) int64 { if 0xffffffffffffffff > 0 { return x }; return 0 }`,
	} {
		t.Run(name, func(t *testing.T) {
			f, err := gosem.Difference(identity, source(decls), "F", "F")
			if err == nil || f.Difference != "" {
				t.Fatalf("accepted %s: %+v, %v", decls, f, err)
			}
		})
	}
}
