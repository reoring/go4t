// Package smt checks a translated Go disequality with an optional Z3 executable.
package smt

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/reoring/go4t/verify"
)

const bitVec = "(_ BitVec 64)"

// Solve proves an unsatisfiable disequality. A satisfiable one supplies inputs
// for replay, not a confirmed mismatch between the executable functions.
func Solve(ctx context.Context, f verify.Formula) verify.Report {
	if !singleTerm(f.Difference) {
		return unknown("expected one SMT-LIB term")
	}
	var query strings.Builder
	query.WriteString("(set-logic QF_BV)\n(set-option :produce-models true)\n")
	for i, sort := range f.Sorts {
		if sort != "Bool" && sort != bitVec {
			return unknown(fmt.Sprintf("unsupported sort for x%d: %q", i, sort))
		}
		fmt.Fprintf(&query, "(declare-const x%d %s)\n", i, sort)
	}
	fmt.Fprintf(&query, "(assert %s)\n(check-sat)\n", f.Difference)

	cmd := exec.CommandContext(ctx, "z3", "-in", "-smt2")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return unknown(err.Error())
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return unknown(err.Error())
	}
	if err := cmd.Start(); err != nil {
		return unknown(err.Error())
	}
	reader := bufio.NewReader(out)
	status, queryErr := check(in, reader, query.String(), len(f.Sorts))
	closeErr := in.Close()
	var rest strings.Builder
	_, readErr := io.Copy(&rest, reader)
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return unknown(ctx.Err().Error())
	}
	if stderr.Len() != 0 {
		return unknown(strings.TrimSpace(stderr.String()))
	}
	if err := errors.Join(queryErr, closeErr, readErr, waitErr); err != nil {
		return unknown(err.Error())
	}

	switch status {
	case "unsat":
		if strings.TrimSpace(rest.String()) == "" {
			return verify.Report{Verdict: verify.Proved}
		}
	case "sat":
		if inputs, ok := model(rest.String(), f.Sorts); ok {
			return verify.Report{Verdict: verify.Counterexample, Inputs: inputs}
		}
		return unknown("invalid or incomplete model")
	case "unknown":
		return unknown("unknown")
	}
	return unknown("unexpected solver output")
}

func unknown(reason string) verify.Report {
	return verify.Report{Verdict: verify.Unknown, Reason: "z3: " + reason}
}

// Asking for values after unsat is itself a solver error. Wait for the result
// first, then request every argument, including ones absent from the formula.
func check(in io.Writer, out *bufio.Reader, query string, n int) (string, error) {
	if _, err := io.WriteString(in, query); err != nil {
		return "", err
	}
	line, err := out.ReadString('\n')
	status := strings.TrimSpace(line)
	if err == nil && status == "sat" && n != 0 {
		var request strings.Builder
		request.WriteString("(get-value (")
		for i := range n {
			fmt.Fprintf(&request, " x%d", i)
		}
		request.WriteString("))\n")
		_, err = io.WriteString(in, request.String())
	}
	return status, err
}

// The translation uses simple symbols, not strings, quoted symbols or comments.
// Keep the term inside the assertion; Z3 checks its syntax and Boolean sort.
func singleTerm(term string) bool {
	if strings.ContainsAny(term, ";\"|\x00") {
		return false
	}
	t := tokens(term)
	depth := 0
	for {
		switch t.next() {
		case "":
			return false
		case "(":
			depth++
		case ")":
			depth--
		}
		if depth <= 0 {
			return depth == 0 && t.next() == ""
		}
	}
}

type tokens string

func (t *tokens) next() string {
	s := strings.TrimLeft(string(*t), " \t\r\n")
	n := strings.IndexAny(s, "() \t\r\n")
	if n < 0 {
		n = len(s)
	} else if n == 0 {
		n = 1
	}
	*t = tokens(s[n:])
	return s[:n]
}

func model(text string, sorts []string) ([]any, bool) {
	t := tokens(text)
	if len(sorts) == 0 {
		return []any{}, t.next() == ""
	}
	if t.next() != "(" {
		return nil, false
	}
	inputs := make([]any, len(sorts))
	for i, sort := range sorts {
		if t.next() != "(" || t.next() != "x"+strconv.Itoa(i) {
			return nil, false
		}
		if sort == "Bool" {
			b := t.next()
			if b != "true" && b != "false" {
				return nil, false
			}
			inputs[i] = b == "true"
		} else {
			v, ok := t.bitVector()
			if !ok {
				return nil, false
			}
			inputs[i] = v
		}
		if t.next() != ")" {
			return nil, false
		}
	}
	return inputs, t.next() == ")" && t.next() == ""
}

func (t *tokens) bitVector() (int64, bool) {
	s := t.next()
	var base int
	switch {
	case len(s) == 18 && strings.HasPrefix(s, "#x"):
		base = 16
	case len(s) == 66 && strings.HasPrefix(s, "#b"):
		base = 2
	case s == "(" && t.next() == "_":
		s = t.next()
		if !strings.HasPrefix(s, "bv") || t.next() != "64" || t.next() != ")" {
			return 0, false
		}
		base = 10
	default:
		return 0, false
	}
	bits, err := strconv.ParseUint(s[2:], base, 64)
	return int64(bits), err == nil
}
