package recipe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/internal/machinesynth"
)

// Compile exactly the package destined for the caller, including its runtime
// dependencies. The temporary test is never published. A skipped test or a
// successful go command that ran no comparison is not evidence.
func (b machineBinding) verifyOperator(ctx context.Context, dir string, exports codegen.ExportTable, ir machinesynth.FiniteIR) error {
	probe, err := b.probe(exports, ir)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "machine_test.go")
	if err := driver.WriteNew(path, probe); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "go", "test", "-mod=readonly", "-json", "-count=1", "-run=^TestGo4tMachine$", ".")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if remove := os.Remove(path); remove != nil {
		return remove
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("check generated operator: %w\n%s%s", err, stderr.Bytes(), stdout.Bytes())
	}
	dec := json.NewDecoder(&stdout)
	for dec.More() {
		var event struct{ Action, Test string }
		if err := dec.Decode(&event); err != nil {
			return err
		}
		if event.Test == "TestGo4tMachine" && event.Action == "pass" {
			return nil
		}
	}
	return fmt.Errorf("operator comparison did not run")
}

func (b machineBinding) probe(exports codegen.ExportTable, ir machinesynth.FiniteIR) ([]byte, error) {
	var src strings.Builder
	src.WriteString(`package operator
import "testing"
func TestGo4tMachine(t *testing.T) {
`)
	for _, domain := range []struct {
		typ   string
		names []string
	}{{"State", ir.Types.State}, {"Event", ir.Types.Event}} {
		variants := exports.Variants[domain.typ]
		if len(variants) != len(domain.names) {
			return nil, fmt.Errorf("incomplete %s export", domain.typ)
		}
		fmt.Fprintf(&src, " values%s := map[string]%s{", domain.typ, domain.typ)
		for i, v := range variants {
			if v.Source != domain.names[i] {
				return nil, fmt.Errorf("expected %s constructor %q, got %q", domain.typ, domain.names[i], v.Source)
			}
			fmt.Fprintf(&src, "%q:%s,", v.Source, v.Name)
		}
		fmt.Fprintf(&src, "}\n for name, value := range values%s { if value.String() != name { t.Fatal(\"incorrect mirror\",name,value) } }\n", domain.typ)
	}
	fmt.Fprintf(&src, ` gvk := Object().GroupVersionKind()
 if gvk.Group != %q || gvk.Version != %q || gvk.Kind != %q { t.Fatal("wrong object kind",gvk) }
 if %s().String() != %q { t.Fatal("wrong initial state") }
 check := func(path, want string) {
   got, err := Project(path)
   if err != nil || got.String() != want { t.Fatalf("Project(%%q): %%v %%v, want %%s",path,got,err,want) }
   phase, err := binding.Phase(path)
   if err != nil || phase != want { t.Fatalf("phase(%%q): %%q %%v, want %%s",path,phase,err,want) }
 }
 check("", %q)
`, machineGroup, machineVersion, b.Kind, exports.Functions["initial"], ir.Machine.Initial, ir.Machine.Initial)
	if cm := b.ConfigMap; cm != nil {
		fmt.Fprintf(&src, " if binding.Child == nil || binding.Child.When != %q || binding.Child.Key != %q || binding.Child.Decide == nil { t.Fatal(\"wrong child sink\") }\n", cm.When, cm.Key)
	} else {
		src.WriteString(" if binding.Child != nil { t.Fatal(\"unexpected child sink\") }\n")
	}
	// A unique total table cannot have an unreachable state: its outgoing
	// rows could otherwise be changed freely. Exercise the wire encoding on
	// one shortest prefix for every source state, not only the goal path.
	paths := map[string]string{ir.Machine.Initial: ""}
	queue := []string{ir.Machine.Initial}
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		for _, row := range ir.Rows {
			if row[0] != s {
				continue
			}
			if _, ok := paths[row[2]]; !ok {
				paths[row[2]] = paths[s] + b.Events[row[1]]
				queue = append(queue, row[2])
			}
		}
	}
	for _, row := range ir.Rows {
		path, ok := paths[row[0]]
		if !ok {
			return nil, fmt.Errorf("no path to state %q", row[0])
		}
		fmt.Fprintf(&src, " if got := %s(valuesState[%q],valuesEvent[%q]); got.String() != %q { t.Fatal(\"step mismatch\",%q,%q,got) }\n check(%q,%q)\n", exports.Functions["step"], row[0], row[1], row[2], row[0], row[1], path+b.Events[row[1]], row[2])
	}
	src.WriteString("}\n")
	return []byte(src.String()), nil
}
