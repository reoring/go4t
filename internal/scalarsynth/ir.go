package scalarsynth

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/reoring/go4t/ast"
	wire "github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/parser"
)

func encode(c contract, root *expr) ([]byte, error) {
	type node = map[string]any
	inputs := make([]node, len(c.args))
	for i, name := range c.args {
		inputs[i] = node{"name": name, "type": "i64"}
	}
	var nodes []node
	ids := map[*expr]int{}
	var visit func(*expr) int
	visit = func(e *expr) int {
		if id, ok := ids[e]; ok {
			return id
		}
		var n node
		switch e.Op {
		case "field":
			n = node{"op": "arg", "index": e.N}
		case "const":
			n = node{"op": "const", "type": "i64", "value": strconv.FormatInt(e.N, 10)}
			if e.Type == "Bool" {
				n = node{"op": "const", "type": "bool", "value": e.N != 0}
			}
		default:
			args := []int{visit(e.A), visit(e.B)}
			if e.C != nil {
				args = append(args, visit(e.C))
			}
			op := map[string]string{"ite": "select", "<": "lt", "+": "add", "-": "sub"}[e.Op]
			n = node{"op": op, "args": args}
		}
		id := len(nodes)
		ids[e] = id
		nodes = append(nodes, n)
		return id
	}
	id := visit(root)
	return json.MarshalIndent(node{"version": 2, "kind": "expression", "name": c.name,
		"inputs": inputs, "result": c.result, "nodes": nodes, "root": id}, "", "  ")
}

// compareIR compares the two artifacts, not their satisfaction of the laws:
// even two legal choices for synth any must agree on every input.
func compareIR(c contract, source, data []byte) (string, error) {
	body, err := sourceBodyTerm(c, source)
	if err != nil {
		return "", err
	}
	var ir struct {
		Version int    `json:"version"`
		Kind    string `json:"kind"`
		Name    string `json:"name"`
		Inputs  []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"inputs"`
		Result string   `json:"result"`
		Nodes  []irNode `json:"nodes"`
		Root   *int     `json:"root"`
	}
	if err := wire.DecodeStrict(data, &ir); err != nil {
		return "", fmt.Errorf("INVALID: expression IR: %w", err)
	}
	if ir.Version != 2 || ir.Kind != "expression" || ir.Name != c.name || ir.Result != c.result || len(ir.Inputs) != len(c.args) {
		return "", fmt.Errorf("INVALID: expected expression IR v2 for %s with matching signature", c.name)
	}
	for i, p := range ir.Inputs {
		if p.Name != c.args[i] || p.Type != "i64" {
			return "", fmt.Errorf("INVALID: expression IR input %d must be %s i64", i, c.args[i])
		}
	}
	if len(ir.Nodes) > 65536 || ir.Root == nil || *ir.Root < 0 || *ir.Root >= len(ir.Nodes) {
		return "", fmt.Errorf("INVALID: expression IR graph size or root")
	}

	// Bind each node once, in topological order. Inlining a shared operand at
	// every use can expand a linear DAG into an exponential expression.
	var b strings.Builder
	types := make([]string, len(ir.Nodes))
	for i := range ir.Nodes {
		fmt.Fprintf(&b, "(let ((n%d ", i)
		n := &ir.Nodes[i]
		types[i], err = n.lower(&b, len(ir.Inputs), types[:i])
		if err != nil {
			return "", fmt.Errorf("expression IR node %d: %w", i, err)
		}
		// Even a shared or unselected subtree must be bounded. A generated
		// path has at most MaxDepth selects, a comparison and a sum.
		for _, j := range n.Args {
			n.height = max(n.height, ir.Nodes[j].height+1)
		}
		if n.height > MaxDepth+2 {
			return "", fmt.Errorf("INVALID: expression IR node %d exceeds scalar depth", i)
		}
		b.WriteString(")) ")
	}
	if types[*ir.Root] != ir.Result {
		return "", fmt.Errorf("INVALID: expression IR root has type %s, want %s", types[*ir.Root], ir.Result)
	}
	fmt.Fprintf(&b, "(distinct %s n%d)", body, *ir.Root)
	for range ir.Nodes {
		b.WriteByte(')')
	}
	return b.String(), nil
}

// The ordinary program is checked during certification. Reparse the bytes
// here rather than borrowing the function or its body from the request.
func sourceBodyTerm(c contract, source []byte) (string, error) {
	file, err := parser.Parse(string(source))
	if err != nil {
		return "", fmt.Errorf("INVALID: generated source: %w", err)
	}
	var target *ast.FuncDecl
	for _, d := range file.Decls {
		if f, ok := d.(*ast.FuncDecl); ok {
			if target != nil || f.Name != c.name {
				return "", fmt.Errorf("INVALID: expected only function %s in generated source", c.name)
			}
			target = f
		}
	}
	if target == nil || target.Body == nil || len(target.TParams) != 0 || len(target.Params) != len(c.args) ||
		map[string]string{"Int": "i64", "Bool": "bool"}[scalar(target.Ret)] != c.result {
		return "", fmt.Errorf("INVALID: missing body or mismatched signature for %s", c.name)
	}
	for i, p := range target.Params {
		if p.Name != c.args[i] || scalar(p.Type) != "Int" {
			return "", fmt.Errorf("INVALID: source parameter %d must be %s Int", i, c.args[i])
		}
	}
	if len(target.Body.Stmts) != 0 {
		return "", fmt.Errorf("UNSUPPORTED: expected a single scalar expression in %s", c.name)
	}
	return lowerExpr(target.Body.Result, c.args, false)
}

// DecodeStrict rejects nulls and unknown or repeated keys. Preserve absence
// separately from zero for the fields specific to each node shape.
type irNode struct {
	Op     string  `json:"op"`
	Index  *int    `json:"index"`
	Type   *string `json:"type"`
	Value  any     `json:"value"`
	Args   []int   `json:"args"`
	height int     // computed only after validating every incoming edge
}

var irBinary = map[string]string{"lt": "bvslt", "add": "bvadd", "sub": "bvsub"}

// Interpret the encoder's scalar subset of Expression IR v2 directly. Only
// earlier nodes are in scope, including when validating an unselected arm.
func (n *irNode) lower(b *strings.Builder, inputs int, prev []string) (string, error) {
	switch n.Op {
	case "arg":
		if n.Index == nil || *n.Index < 0 || *n.Index >= inputs || n.Type != nil || n.Value != nil || n.Args != nil {
			return "", fmt.Errorf("INVALID: expected an in-range argument index only")
		}
		fmt.Fprintf(b, "x%d", *n.Index)
		return "i64", nil
	case "const":
		if n.Type == nil || n.Index != nil || n.Args != nil {
			return "", fmt.Errorf("INVALID: expected constant type and value only")
		}
		switch v := n.Value.(type) {
		case bool:
			if *n.Type == "bool" {
				b.WriteString(strconv.FormatBool(v))
				return "bool", nil
			}
		case string:
			if i, err := strconv.ParseInt(v, 10, 64); err == nil && *n.Type == "i64" && strconv.FormatInt(i, 10) == v {
				b.WriteString(bits(i))
				return "i64", nil
			}
		}
		return "", fmt.Errorf("INVALID: expected a boolean or canonical signed i64 string")
	}
	a := n.Args
	if n.Op == "" || a == nil || n.Index != nil || n.Type != nil || n.Value != nil {
		return "", fmt.Errorf("INVALID: expected operator and args only")
	}
	for _, j := range a {
		if j < 0 || j >= len(prev) {
			return "", fmt.Errorf("INVALID: expected backward edge, got %d", j)
		}
	}
	if n.Op == "select" {
		if len(a) != 3 || prev[a[0]] != "bool" || prev[a[1]] != prev[a[2]] {
			return "", fmt.Errorf("INVALID: select requires a boolean and two arms of the same type")
		}
		fmt.Fprintf(b, "(ite n%d n%d n%d)", a[0], a[1], a[2])
		return prev[a[1]], nil
	}
	op, ok := irBinary[n.Op]
	if !ok {
		return "", fmt.Errorf("UNSUPPORTED: scalar operator %q", n.Op)
	}
	if len(a) != 2 || prev[a[0]] != "i64" || prev[a[1]] != "i64" {
		return "", fmt.Errorf("INVALID: %s requires two i64 operands", n.Op)
	}
	fmt.Fprintf(b, "(%s n%d n%d)", op, a[0], a[1])
	if n.Op == "lt" {
		return "bool", nil
	}
	return "i64", nil
}
