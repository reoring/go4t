package testprobe

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

type ampPlan struct {
	source, cut, invoke, client string
	harness, hooks, object      string
	target, peer                string
	cases                       []ampCase
}

type ampCase struct {
	name     string
	preserve bool
	body     []string
}

func ampIdent(s string) bool { return s != "_" && token.IsIdentifier(s) }

func ampPath(s string) bool {
	for _, part := range strings.Split(s, ".") {
		if !ampIdent(part) {
			return false
		}
	}
	return true
}

func parseAmpPlan(data []byte) (*ampPlan, error) {
	p := new(ampPlan)
	headers := make(map[string][]string)
	names := make(map[string]bool)
	for i, line := range strings.Split(string(data), "\n") {
		words := strings.Fields(line)
		if len(words) == 0 {
			continue
		}
		key := words[0]
		if key == "case" {
			if len(words) != 3 || !ampIdent(words[1]) || names[words[1]] || (words[2] != "preserve" && words[2] != "withdraw") {
				return nil, fmt.Errorf("amplify: invalid or duplicate case at line %d", i+1)
			}
			names[words[1]] = true
			p.cases = append(p.cases, ampCase{name: words[1], preserve: words[2] == "preserve"})
		} else if len(p.cases) == 0 {
			if _, ok := headers[key]; ok {
				return nil, fmt.Errorf("amplify: duplicate header at line %d", i+1)
			}
			headers[key] = words[1:]
		} else {
			c := &p.cases[len(p.cases)-1]
			c.body = append(c.body, line)
		}
	}
	if len(headers) != 6 || len(headers["source"]) != 1 || len(headers["cut"]) != 1 || len(headers["invoke"]) != 1 ||
		len(headers["client"]) != 1 || len(headers["track"]) != 3 || len(headers["watch"]) != 2 {
		return nil, fmt.Errorf("amplify: expected source, cut, invoke, client, track and watch headers")
	}
	p.source, p.cut = headers["source"][0], headers["cut"][0]
	p.invoke, p.client = headers["invoke"][0], headers["client"][0]
	track := headers["track"]
	p.harness, p.hooks, p.object = track[0], track[1], track[2]
	p.target, p.peer = headers["watch"][0], headers["watch"][1]
	if !ampIdent(p.source) || !strings.HasPrefix(p.source, "Test") || !ampPath(p.cut) || !ampIdent(p.invoke) || !ampPath(p.client) {
		return nil, fmt.Errorf("amplify: invalid source, cut, invoke or client")
	}
	object, ptr := strings.CutPrefix(p.object, "*")
	if !ampIdent(p.harness) || p.harness == p.source || !ampIdent(p.hooks) || !ptr || strings.Count(object, ".") > 1 || !ampPath(object) {
		return nil, fmt.Errorf("amplify: expected track FUNCTION HOOKS *TYPE")
	}
	if !ampIdent(p.target) || !ampIdent(p.peer) || p.target == p.peer {
		return nil, fmt.Errorf("amplify: watch requires two distinct object names")
	}
	if len(p.cases) == 0 {
		return nil, fmt.Errorf("amplify: expected at least one case")
	}
	for i := range p.cases {
		c := &p.cases[i]
		for j, line := range c.body {
			words := strings.Fields(line)
			if words[0] == "update" {
				if len(words) != 2 || (words[1] != p.target && words[1] != p.peer) {
					return nil, fmt.Errorf("amplify: expected update of a watched object in case %d", i+1)
				}
				c.body[j] = fmt.Sprintf("go4tAmplifyUpdate(go4tAmpTest, ctx, %s, %s)", p.client, words[1])
			}
		}
		// Parse each fragment independently: a case must not close its block,
		// supply a second invocation, or consist only of whitespace/comments.
		src := "package p\nfunc _() {\n" + strings.Join(c.body, "\n") + "\n}"
		f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
		if err != nil || len(f.Decls) != 1 {
			return nil, fmt.Errorf("amplify: invalid Go in case %d", i+1)
		}
		body := f.Decls[0].(*ast.FuncDecl).Body
		nonempty := false
		for _, stmt := range body.List {
			if _, empty := stmt.(*ast.EmptyStmt); !empty {
				nonempty = true
			}
		}
		if !nonempty || len(ampCalls(body, p.invoke)) != 0 {
			return nil, fmt.Errorf("amplify: expected a nonempty mutation without the action in case %d", i+1)
		}
	}
	return p, nil
}
