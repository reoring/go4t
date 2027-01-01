package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSynthesisInputIsNeverExecutable(t *testing.T) {
	dir := toolsModule(t)
	for _, src := range []string{
		`spec choose(a Int, b Int) Int { result == a || result == b }`,
		`package choice
synth any func choose(a Int, b Int) Int
law first(x Int, y Int) { choose(x, y) == x }`,
	} {
		file := toolsWrite(t, filepath.Join(dir, "request.gt"), src)
		for _, args := range [][]string{{"check", file}, {"check", dir}, {"build", "--emit-go", "generated", "--package", "choice", file}, {"run", file}, {"eval", "choose(1, 2)", file}} {
			out, diag, status := toolsCommand(t, dir, "", args...)
			if status == 0 || out != "" || !strings.Contains(diag, "unresolved") {
				t.Errorf("%v: %d %q %q", args, status, out, diag)
			}
		}
		out, diag, status := toolsCommand(t, dir, "", "synth", file, "-o", "solved.gt")
		if status == 0 || out != "" || !strings.Contains(diag, "UNSUPPORTED") {
			t.Fatalf("unavailable engine: %d %q %q", status, out, diag)
		}
		for _, name := range []string{"generated", "solved.gt"} {
			if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				t.Fatalf("unexpected output %s: %v", name, err)
			}
		}
	}
}

func TestSynthesisFormatThenCheck(t *testing.T) {
	dir := t.TempDir()
	file := toolsWrite(t, filepath.Join(dir, "request.gt"), `package choice
synth any func choose(a Int,b Int) Int
spec choose(x Int,y Int) Int { x < y => result==y; x>=y => result==x }
// Independent check.
invariant stable(x Int,y Int) requires x>=0 requires y>=0 {choose(x,y)>=0} proof { auto }`)
	for _, mode := range []string{"-w", "-l"} {
		if out, diag, status := toolsCommand(t, dir, "", "fmt", mode, file); status != 0 || out != "" {
			t.Fatalf("fmt %s: %d %s %s", mode, status, out, diag)
		}
	}
	out, diag, status := toolsCommand(t, dir, "", "synth", file)
	if status == 0 || out != "" || !strings.Contains(diag, "--bundle") {
		t.Fatalf("formatted scalar input did not direct the caller to --bundle: %d %s %s", status, out, diag)
	}
}
