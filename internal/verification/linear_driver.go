package verification

import (
	"errors"
	"fmt"
	"strings"

	"github.com/reoring/go4t/codegen"
)

// Both phases use the same executable. Only the validated history crosses
// stdin; all constructor bindings and the reply codec come from the model.
func linearDriver(exports codegen.ExportTable, p linearProfile) (string, error) {
	initial, apply := exports.Functions["initial"], exports.Functions["apply"]
	ops := exports.Variants["Operation"]
	if initial == "" || apply == "" || len(ops) != len(p.operations) {
		return "", errors.New("missing linearization model exports")
	}
	var b strings.Builder
	b.WriteString(`package main
import (
 "context"
 "encoding/json"
 "os"
 "strconv"
 candidate "go4trun/candidate"
 "github.com/reoring/go4t/verify/linear"
)
var operations = map[string]candidate.Operation{
`)
	for i, op := range ops {
		if !op.Enum || op.Source != p.operations[i] {
			return "", errors.New("invalid Operation mirror")
		}
		fmt.Fprintf(&b, "%q: candidate.%s,\n", op.Source, op.Name)
	}
	b.WriteString("}\n")
	switch {
	case p.reply == "Int":
		b.WriteString("type reply = int64\n")
	case p.reply == "Bool":
		b.WriteString("type reply = bool\n")
	case p.tagged:
		b.WriteString("type reply struct { Tag string; Value int64 }\n")
	default:
		b.WriteString("type reply = string\n")
	}
	fmt.Fprintf(&b, `func apply(s candidate.State, input string) (candidate.State, reply) {
 pair := candidate.%s(s, operations[input])
`, apply)
	switch {
	case p.tagged:
		b.WriteString("switch v := pair.F1.(type) {\n")
		variants := exports.Variants[p.reply]
		if len(variants) != len(p.labels) {
			return "", errors.New("missing reply constructors")
		}
		for _, v := range variants {
			fmt.Fprintf(&b, "case candidate.%s: return pair.F0, reply{Tag:%q", v.Name, v.Source)
			if p.labels[v.Source] {
				b.WriteString(", Value:v.F0")
			}
			b.WriteString("}\n")
		}
		b.WriteString("default: panic(\"invalid reply constructor\")\n}\n")
	case p.labels != nil:
		b.WriteString("return pair.F0, pair.F1.String()\n")
	default:
		b.WriteString("return pair.F0, pair.F1\n")
	}
	fmt.Fprintf(&b, `}
func run() (r linear.Result) {
 // A model fault is not a history violation. Never print panic arguments.
 defer func() {
  if recover() != nil { r = linear.Result{Outcome: linear.Unknown, Reason: "model execution failed"} }
 }()
 var history []linear.Call[string, reply]
 if json.NewDecoder(os.Stdin).Decode(&history) != nil {
  return linear.Result{Outcome: linear.Unknown, Reason: "cannot decode validated history"}
 }
 configs, err := strconv.Atoi(os.Args[1])
 if err != nil { panic(err) }
 limits := linear.Limits{Configs: configs}
 m := linear.Model[candidate.State, string, reply]{
  Initial: candidate.%s(), Apply: apply, EqualReply: func(a, b reply) bool { return a == b },
 }
 ctx := context.Background()
 if len(os.Args) == 3 { return linear.FirstBad(ctx, m, history, limits) }
 r = linear.Check(ctx, m, history, limits)
 if r.Outcome == linear.Linearizable && linear.Replay(m, history, r.Order) != nil {
  return linear.Result{Outcome: linear.Unknown, Work: r.Work, Reason: "order did not replay"}
 }
 return r
}
func main() {
 if err := json.NewEncoder(os.Stdout).Encode(run()); err != nil { os.Exit(1) }
}
`, initial)
	return b.String(), nil
}
