package recipe

import (
	"fmt"
	"go/format"
	"go/token"

	"github.com/reoring/go4t/codegen"
)

func (b machineBinding) adapter(exports codegen.ExportTable) ([]byte, error) {
	if err := b.checkMirrors(exports); err != nil {
		return nil, err
	}
	imports := `"github.com/reoring/go4t/controller/history"
 "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
 "k8s.io/apimachinery/pkg/runtime/schema"`
	if b.ConfigMap != nil {
		imports += "\n " + ownedImport
	}
	src := reconciler("operator", imports)
	fmt.Fprintf(src, `func Object() *unstructured.Unstructured {
 obj := &unstructured.Unstructured{}
 obj.SetGroupVersionKind(schema.GroupVersionKind{Group: %q, Version: %q, Kind: %q})
 return obj
}

var eventCodes = map[byte]Event{
`, machineGroup, machineVersion, b.Kind)
	// Emit in declaration order but bind each code by its source constructor.
	for _, v := range exports.Variants["Event"] {
		code := b.Events[v.Source]
		if len(code) != 1 {
			return nil, fmt.Errorf("missing or invalid event code for %q", v.Source)
		}
		fmt.Fprintf(src, " %q: %s,\n", code[0], v.Name)
	}
	fmt.Fprintf(src, `}

func Project(events string) (State, error) {
 return history.Replay(events, %s(), eventCodes, %s)
}

var binding = history.Binding{
 New: Object,
 Phase: func(events string) (string, error) {
  state, err := Project(events)
  if err != nil { return "", err }
  return state.String(), nil
 },
`, exports.Functions["initial"], exports.Functions["step"])
	if cm := b.ConfigMap; cm != nil {
		fmt.Fprintf(src, " Child: &history.ConfigMap{When: %q, Key: %q, Decide: choose},\n", cm.When, cm.Key)
	}
	src.WriteString("}\n")
	if b.ConfigMap != nil {
		writeChoose(src, exports, exports.Functions["decide"])
	}
	return format.Source([]byte(src.String()))
}

// Resolve exact source roles, not similarly named Go exports. The consuming
// module checks the actual Go types and collisions with adapter declarations.
func (b machineBinding) checkMirrors(exports codegen.ExportTable) error {
	seen := make(map[string]bool)
	claim := func(name string) bool {
		if seen[name] || !token.IsIdentifier(name) || !token.IsExported(name) {
			return false
		}
		seen[name] = true
		return true
	}
	functions := []string{"initial", "step"}
	if b.ConfigMap != nil {
		functions = append(functions, "decide")
	}
	for _, role := range functions {
		if !claim(exports.Functions[role]) {
			return fmt.Errorf("invalid or missing Go export for %q", role)
		}
	}
	checkEnum := func(typ string, required ...string) error {
		variants := exports.Variants[typ]
		if len(variants) == 0 || len(required) != 0 && len(variants) != len(required) {
			return fmt.Errorf("%s mirror does not cover its domain", typ)
		}
		sources := make(map[string]bool, len(variants))
		for _, v := range variants {
			if !v.Enum || !claim(v.Name) || !token.IsIdentifier(v.Source) || !token.IsExported(v.Source) || sources[v.Source] {
				return fmt.Errorf("invalid %s mirror for constructor %q", typ, v.Source)
			}
			sources[v.Source] = true
		}
		for _, name := range required {
			if !sources[name] {
				return fmt.Errorf("missing %s mirror for constructor %q", typ, name)
			}
		}
		if typ == "State" && b.ConfigMap != nil && !sources[b.ConfigMap.When] {
			return fmt.Errorf("missing State mirror for constructor %q", b.ConfigMap.When)
		}
		return nil
	}
	if err := checkEnum("State"); err != nil {
		return err
	}
	if err := checkEnum("Event"); err != nil {
		return err
	}
	if len(exports.Variants["Event"]) != len(b.Events) {
		return fmt.Errorf("Event mirror does not cover the bound alphabet")
	}
	if b.ConfigMap == nil {
		return nil
	}
	// A partial conversion switch still type-checks. Require the full runtime ABI.
	if err := checkEnum("Child", "Missing", "Foreign", "Terminating", "Drifted", "Current"); err != nil {
		return err
	}
	return checkEnum("Action", "Noop", "Create", "Blocked", "Wait", "PatchKey")
}
