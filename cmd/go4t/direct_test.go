package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectGoSidecarTracksBody(t *testing.T) {
	root := toolsModule(t)
	dir := filepath.Join(root, "automode")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const source = `package automode
type reading struct { value int64 }
func above(r reading, baseline int64) bool { return r.value > baseline }
//go4t:verify
func consumptionSpike(value, baseline int64) bool { return above(reading{value}, baseline) }
//go4t:verify
func active(r reading, baseline int64) bool { return above(r, baseline) }
`
	goFile := toolsWrite(t, filepath.Join(dir, "decision.go"), source)
	toolsWrite(t, filepath.Join(root, "laws.gt"), `package checks
import "go:./automode"
law threshold(value Int, baseline Int) { consumptionSpike(value, baseline) == (value > baseline) }
law record(r Reading, baseline Int) { active(r, baseline) == (r.value > baseline) }
`)
	if err := run([]string{"check", root}); err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, goFile, strings.Replace(source, "> baseline", ">= baseline", 1))
	_, stderr, status := toolsCommand(t, root, "", "check", ".")
	if status != 1 || !strings.Contains(stderr, "law threshold:") {
		t.Fatalf("changed Go helper: status=%d, stderr=%s", status, stderr)
	}
}

func TestDirectGoExplicitAliasAndOrdinaryBinding(t *testing.T) {
	root := toolsModule(t)
	t.Setenv("GO4T_CACHE", t.TempDir())
	for _, name := range []string{"rules", "gate"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	toolsWrite(t, filepath.Join(root, "gate", "decision.go"), `package gate
//go4t:verify
func allow(ready bool) bool { return ready }
`)
	file := toolsWrite(t, filepath.Join(root, "rules", "laws.gt"), `package rules
import source "go:../gate"
import "go:strings"
func reader(s String) strings.Reader { strings.newReader(s) }
func allow(ready Bool) Bool { false }
law actual(ready Bool) { source.allow(ready) == ready }
`)
	if err := run([]string{"check", "--full-types", file}); err != nil {
		t.Fatal(err)
	}
	// Build/run use the ordinary binder and must not import Go source as laws.
	if _, err := parseFiles([]string{file}); err == nil || !strings.Contains(err.Error(), `invalid import path "go:../gate"`) {
		t.Fatalf("ordinary loader accepted a sidecar: %v", err)
	}
}

func TestDirectGoResolvesFromEachSidecar(t *testing.T) {
	root := toolsModule(t)
	for name, result := range map[string]string{"left": "true", "right": "false"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, filepath.Join(dir, "gate.go"), "package gate\n//go4t:verify\nfunc allow() bool { return "+result+" }\n")
		toolsWrite(t, filepath.Join(dir, "rules.gt"), `package rules
import "go:./"
func chosen() Bool { allow() }
`)
	}
	toolsWrite(t, filepath.Join(root, "laws.gt"), `package checks
import "left"
import "right"
law leftDecision() { left.chosen() == true }
law rightDecision() { right.chosen() == false }
`)
	if err := run([]string{"check", root}); err != nil {
		t.Fatal(err)
	}
}

func TestDirectGoRejectsUnverifiedBindings(t *testing.T) {
	const verified = `package gate
func helper() bool { return true }
//go4t:verify
func allow() bool { return helper() }
`
	for _, tc := range []struct{ name, goSource, sidecar, want string }{
		{"unmarked", "package gate\nfunc allow() bool { return true }", `import "go:./"
law ok() { allow() == true }`, "no functions marked //go4t:verify"},
		{"transitive helper", verified, `import "go:./"
law ok() { helper() == true }`, "unknown identifier helper"},
		{"qualified helper", verified, `import src "go:./"
law ok() { src.helper() == true }`, "has no exported name helper"},
		{"masked source", verified, `import "go:./"
func allow() Bool { false }
law wrongBody() { allow() == false }`, "ambiguous unqualified name allow"},
		{"unsupported body", "package gate\n//go4t:verify\nfunc allow() bool { println(1); return true }", `import "go:./"
law ok() { allow() == true }`, "UNSUPPORTED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := toolsModule(t)
			toolsWrite(t, filepath.Join(root, "decision.go"), tc.goSource)
			toolsWrite(t, filepath.Join(root, "laws.gt"), "package checks\n"+tc.sidecar+"\n")
			if err := run([]string{"check", root}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("check: %v, want %s", err, tc.want)
			}
		})
	}
}
