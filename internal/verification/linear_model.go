package verification

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify/linear"
)

// Only the checked model supplies identifiers to linearDriver. Histories use
// the original constructor spellings, never Go names or enum ordinals.
type linearProfile struct {
	operations []string
	reply      string
	labels     map[string]bool // true for a constructor with one Int payload
	tagged     bool
}

func resolveLinear(p *types.Program) (linearProfile, error) {
	var profile linearProfile
	owner := p.Modules[len(p.Modules)-1].Path
	var initial, apply *types.FuncInfo
	for id, f := range p.Funcs {
		if p.Owners[id] != owner || f.Constant != nil || f.Decl.Extern != nil || len(f.Scheme.TParams) != 0 || len(f.Scheme.Constraints) != 0 {
			continue
		}
		switch p.ModuleNames[id] {
		case "initial":
			initial = f
		case "apply":
			apply = f
		}
	}
	if initial == nil || apply == nil || len(initial.Scheme.Type.Params) != 0 || len(apply.Scheme.Type.Params) != 2 {
		return profile, errors.New("expected initial() State and apply(State, Operation) (State, reply)")
	}
	state := initial.Scheme.Type.Ret
	sig := apply.Scheme.Type
	entryName := func(t types.Type) string {
		if d := conformanceData(p, t); d != nil && p.Owners[d.Name] == owner {
			return p.ModuleNames[d.Name]
		}
		return ""
	}
	if entryName(state) != "State" || !linearState(p, state, make(map[*types.DataType]bool)) {
		return profile, errors.New("expected an immutable comparable State of Bool, Int, String, enums and nonrecursive records")
	}
	profile.operations = conformanceEnum(p, sig.Params[1])
	if entryName(sig.Params[1]) != "Operation" || len(profile.operations) == 0 {
		return profile, errors.New("expected a nullary Operation enum")
	}
	pair, ok := types.Unalias(sig.Ret).(*types.TApp)
	if entryName(sig.Params[0]) != "State" || !ok || types.Unalias(pair.Fun) != types.Tuple(2) || entryName(pair.Args[0]) != "State" {
		return profile, errors.New("expected apply(State, Operation) (State, reply)")
	}
	reply := types.Unalias(pair.Args[1])
	switch reply {
	case types.Int:
		profile.reply = "Int"
	case types.Bool:
		profile.reply = "Bool"
	default:
		profile.reply = entryName(reply)
		if profile.reply == "" {
			return profile, errors.New("expected Int, Bool or a reply enum or sum declared in the model package")
		}
		data := conformanceData(p, reply)
		profile.labels = make(map[string]bool, len(data.Ctors))
		for _, c := range data.Ctors {
			payload := len(c.Fields) != 0
			if c.FieldNames != nil || payload && (len(data.Ctors) == 1 || len(c.Fields) != 1 || types.Unalias(c.Fields[0]) != types.Int) {
				return profile, errors.New("reply constructors must be nullary or carry one positional Int in a sum")
			}
			profile.labels[p.ModuleNames[c.Name]] = payload
			profile.tagged = profile.tagged || payload
		}
	}
	return profile, laws.CheckModelDependencies(p, []string{initial.Name, apply.Name})
}

// Match the engine's immutable value domain. Go's comparable constraint
// alone would admit a sealed interface hiding a slice.
func linearState(p *types.Program, t types.Type, seen map[*types.DataType]bool) bool {
	switch types.Unalias(t) {
	case types.Bool, types.Int, types.String:
		return true
	}
	d := conformanceData(p, t)
	if d == nil {
		return false
	}
	if valid, known := seen[d]; known {
		return valid
	}
	seen[d] = false
	for _, c := range d.Ctors {
		if len(d.Ctors) > 1 && (len(c.Fields) != 0 || c.FieldNames != nil) {
			return false
		}
		for _, field := range c.Fields {
			if !linearState(p, field, seen) {
				return false
			}
		}
	}
	seen[d] = true
	return true
}

// Do not include decoder errors, field names or observed values in evidence.
// The engine checks identities and boundary ordinals before searching.
func (p linearProfile) invalidHistory(data []byte) string {
	var calls []linear.Call[string, any]
	if contract.DecodeStrict(data, &calls) != nil {
		return "expected a strict JSON array of calls"
	}
	for _, c := range calls {
		if !slices.Contains(p.operations, c.Input) {
			return "expected an Operation constructor as input"
		}
		if (c.Return == nil) != (c.Output == nil) {
			return "return and output must both be present or both be absent"
		}
		if c.Output != nil && !p.matches(*c.Output) {
			return "output does not match the declared reply type"
		}
	}
	return ""
}

func (p linearProfile) matches(value any) bool {
	integer := func(v any) bool {
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		_, err := n.Int64()
		return err == nil
	}
	switch p.reply {
	case "Int":
		return integer(value)
	case "Bool":
		_, ok := value.(bool)
		return ok
	}
	if !p.tagged {
		label, _ := value.(string)
		_, ok := p.labels[label]
		return ok
	}
	obj, _ := value.(map[string]any)
	label, _ := obj["tag"].(string)
	payload, ok := p.labels[label]
	return ok && (!payload && len(obj) == 1 || payload && len(obj) == 2 && integer(obj["value"]))
}
