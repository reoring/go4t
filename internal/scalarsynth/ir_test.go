package scalarsynth

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify/smt"
)

const pickSource = `package choice
func pick(a Int, b Int) Int { if b < a { a } else { b } }`

const pickHeader = `{"version":2,"kind":"expression","name":"pick",
"inputs":[{"name":"a","type":"i64"},{"name":"b","type":"i64"}],`

const pickIR = pickHeader + `"result":"i64","nodes":[
{"op":"arg","index":0},{"op":"arg","index":1},
{"op":"lt","args":[0,1]},{"op":"select","args":[2,1,0]}],"root":3}`

func TestCompareIR(t *testing.T) {
	if _, err := exec.LookPath("z3"); err != nil {
		t.Skip("z3 not installed")
	}
	const left = `package choice
func pick(a Int, b Int) Int { a }
law either(a Int, b Int) { (pick(a, b) == a) || (pick(a, b) == b) }`
	const rightIR = pickHeader + `"result":"i64","nodes":[{"op":"arg","index":1}],"root":0}`
	const boolIR = pickHeader + `"result":"bool","nodes":[
{"op":"arg","index":0},{"op":"arg","index":1},
{"op":"add","args":[0,1]},{"op":"sub","args":[0,1]},{"op":"lt","args":[2,3]},
{"op":"const","type":"bool","value":true},{"op":"const","type":"bool","value":false},
{"op":"select","args":[4,5,6]}],"root":7}`
	const minIR = pickHeader + `"result":"i64","nodes":[
{"op":"const","type":"i64","value":"-9223372036854775808"}],"root":0}`
	for _, tc := range []struct {
		name, result, source, ir string
		want                     smt.Status
	}{
		{"equivalent reversed comparison", "i64", pickSource, pickIR, smt.UNSAT},
		{"swapped branches", "i64", pickSource, strings.Replace(pickIR, "[2,1,0]", "[2,0,1]", 1), smt.SAT},
		{"different legal projection", "i64", left, rightIR, smt.SAT},
		{"changed source", "i64", strings.Replace(left, "{ a }", "{ b }", 1), rightIR, smt.UNSAT},
		{"signed arithmetic and boolean result", "bool", "package choice\nfunc pick(a Int, b Int) Bool { a + b < a - b }", boolIR, smt.UNSAT},
		{"wrapping literal", "i64", "package choice\nfunc pick(a Int, b Int) Int { 9223372036854775807 + 1 }", minIR, smt.UNSAT},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := contract{ctx: context.Background(), name: "pick", args: []string{"a", "b"}, result: tc.result}
			q, err := compareIR(c, []byte(tc.source), []byte(tc.ir))
			if err != nil {
				t.Fatal(err)
			}
			got := query(c, 0, q)
			if got.Status != tc.want {
				t.Fatalf("comparison = %+v, want %s", got, tc.want)
			}
			if got.Status == smt.SAT && (len(got.Model) != 2 || got.Model[0] == got.Model[1]) {
				t.Fatalf("expected two distinguishing inputs, got %v", got.Model)
			}
		})
	}
}

func TestCompareIRRejectsMalformed(t *testing.T) {
	c := contract{ctx: context.Background(), name: "pick", args: []string{"a", "b"}, result: "i64"}
	for _, tc := range []struct{ old, bad string }{
		{`"version":2`, `"version":1`},
		{`"name":"pick"`, `"name":"other"`},
		{`"name":"b"`, `"name":"a"`},
		{`"type":"i64"`, `"type":"bool"`},
		{`"result":"i64"`, `"result":"bool"`},
		{`"root":3`, `"root":3,"\u0072oot":3`},
		{`"root":3`, `"root":4`},
		{`"root":3`, `"root":2`},
		{`"root":3`, `"root":true`},
		{`,"root":3`, ``},
		{`"index":0`, `"Index":0`},
		{`"index":0`, `"index":0,"index":0`},
		{`"index":0`, `"index":0,"args":[]`},
		{`"index":0`, `"index":null`},
		{`"index":0`, `"index":2`},
		{`"arg","index":0`, `"const","type":"i64","value":0`},
		{`"arg","index":0`, `"const","type":"i64","value":"-0"`},
		{`"arg","index":0`, `"const","type":"i64","value":"9223372036854775808"`},
		{`"lt"`, `"mul"`},
		{`[0,1]`, `[1]`},
		{`[0,1]`, `[0,2]`},
		{`[0,1]`, `[-1,1]`},
		{`[2,1,0]`, `[0,1,0]`},
		{`[2,1,0]`, `[2,1,2]`},
	} {
		data := strings.Replace(pickIR, tc.old, tc.bad, 1)
		if _, err := compareIR(c, []byte(pickSource), []byte(data)); err == nil {
			t.Errorf("accepted IR with %s replaced by %s", tc.old, tc.bad)
		}
	}
	for _, signature := range []string{"other(a Int, b Int) Int", "pick(b Int, a Int) Int", "pick(a Int, b Int) Bool"} {
		source := strings.Replace(pickSource, "pick(a Int, b Int) Int", signature, 1)
		if _, err := compareIR(c, []byte(source), []byte(pickIR)); err == nil {
			t.Errorf("accepted source with signature %s", signature)
		}
	}
}
