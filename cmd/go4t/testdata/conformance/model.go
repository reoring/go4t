// Package conformance contains only the ADR 0051 experiments. No production
// package imports it. Both Go modules use the same compiled .gt reference.
package conformance

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/driver"
)

type State struct {
	Owner, Receipt, Plan                             string
	Database, Valid, Stale, Applying, Closing, Reply bool
}

type Reference struct {
	Events      []string
	States      []State
	Next        [][]int
	CLI, Source string `json:"-"`
	module      *driver.Module
}

// LoadFinalizer takes the absolute or relative path of the module root.
// Each state ID is a complete reachable state, not just a public observation.
func LoadFinalizer(t *testing.T, root string) *Reference {
	t.Helper()
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	m, err := driver.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	r := &Reference{module: m, CLI: filepath.Join(m.Dir, "go4t-cli"), Source: filepath.Join(root, "controller/finalizer/model")}
	cmd := exec.Command("go", "build", "-o", r.CLI, "./cmd/go4t")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}
	cmd = exec.Command(r.CLI, "build", "--emit-go", filepath.Join(m.Dir, "candidate"), "--package", "candidate", r.Source)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("emit model: %v: %s", err, out)
	}
	ctx := context.Background()
	if err := m.Build(ctx, modelDriver); err != nil {
		t.Fatal(err)
	}
	if err := m.RunJSON(ctx, 10*time.Second, nil, r); err != nil {
		t.Fatal(err)
	}
	return r
}

// Replay runs the actual generated functions from initial() for each path,
// without consulting the transition table. It includes the initial state.
func (r *Reference) Replay(t *testing.T, paths [][]string) [][]State {
	t.Helper()
	input, err := json.Marshal(paths)
	if err != nil {
		t.Fatal(err)
	}
	var result [][]State
	if err := r.module.RunJSON(context.Background(), 20*time.Second, input, &result, "replay"); err != nil {
		t.Fatal(err)
	}
	if len(result) != len(paths) {
		t.Fatal("incomplete replay")
	}
	return result
}

const modelDriver = `package main
import (
 "os"
 "encoding/json"
 c "go4trun/candidate"
)
var events=[]c.Event{c.EventObserve,c.EventSubmit,c.EventAuthorize,c.EventDeliverApply,c.EventDeliverClose,c.EventFinishClose,c.EventReceiveReply,c.EventLoseReply,c.EventDelete,c.EventLoseDatabase,c.EventEditSpec,c.EventReadFailed,c.EventRestart,c.EventReplace,c.EventStaleRead}
type state struct {Owner,Receipt,Plan string; Database,Valid,Stale,Applying,Closing,Reply bool}
func snapshot(s c.State) state {
 if !c.Safe(s) {panic("unsafe reference state")}
 return state{s.Owner.String(),s.Receipt.String(),s.Plan.String(),s.Database,s.Valid,s.Stale,s.Applying,s.Closing,s.Reply}
}
func main(){
 out:=json.NewEncoder(os.Stdout)
 var names []string
 byName:=map[string]c.Event{}
 for _,e:=range events { names=append(names,e.String());byName[e.String()]=e }
 if len(os.Args)>1 {
  var paths [][]string
  if err:=json.NewDecoder(os.Stdin).Decode(&paths);err!=nil {panic(err)}
  result:=make([][]state,len(paths))
  for i,path:=range paths {
   s:=c.Initial();result[i]=append(result[i],snapshot(s))
   for _,name:=range path {
    e,ok:=byName[name]; if !ok {panic(name)}
    s=c.Step(s,e);result[i]=append(result[i],snapshot(s))
   }
  }
  if err:=out.Encode(result);err!=nil {panic(err)};return
 }
 q:=[]c.State{c.Initial()}; ids:=map[c.State]int{q[0]:0}
 var states []state;var next [][]int
 for i:=0;i<len(q);i++ {
  s:=q[i];states=append(states,snapshot(s));row:=make([]int,len(events))
  for j,e:=range events {v:=c.Step(s,e);id,ok:=ids[v];if !ok{id=len(q);q=append(q,v);ids[v]=id};row[j]=id}
  next=append(next,row)
 }
 if err:=out.Encode(struct{Events []string;States []state;Next [][]int}{names,states,next});err!=nil {panic(err)}
}
`
