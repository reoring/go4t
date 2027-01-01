package scalarbundle

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

func request(t *testing.T, text string) *synth.Input {
	t.Helper()
	f, err := parser.ParseSynth(text)
	if err != nil {
		t.Fatal(err)
	}
	in, err := synth.CheckInput(f)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestRecheckRebuildsEvidence(t *testing.T) {
	if _, err := exec.LookPath("z3"); err != nil {
		t.Skip("requires Z3")
	}
	ctx := context.Background()
	const text = `package example
synth any func pick(x Int, y Int) Int
spec pick(a Int, b Int) Int { result == a || result == b }
law same(a Int, b Int) requires a == b { pick(a,b) == a } proof { refl }
invariant first(x Int, y Int) { pick(x,y) == x }`
	in := request(t, text)
	producer := Tools{Compiler: "producer", Go: "go1.22", Z3: "z3"}
	checker := Tools{Compiler: "checker", Go: "go1.27", Z3: "z3"}
	original, err := Generate(ctx, in, 0, producer)
	if err != nil {
		t.Fatal(err)
	}
	output, err := Recheck(ctx, in, original, checker)
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct {
		Outcome           string `json:"outcome"`
		Producer, Checker Tools
		Digest            string `json:"report_sha256"`
	}
	if json.Unmarshal(output, &receipt) != nil || receipt.Outcome != "RECHECKED" || receipt.Checker != checker || receipt.Producer != producer || receipt.Digest != digest(original.Report) {
		t.Fatalf("wrong recheck identity: %s", output)
	}
	if out, err := Recheck(ctx, request(t, text+"\n"), original, checker); err == nil || out != nil || !strings.Contains(err.Error(), "input digest") {
		t.Fatalf("wrong input accepted: %v %s", err, out)
	}

	// All three source mutations still pass an ordinary law check. They
	// must fail when measured against the original input, even after rehashing.
	mutateSource := func(t *testing.T, change string) []byte {
		t.Helper()
		f, err := parser.Parse(string(original.Source))
		if err != nil {
			t.Fatal(err)
		}
		var decls []ast.Decl
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.LawDecl:
				if d.Name == "same" {
					if change == "law" {
						continue
					}
					if change == "guard" {
						d.Requires = nil
					}
				}
			case *ast.ProofDecl:
				if d.Name == "same" {
					if change == "law" {
						continue
					}
					if change == "proof" {
						d.Body = &ast.TAuto{}
					}
				}
			}
			decls = append(decls, d)
		}
		f.Decls = decls
		data := format.File(f)
		f, err = parser.Parse(string(data))
		if err != nil {
			t.Fatal(err)
		}
		mods, err := modules.LoadStandalone(f)
		if err != nil {
			t.Fatal(err)
		}
		p, err := types.Check(mods)
		if err != nil {
			t.Fatal(err)
		}
		if failures := laws.CheckProgram(p); len(failures) != 0 {
			t.Fatal(failures[0])
		}
		return data
	}
	for _, change := range []string{"law", "guard", "proof", "other-legal-ir", "weaker-spec", "omit-spec", "saved-script", "missing-independent", "unearned-uniqueness", "missing-proof-check", "subject", "method", "role", "version", "profile", "limit"} {
		t.Run(change, func(t *testing.T) {
			files := original
			var r report
			if err := json.Unmarshal(original.Report, &r); err != nil {
				t.Fatal(err)
			}
			switch change {
			case "law", "guard", "proof":
				files.Source = mutateSource(t, change)
			case "other-legal-ir":
				files.IR = bytes.Replace(files.IR, []byte(`"index": 0`), []byte(`"index": 1`), 1)
			case "weaker-spec":
				files.Spec = []byte("package example\nsynth any func pick(x Int, y Int) Int\nspec pick(x Int, y Int) Int { result == result }\n")
			case "omit-spec":
				files.Spec = nil
			case "saved-script":
				files.Evidence = []byte("(set-logic QF_BV)\n(assert false)\n(check-sat)\n")
			case "missing-independent":
				r.Checks = slices.DeleteFunc(r.Checks, func(c claim) bool { return c.Kind == "independent" })
			case "unearned-uniqueness":
				r.Checks = append(r.Checks, claim{Kind: "uniqueness", Verdict: "PROVED"})
			case "missing-proof-check":
				r.Checks = slices.DeleteFunc(r.Checks, func(c claim) bool { return c.Kind == "source-proof" })
			case "subject":
				r.Checks[1].Subject = "another"
			case "method":
				r.Checks[1].Method = "TESTED"
			case "role":
				r.Requirements[0].Role = "invariant"
			case "version":
				r.Version = 1
			case "profile":
				r.Profile = "history"
			case "limit":
				r.Limits.Visits++
			}
			r.Artifacts = artifacts(r.Target, files)
			files.Report, err = jsonBytes(r)
			if err != nil || bytes.Equal(files.Report, original.Report) {
				t.Fatalf("mutation not applied: %v", err)
			}
			out, err := Recheck(ctx, in, files, checker)
			if err == nil || out != nil || strings.Contains(err.Error(), "digest mismatch") {
				t.Fatalf("redigested %s: %s %v", change, out, err)
			}
		})
	}
}

func TestRejectMalformedManifestBeforeSolving(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	in := request(t, `spec f(x Int) Int { result == x }`)
	for _, data := range []string{`{"version":2,"version":1}`, `{"profile":null}`, `{"Version":2}`, `{"version":2,"other":false}`, `{} {}`} {
		if out, err := Recheck(context.Background(), in, Files{Report: []byte(data)}, Tools{}); out != nil || err == nil || !strings.Contains(err.Error(), "invalid report.json") {
			t.Errorf("accepted invalid report or invoked solver: %s: %v", data, err)
		}
	}
}
