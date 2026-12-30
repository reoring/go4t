package verification

import (
	"errors"
	"fmt"
	"strings"

	"github.com/reoring/go4t/codegen"
)

// All phases use the same executable. Stdin carries the validated history
// and optionally a certificate, never constructor bindings or executable code.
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
type response struct {
 linear.Result
 Evidence *linear.CoreEvidence
 Checked bool
}
func run() (r response) {
 // A model fault is not a history violation. Never print panic arguments.
 defer func() {
  if recover() != nil { r = response{Result: linear.Result{Outcome: linear.Unknown, Reason: "model execution failed"}} }
 }()
 dec := json.NewDecoder(os.Stdin)
 var history []linear.Call[string, reply]
 if dec.Decode(&history) != nil {
  return response{Result: linear.Result{Outcome: linear.Unknown, Reason: "cannot decode validated history"}}
 }
 configs, err := strconv.Atoi(os.Args[1])
 if err != nil { panic(err) }
 limits := linear.Limits{Configs: configs}
 m := linear.Model[candidate.State, string, reply]{
  Initial: candidate.%s(), Apply: apply, EqualReply: func(a, b reply) bool { return a == b },
 }
 ctx := context.Background()
 mode := ""
 if len(os.Args) == 3 { mode = os.Args[2] }
 switch mode {
 case "prefix":
  r.Result = linear.FirstBad(ctx, m, history, limits)
  return r
 case "core":
  c := linear.ConflictCore(ctx, m, history, limits)
  r.Result = c.Result
  if c.Outcome == linear.NonLinearizable { r.Evidence = &c.CoreEvidence }
 case "check-core":
  var c linear.Core
  if err := dec.Decode(&c); err != nil { panic(err) }
  if err := linear.ValidateCore(ctx, m, history, c, limits); err != nil {
   r.Reason = err.Error()
   return r
  }
  r.Checked = true
  return r
 case "":
  r.Result = linear.Check(ctx, m, history, limits)
 default:
  panic("unknown mode")
 }
 if r.Outcome == linear.Linearizable && linear.Replay(m, history, r.Order) != nil {
  return response{Result: linear.Result{Outcome: linear.Unknown, Work: r.Work, Reason: "order did not replay"}}
 }
 return r
}
func main() {
 if err := json.NewEncoder(os.Stdout).Encode(run()); err != nil { os.Exit(1) }
}
`, initial)
	return b.String(), nil
}
