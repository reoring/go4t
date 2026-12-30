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
func diagnosisDriver(base, variant codegen.ExportTable, req DiagnosisRequest, fields []string) (string, error) {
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
 "github.com/reoring/go4t/explore"
 "github.com/reoring/go4t/verify/mutation"
)
type pair struct { a, b candidate.State }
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
func initial() pair { return pair{candidate.%s(),candidate.State(variant.%s())} }
func step(p pair, e candidate.Event) pair {
 return pair{candidate.%s(p.a,e), candidate.State(variant.%s(variant.State(p.b),variant.Event(e)))}
}
func read(s candidate.State) candidate.State { return candidate.State{`, site, req.Limits.States, req.Limits.Depth, req.Limits.Timeout, initial, otherInitial, step, otherStep)
	for i, f := range record {
		if f.Type != "int64" && f.Type != "bool" && f.Type != "string" {
			return "", errors.New("diagnosis requires State fields of Int, Bool or String")
		}
		if fields[i] != "" {
			fmt.Fprintf(&b, "%s:s.%s,", f.Name, f.Name)
		}
	}
	b.WriteString("} }\nfunc check(p pair) (bool,bool) { return ")
	var a, v []string
	for _, name := range req.Properties {
		left, right := base.Functions[name], variant.Functions[name]
		if left == "" || right == "" {
			return "", fmt.Errorf("missing paired invariant %q", name)
		}
		a = append(a, "candidate."+left+"(p.a)")
		v = append(v, "variant."+right+"(variant.State(p.b))")
	}
	b.WriteString(strings.Join(a, " && ") + "," + strings.Join(v, " && ") + " }\n")
	b.WriteString(pairedProbe)
	return b.String(), nil
}

// Search only for the first infection, not an independent gate. If the
// product closes without one, still replay a real occurrence. For detection
// replay the existing witness, never search for a more convenient failure.
const pairedProbe = `
type request struct { Trial mutation.Mutation; Events []string; Failure verify.FailureID }
func probe(in request) (mutation.Diagnosis, []string, int) {
 p := initial()
 if p.a != p.b { return mutation.Unknown, nil, 0 }
 path := in.Events
 if len(path) == 0 {
  r := explore.Search(p, alphabet, step, func(s pair) bool { return s.a == s.b }, limits)
  switch r.Verdict {
  case verify.Counterexample: path = r.Events
  case verify.Exhaustive: path = []string{site.String()}
  default: return mutation.Unknown, nil, 0
  }
 }
 at := -1
 var local pair
 for i, name := range path {
  if a,b := check(p); !a || !b { return mutation.Unknown, nil, 0 }
  var e candidate.Event
  found := false
  for _, event := range alphabet {
   if event.String() == name { e, found = event, true; break }
  }
  if !found || at >= 0 && e == site { return mutation.Unknown, nil, 0 }
  p = step(p,e)
  if at < 0 && (p.a != p.b || i == len(path)-1) {
   if e != site { return mutation.Unknown, nil, 0 }
   at, local = i, p
  }
 }
 type trace = mutation.Trace[candidate.State,candidate.State,candidate.State]
 record := func(subject string, immediate, final candidate.State) trace {
  observed := read(final)
  return trace{Assessment:verify.Assessment{Subject:subject,Protocol:in.Trial.Protocol,Outcome:verify.Passed},
   Branch:site.String(),At:at,Events:path,Local:&immediate,Final:&final,Read:&observed}
 }
 a := record(in.Trial.Baseline,local.a,p.a)
 b := record(in.Trial.Variant,local.b,p.b)
 aOK,bOK := check(pair{*a.Read,*b.Read})
 if !aOK || bOK == in.Failure.Valid() { return mutation.Unknown, nil, 0 }
 if !bOK { b.Assessment.Outcome,b.Assessment.Failure = verify.Failed,in.Failure }
 return mutation.Diagnose(in.Trial,site.String(),a,b,read),path,at
}
func main() {
 var in request
 if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil { panic(err) }
 status,events,at := probe(in)
 if events == nil { events = []string{} }
 if err := json.NewEncoder(os.Stdout).Encode(struct{Status mutation.Diagnosis; Events []string; At int}{status,events,at}); err != nil { panic(err) }
}
`
