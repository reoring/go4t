package verification

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
)

// Both packages have identical value mirrors: the only change is an arm in
// step. Check that before converting either the records or the event enum.
func diagnosisDriver(base, variant codegen.ExportTable, req DiagnosisRequest, fields []diagnosisField) (string, error) {
	initial, step := base.Functions["initial"], base.Functions["step"]
	otherInitial, otherStep := variant.Functions["initial"], variant.Functions["step"]
	if initial == "" || step == "" || otherInitial == "" || otherStep == "" {
		return "", errors.New("missing paired model entry point")
	}
	events, record := base.Variants["Event"], base.Records["State"]
	if !slices.Equal(events, variant.Variants["Event"]) || !slices.Equal(record, variant.Records["State"]) || len(record) != len(fields) {
		return "", errors.New("inconsistent paired model mirrors")
	}
	var b strings.Builder
	b.WriteString(driver.Head + `import (
 variant "go4trun/variant"
 "github.com/reoring/go4t/verify/mutation"
)
var alphabet = []candidate.Event{`)
	var site string
	for _, e := range events {
		if !e.Enum {
			return "", errors.New("diagnosis requires a nullary Event enum")
		}
		fmt.Fprintf(&b, "candidate.%s,", e.Name)
		if e.Source == req.Site {
			site = e.Name
		}
	}
	if site == "" {
		return "", errors.New("unknown mutation event")
	}
	fmt.Fprintf(&b, `}
const site = candidate.%s
var limits = verify.Limits{States:%d,Depth:%d,Timeout:%d}
func initial() (candidate.State,candidate.State) { return candidate.%s(),candidate.State(variant.%s()) }
func step(a,b candidate.State, e candidate.Event) (candidate.State,candidate.State) {
 return candidate.%s(a,e), candidate.State(variant.%s(variant.State(b),variant.Event(e)))
}
func read(s candidate.State) candidate.State { return candidate.State{`, site, req.Limits.States, req.Limits.Depth, req.Limits.Timeout, initial, otherInitial, step, otherStep)
	for i, f := range record {
		if f.Type != "int64" && f.Type != "bool" && f.Type != "string" {
			return "", errors.New("diagnosis requires State fields of Int, Bool or String")
		}
		if fields[i].read {
			fmt.Fprintf(&b, "%s:s.%s,", f.Name, f.Name)
		}
	}
	b.WriteString("} }\nfunc changed(a,b candidate.State) (names []string) {\n")
	for i, f := range record {
		fmt.Fprintf(&b, "if a.%s != b.%s { names = append(names,%q) }\n", f.Name, f.Name, fields[i].name)
	}
	b.WriteString("return names\n}\nfunc check(a,b candidate.State) (bool,bool) { return ")
	var a, v []string
	for _, name := range req.Properties {
		left, right := base.Functions[name], variant.Functions[name]
		if left == "" || right == "" {
			return "", fmt.Errorf("missing paired invariant %q", name)
		}
		a = append(a, "candidate."+left+"(a)")
		v = append(v, "variant."+right+"(variant.State(b))")
	}
	b.WriteString(strings.Join(a, " && ") + "," + strings.Join(v, " && ") + " }\n")
	b.WriteString(pairedProbe)
	return b.String(), nil
}

const pairedProbe = `
func main() {
 var in mutation.ProbeRequest
 if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil { panic(err) }
 model := mutation.Paired[candidate.State,candidate.Event]{
  Initial:initial, Alphabet:alphabet, Site:site, Step:step, Read:read, Check:check, ChangedFields:changed,
 }
 if err := json.NewEncoder(os.Stdout).Encode(model.Analyze(in,limits)); err != nil { panic(err) }
}
`
