package verification

import (
	"fmt"

	"github.com/reoring/go4t/codegen"
)

func campaignDriver(pkg codegen.GeneratedPackage, plan campaignPlan) (string, error) {
	related := make([]string, 0, len(plan.checks)+len(plan.goals))
	related = append(related, plan.checks[1:]...)
	for _, goal := range plan.goals {
		related = append(related, goal.Name)
	}
	g, args, err := propertyPrelude(pkg, plan.propertyPlan, related, campaignImports)
	if err != nil {
		return "", err
	}
	// All calls use the exact wrappers checked by propertyParameters. The
	// driver never splices in flags, saved witnesses or feedback expressions.
	g.WriteString(`
func observe(_ context.Context, x input) (a property.Observation, err error) {
 defer func() { if v := recover(); v != nil { err = fmt.Errorf("campaign execution failed: %v", v) } }()
`)
	if plan.guard != "" {
		fmt.Fprintf(g, " if !candidate.%s(%s) { a.Rejected = true; return a,nil }\n", pkg.Exports.Functions[plan.guard], args)
	}
	if plan.coverage {
		fmt.Fprintf(g, " a.Feedback.Sites = make([]string,0,%d)\n", len(plan.checks))
	}
	for _, name := range plan.checks {
		fmt.Fprintf(g, ` if !candidate.%s(%s) {
  a.Failures = append(a.Failures, verify.FailureID{Domain:"property", Property:%q, Kind:"PREDICATE_FALSE"})
`, pkg.Exports.Functions[name], args, name)
		if plan.coverage {
			fmt.Fprintf(g, `  a.Feedback.Sites = append(a.Feedback.Sites,%q)
 } else {
  a.Feedback.Sites = append(a.Feedback.Sites,%q)
`, name+":false", name+":true")
		}
		g.WriteString(" }\n")
	}
	for _, goal := range plan.goals {
		if goal.Kind == "target" {
			fmt.Fprintf(g, " if candidate.%s(%s) { a.Feedback.Sites = append(a.Feedback.Sites,%q) }\n", pkg.Exports.Functions[goal.Name], args, goal.Name)
		}
	}
	for _, field := range []struct{ kind, name string }{{"maximize", "Max"}, {"minimize", "Min"}} {
		started := false
		for _, goal := range plan.goals {
			if goal.Kind != field.kind {
				continue
			}
			if !started {
				fmt.Fprintf(g, " a.Feedback.%s = map[string]int64{\n", field.name)
				started = true
			}
			fmt.Fprintf(g, "  %q:candidate.%s(%s),\n", goal.Name, pkg.Exports.Functions[goal.Name], args)
		}
		if started {
			g.WriteString(" }\n")
		}
	}
	g.WriteString(" return a,nil\n}\n")
	g.WriteString(campaignRunner)
	return g.String(), nil
}

const campaignImports = `import (
 "reflect"
 "time"
 "github.com/reoring/go4t/verify/guidance"
)
`

// Replay both the origin and reduction against the named check. This is
// independent of sweep accounting and runs even for representatives beyond
// the first failure cutoff. A re-signed tape that fails a different check is
// not evidence of the advertised failure.
const campaignRunner = `
func replay(o *property.SweepOptions, w decision.Witness) (x input, a property.Observation, err error) {
 t,err := w.Replay(o.Subject,o.Protocol)
 if err != nil { return }
 x,err = inputs.Draw(t,0,0)
 if end := t.Finish(); err == nil { err = end }
 if err != nil { return }
 a,err = observe(context.Background(),x)
 if err == nil && a.Rejected { err = decision.ErrDrift }
 return
}

func confirm(o *property.SweepOptions, w decision.Witness, id verify.FailureID) (input,error) {
 x,a,err := replay(o,w)
 if err != nil { return x,err }
 if !slices.Contains(a.Failures,id) { return x,decision.ErrDrift }
 return x,nil
}

func review(o *property.SweepOptions, r property.CampaignResult, regressions bool) error {
 for _, group := range [][]property.Finding{r.Findings,r.Secondary} {
  for _,f := range group {
   best := f.Original
   original,err := confirm(o,best,f.ID)
   if err != nil { return err }
   if f.Reduced != nil {
    best = *f.Reduced
    reduced,err := confirm(o,best,f.ID)
    if err != nil { return err }
    if !inputs.Smaller(reduced,original) { return decision.ErrDrift }
   }
   // One input is still one trial when it witnesses several identities.
   if regressions && !slices.ContainsFunc(o.Regressions,func(w decision.Witness) bool {
    return reflect.DeepEqual(w.Choices,best.Choices)
   }) { o.Regressions = append(o.Regressions,best) }
  }
 }
 if len(r.Corpus) != 0 {
  c := guidance.NewCorpus(o.Subject,o.Protocol,o.CorpusLimit)
  for _,e := range r.Corpus {
   _,a,err := replay(o,e.Witness)
   if err != nil { return err }
   if !reflect.DeepEqual(a.Feedback,e.Feedback) { return decision.ErrDrift }
   if improved,err := c.Offer(e); err != nil || !improved { return decision.ErrDrift }
  }
 }
 return nil
}

func main() {
 var req struct {
  Options property.SweepOptions
  Imports []struct { Result property.CampaignResult; Regressions,Corpus bool }
  Deadline time.Time
  Limit int
 }
 if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil { panic(err) }
 var reply struct { Result property.CampaignResult; Regressions int; Error string }
 run := func() error {
  o := &req.Options
  for _,in := range req.Imports {
   if err := review(o,in.Result,in.Regressions); err != nil { return fmt.Errorf("%w: imported campaign: %v",decision.ErrDrift,err) }
   if in.Corpus { o.Corpus = in.Result.Corpus }
  }
  reply.Regressions = len(o.Regressions)
  s := property.Suite[input]{Codec:inputs.Codec, Strategy:inputs.Strategy, Check:observe}
  ctx,cancel := context.WithDeadline(context.Background(),req.Deadline)
  defer cancel()
  r,err := property.RunCampaign(ctx,s,*o)
  if err != nil && !(r.Completion == "CANCELED" && errors.Is(err,context.DeadlineExceeded)) { return err }
  if err := review(o,r,false); err != nil { return fmt.Errorf("%w: retained campaign: %v",decision.ErrDrift,err) }
  reply.Result = r
  return nil
 }
 if err := run(); err != nil { reply.Error = err.Error() }
 data,err := json.Marshal(reply)
 if err != nil { panic(err) }
 if len(data) > req.Limit { data = []byte("{\"Error\":\"campaign report exceeds 8 MiB\"}") }
 if _,err := os.Stdout.Write(data); err != nil { panic(err) }
}
`
